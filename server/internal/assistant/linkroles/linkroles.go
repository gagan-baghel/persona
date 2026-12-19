// Package linkroles tells the roles of the links in an Agent's report on its task: which pull or merge request is the
// task's delivery and which are only references ("related work", "see also", background), from the report's own
// wording where a task has no stored repository bindings (the legacy single-PR reading). It holds no state and runs
// nothing; the assistant's root package reads reports and calls it (docs/server/architecture.md "The assistant root
// package").
//
//persona:layer library
package linkroles

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	// Each link on a line opened by a related-work or background marker is a reference.
	referenceLineRe = lazyre.New(`(?i)^\s*(?:[-*]\s*)?(?:\*\*)?(?:(?:related\s+(?:work|prs?|pull\s+requests?)|upstream\s+(?:prs?|pull\s+requests?)|see\s+also|references?)\b|background\s*:` +
		`|参考|上游(?:依赖|编译修复|补丁|修复)?\s*(?:PR|MR|[：:])|相关(?:工作|链接|\s*(?:PR|MR|[：:]))|非本任务` + // i18n-ignore: matches Agent report prose
		`|関連(?:作業|資料|\s*(?:PR|MR|プルリク|[：:]))|上流(?:側)?の?\s*(?:PR|MR|プルリク|[：:]))`) // i18n-ignore: matches Agent report prose
	// referenceClauseRe matches an in-sentence disclaimer that a named PR is related work, explicitly framed as
	// background or not this task's delivery. A bare "background" is deliberately not enough: ordinary delivery
	// prose ("fixed the background sync worker in <PR>") must keep the delivery role. Only links inside the same
	// sentence carry the marker, so a delivery PR in the next sentence keeps its role.
	referenceClauseRe = lazyre.New(`(?i)(?:related\s+work|background(?:\s+work)?\s*:|(?:as|for|is)\s+background(?:\s+work)?\b|not\s+this\s+(?:task|research|work)'?s?\s+delivery|not\s+(?:our|my)\s+delivery|rather\s+than\s+(?:this|our|my)\s+delivery` +
		`|(?:仅|供|作为)参考|参考(?:历史|资料|情報|まで|として)|上游(?:的)?(?:依赖|编译修复|补丁|修复)?\s*(?:PR|MR)|非本任务|不是本任务的?(?:交付|产出)|已由他人` + // i18n-ignore: matches Agent report prose
		`|上流(?:の|側の)\s*(?:PR|MR|プルリク)|本(?:件|タスク)の(?:成果|納品物)ではない|(?:他(?:の担当者|人)|別の担当者)(?:が(?:対応|実装|作成|修正)(?:済み|した)|による\s*(?:PR|MR|プルリク)))`) // i18n-ignore: matches Agent report prose
	citationBlockRe = lazyre.New(`(?s)<oai-mem-citation>.*?</oai-mem-citation>`)
)

// ReferenceReportLinks recognizes references in reply prose before checking delivery ownership.
func ReferenceReportLinks(text string, raws []string) map[string]bool {
	out := map[string]bool{}
	if strings.TrimSpace(text) == "" || len(raws) == 0 {
		return out
	}
	// URLs inside runtime citation footers are citations, never deliveries.
	for _, block := range citationBlockRe.FindAllString(text, -1) {
		for _, raw := range raws {
			if containsURL(block, raw) {
				out[raw] = true
			}
		}
	}
	for _, line := range strings.Split(text, "\n") {
		lineIsReference := referenceLineRe.MatchString(line)
		var sentences []string
		if lineIsReference {
			sentences = []string{line}
		} else {
			sentences = splitSentencesKeepingURLs(line, raws)
		}
		for _, sentence := range sentences {
			if !lineIsReference && !referenceClauseRe.MatchString(sentence) {
				continue
			}
			for _, raw := range raws {
				if containsURL(sentence, raw) {
					out[raw] = true
				}
			}
		}
	}
	return out
}

