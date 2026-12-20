package outboundcompose

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// This file holds Core's authoritative deterministic re-validation of a
// document-brief candidate supplied by the optional outboundhook provider. The
// provider owns generation and its own heuristic prechecks; Core never trusts
// the candidate text and re-runs the structural, visible-write and identifier
// integrity guards before re-assembling the canonical envelope. The precheck-fed
// bare-ID echo check was retired with the Core precheck engine; the
// self-contained invented-long-numeric-ID guard remains.

type briefSection struct {
	title string
	body  string
}

// validateDocBriefCandidate screens a provider brief body. It returns guard
// codes and lengthErr=true when the failure is the bounded length band (so the
// caller can classify the outcome as a length-budget fallback).
func validateDocBriefCandidate(
	env visiblewrite.Envelope,
	rawBody, docTitle, candidate string,
	pack ContextPack,
) (guardCodes []string, lengthErr bool) {
	// 1. Disallow fenced code blocks, embedded marker spoofing, unrendered slot delimiters, or new invisible/BiDi/control runes.
	if containsFencedCodeBlock(candidate) {
		return []string{"unexpected_code_fence"}, false
	}
	if strings.Contains(candidate, DocBriefMarker) {
		return []string{"embedded_brief_marker"}, false
	}
	if strings.Contains(candidate, visiblewrite.SlotOpenDelim) || strings.Contains(candidate, visiblewrite.SlotCloseDelim) {
		return []string{"unrendered_slot_placeholder"}, false
	}
	if hasDisallowedInvisibleOrControl(rawBody, candidate) {
		return []string{visiblewrite.DiagInvisibleControlChars.String()}, false
	}

	// 2. Strict length band: [MinDocBriefRunes (300), MaxDocBriefRunes (1150)].
	briefRunes := utf8.RuneCountInString(candidate)
	if briefRunes < MinDocBriefRunes {
		return []string{"brief_too_short"}, true
	}
	if briefRunes > MaxDocBriefRunes {
		return []string{"brief_too_long"}, true
	}

	// 3. Mandatory 4-section structure + decision structure cues in Section 3 (no preamble, no extra sections).
	if _, _, structCode := parseAndValidateBriefSections(candidate); structCode != "" {
		return []string{structCode}, false
	}

	// Combine in-scope ContextPack snippets with docTitle and ask so legitimate symbols from the
	// title or ask are permitted without relaxing symbol-integrity guards.
	allowedContext := pack.AllowedSnippetTexts()
	if t := strings.TrimSpace(docTitle); t != "" {
		allowedContext = append(allowedContext, t)
	}
	if a := strings.TrimSpace(env.Ask()); a != "" {
		allowedContext = append(allowedContext, a)
	}

	// 4. Deterministic visiblewrite integrity guard (RegisterExecutive + FormatMarkdown):
	//    zero invented/mutated ASCII symbols, zero unauthorized slots/URLs/@mentions/raw <at>.
	//    Keep RegisterExecutive even for engineer-register requests: decision briefs are summaries above the
	//    authoritative raw body, and RegisterEngineer would reject valid briefs for omitting source ASCII symbols.
	prep := visiblewrite.PrepareEnvelope(env)
	val := visiblewrite.ValidateComposedOutput(
		prep.SlotTable(),
		rawBody,
		candidate,
		visiblewrite.RegisterExecutive,
		allowedContext,
		visiblewrite.FormatMarkdown,
	)
	if !val.Valid() {
		codes := closedGuardCodes(val.Diagnostics())
		if len(codes) == 0 {
			codes = []string{"visiblewrite_guard_failed"}
		}
		return codes, false
	}

	// 5. Zero invented >=7-digit numeric IDs (must be subset of rawBody U allowedContext).
	if hasInventedLongNumericID(candidate, rawBody, allowedContext) {
		return []string{"invented_long_numeric_id"}, false
	}

	return nil, false
}

func parseAndValidateBriefSections(candidate string) (banner string, sections []briefSection, errCode string) {
	lines := strings.Split(candidate, "\n")
	secLevel := 0
	curIdx := -1
	for _, raw := range lines {
		level, title, isH := parseMarkdownHeading(raw)
		if len(sections) == 0 {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			if isH {
				if banner == "" && level <= 2 && isDecisionBriefBannerHeading(title) {
					banner = title
					continue
				}
				if level >= 2 && level <= 4 {
					secLevel = level
					sections = append(sections, briefSection{title: title})
					curIdx = 0
					continue
				}
			}
			return "", nil, "unexpected_brief_preamble"
		}
		if isH {
			if level <= secLevel {
				sections = append(sections, briefSection{title: title})
				curIdx = len(sections) - 1
				continue
			}
			// Deeper subheadings (e.g. #### Decision 1 inside ### Pending Decisions) stay inside the section body.
		}
		if curIdx >= 0 {
			if sections[curIdx].body == "" {
				sections[curIdx].body = raw
			} else {
				sections[curIdx].body += "\n" + raw
			}
		}
	}
	if len(sections) < 4 {
		return "", nil, "missing_brief_sections"
	}
	if len(sections) > 4 {
		return "", nil, "extra_brief_sections"
	}
	for i := 0; i < 4; i++ {
		sections[i].body = strings.TrimSpace(sections[i].body)
		if sections[i].body == "" || countBriefProseRunes(sections[i].body) < 10 {
			return "", nil, fmt.Sprintf("empty_brief_section_%d", i+1)
		}
	}
	if !matchesBriefSection1Heading(sections[0].title) ||
		!matchesBriefSection2Heading(sections[1].title) ||
		!matchesBriefSection3Heading(sections[2].title) ||
		!matchesBriefSection4Heading(sections[3].title) {
		return "", nil, "invalid_brief_section_headings"
	}
	if !section3HasDecisionStructure(sections[2].body) {
		return "", nil, "missing_decision_structure"
	}
	return banner, sections, ""
}

func countBriefProseRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

func isDecisionBriefBannerHeading(title string) bool {
	low := asciiLower(strings.TrimSpace(title))
	for _, kw := range []string{
		"decision brief",
		"决策摘要", "决策简报",
		"決策摘要", "決策簡報",
		"意思決定ブリーフ", "決定ブリーフ", "意思決定サマリー", "決裁サマリー",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func matchesBriefSection1Heading(title string) bool {
	low := asciiLower(strings.TrimSpace(title))
	for _, kw := range []string{
		"problem", "background", "context", "overview",
		"问题", "問題", "背景", "目标", "目標", "摘要",
		"課題", "概要",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func matchesBriefSection2Heading(title string) bool {
	low := asciiLower(strings.TrimSpace(title))
	for _, kw := range []string{
		"status", "done", "progress", "completed",
		"现状", "現狀", "已完成", "进展", "進展", "当前状态", "當前狀態",
		"現状", "完了", "進捗", "ステータス",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func matchesBriefSection3Heading(title string) bool {
	low := asciiLower(strings.TrimSpace(title))
	for _, kw := range []string{
		"decision", "sign-off", "signoff", "pending", "approval",
		"拍板", "决策", "決策", "待确认", "待確認",
		"意思決定", "判断", "承認", "決定事項", "決裁",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func matchesBriefSection4Heading(title string) bool {
	low := asciiLower(strings.TrimSpace(title))
	for _, kw := range []string{
		"skip", "optional", "details",
		"可跳过", "可跳過", "跳过", "跳過", "选读", "選讀", "略读", "略讀",
		"スキップ", "省略", "読み飛ば",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// section3HasDecisionStructure verifies Section 3 carries at least 3 distinct structured decision
// elements across {Options, Recommendation, Rationale/Explicit-Missing, Cost-of-Wrong-Choice}.
func section3HasDecisionStructure(body string) bool {
	low := asciiLower(body)
	cues := 0
	if containsAnyCue(body, low,
		[]string{"选项", "選項", "备选", "備選", "二选一", "二選一", "方案A", "方案B", "方案 A", "方案 B", "選択肢", "案A", "案B", "案 A", "案 B"},
		[]string{"option", "options", "choice", "choices", "alternative", "alternatives"},
	) {
		cues++
	}
	if containsAnyCue(body, low,
		[]string{"建议", "建議", "推荐", "推薦", "倾向", "傾向", "推奨", "提案"},
		[]string{"recommend", "recommendation", "recommended"},
	) {
		cues++
	}
	if containsAnyCue(body, low,
		[]string{"理由", "依据", "依據", "权衡", "權衡", "原因", "因为", "因為", "未说明", "未說明", "未提供", "待补充", "待補充", "根拠", "トレードオフ", "記載なし", "未記載"},
		[]string{"rationale", "reason", "reasons", "trade-off", "tradeoff", "because", "not provided", "not specified", "missing rationale"},
	) {
		cues++
	}
	if containsAnyCue(body, low,
		[]string{"代价", "代價", "风险", "風險", "误选", "誤選", "错选", "錯選", "后果", "後果", "否则", "否則", "リスク", "コスト", "影響", "誤った場合"},
		[]string{"cost", "wrong choice", "risk", "risks", "consequence", "otherwise"},
	) {
		cues++
	}
	return cues >= 3
}

func containsAnyCue(raw, low string, cjk, ascii []string) bool {
	for _, k := range cjk {
		if strings.Contains(raw, k) {
			return true
		}
	}
	for _, k := range ascii {
		if strings.Contains(k, " ") || strings.Contains(k, "-") {
			if hasASCIIPhraseWordBounded(low, k) {
				return true
			}
		} else if hasASCIIWord(low, k) {
			return true
		}
	}
	return false
}

func extractAllLongDigitRuns(s string) []string {
	var out []string
	seen := make(map[string]struct{})
	n := len(s)
	for i := 0; i < n; {
		if s[i] < '0' || s[i] > '9' {
			i++
			continue
		}
		j := i
		for j < n && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j-i >= 7 {
			tok := s[i:j]
			if _, dup := seen[tok]; !dup {
				seen[tok] = struct{}{}
				out = append(out, tok)
			}
		}
		i = j
	}
	return out
}

func hasInventedLongNumericID(candidate, rawBody string, allowedSnippets []string) bool {
	candIDs := extractAllLongDigitRuns(candidate)
	if len(candIDs) == 0 {
		return false
	}
	allowed := make(map[string]struct{})
	for _, id := range extractAllLongDigitRuns(rawBody) {
		allowed[id] = struct{}{}
	}
	for _, sn := range allowedSnippets {
		for _, id := range extractAllLongDigitRuns(sn) {
			allowed[id] = struct{}{}
		}
	}
	for _, id := range candIDs {
		if _, ok := allowed[id]; !ok {
			return true
		}
	}
	return false
}

func extractDocFirstHeadingTitle(rawBody string) string {
	for _, line := range strings.Split(normalizeLF(rawBody), "\n") {
		if level, title, isH := parseMarkdownHeading(line); isH && level == 1 && title != "" {
			return title
		}
	}
	return ""
}