// LegacyReportPR accepts one distinct candidate. A lone prose reference counts as a mention and is never eligible
// for delivery. Runtime citations cannot select a PR.
func LegacyReportPR(text string) (pr string, seen, reference bool) {
	text = citationBlockRe.ReplaceAllString(text, "")
	raws := PRLink.FindAllString(text, -1)
	references := ReferenceReportLinks(text, raws)
	first, firstKey, prKey := "", "", ""
	multiple := false
	for _, raw := range raws {
		key := reportLinkKey(raw)
		if first == "" {
			first, firstKey = raw, key
		}
		multiple = multiple || key != firstKey
		if references[raw] {
			continue
		}
		if pr == "" {
			pr, prKey = raw, key
		} else if key != prKey {
			return "", true, false
		}
	}
	if pr == "" && first != "" && !multiple {
		return first, true, true
	}
	return pr, first != "", false
}

// ReportBindingsBlockLegacy allows the legacy fallback with reference-only repositories. A target repository
// awaiting its first delivery or an existing reference to the candidate requires an explicit report.
func ReportBindingsBlockLegacy(rows []repository.TaskRepository, pr string) bool {
	key := reportLinkKey(pr)
	for _, row := range rows {
		if len(row.Links) == 0 {
			return true // a repository with no links is a delivery target
		}
		for _, link := range row.Links {
			if link.Role != repository.LinkRoleReference || key != "" && reportLinkKey(link.CanonicalURL) == key {
				return true
			}
		}
	}
	return false
}

// ReportBindingsBlockAcceptedLegacy checks bindings at stage write time, after ownership verification has saved
// pr itself as a delivery link: another delivery link, an unlinked target repository, or a reference for pr still blocks.
func ReportBindingsBlockAcceptedLegacy(rows []repository.TaskRepository, pr string) bool {
	key := reportLinkKey(pr)
	if key == "" {
		return ReportBindingsBlockLegacy(rows, pr)
	}
	for _, row := range rows {
		if len(row.Links) == 0 {
			return true
		}
		for _, link := range row.Links {
			linkKey := reportLinkKey(link.CanonicalURL)
			if link.Role == repository.LinkRoleReference {
				if linkKey == key {
					return true
				}
				continue
			}
			if linkKey != key {
				return true
			}
		}
	}
	return false
}

func reportLinkKey(raw string) string {
	if raw == "" {
		return ""
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimRight(raw, "/")
	if _, link, err := repository.ParseTaskLink(raw); err == nil {
		return link.CanonicalURL
	}
	return raw
}

// containsURL reports whether text contains raw as a complete URL, not as a prefix of a longer address. A match whose
// next rune is alphanumeric or a path separator is a longer URL (e.g. ".../pull/1" inside ".../pull/11"), not a hit.
func containsURL(text, raw string) bool {
	start := 0
	for {
		at := strings.Index(text[start:], raw)
		if at < 0 {
			return false
		}
		after := start + at + len(raw)
		if after >= len(text) {
			return true
		}
		switch r := text[after]; {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '/':
			start = after // longer address; keep looking for a complete occurrence
		default:
			return true
		}
	}
}

// splitSentencesKeepingURLs breaks a line at sentence/semicolon boundaries, but never at punctuation that sits inside
// a reported URL (URLs contain '.' and ';'), so a disclaimer stays bound to the link it actually sits next to.
func splitSentencesKeepingURLs(line string, raws []string) []string {
	protected := make([]bool, len(line))
	for _, raw := range raws {
		start := 0
		for {
			at := strings.Index(line[start:], raw)
			if at < 0 {
				break
			}
			lo, hi := start+at, start+at+len(raw)
			for i := lo; i < hi; i++ {
				protected[i] = true
			}
			start = hi
		}
	}
	var out []string
	start := 0
	for i, r := range line {
		if (r == '.' || r == ';' || r == '。' || r == '；') && !protected[i] {
			out = append(out, line[start:i])
			start = i + utf8.RuneLen(r)
		}
	}
	out = append(out, line[start:])
	return out
}

// PRLink matches a GitHub pull request or a merge request address (each link a report names may be one).
var PRLink = lazyre.New(`https?://github\.com/[\w.-]+/[\w.-]+/pull/\d+|https?://[^/\s<>"()]+/(?:[^/\s<>"()]+/)+merge_requests/\d+\b`)
