package outboundcompose

import (
	"strings"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// CheckDocBriefEligibility enforces the strict fail-closed eligibility gate for the
// hook-supplied proposal Decision Brief insertion. Partial edits, block replaces,
// meeting notes, tables, raw dumps, non-proposal_review docs, verbatim/user-edited
// writes, and docs that already carry a Decision Brief are 100% bypassed.
func CheckDocBriefEligibility(
	env visiblewrite.Envelope,
	op DocOperation,
	rawBody string,
	verbatim, userEdited bool,
) (eligible bool, reason string) {
	if !env.Audience().IsHumanExternal() {
		return false, "non_external_audience"
	}
	if env.Scope() == visiblewrite.PrivacyOwnerPrivate {
		return false, "owner_private_scope"
	}
	if env.Channel() != visiblewrite.ChannelDoc {
		return false, "non_doc_channel"
	}
	intent, ok := env.Intent()
	if !ok || !intent.Valid() || intent.Purpose() != visiblewrite.PurposeProposalReview {
		return false, "non_proposal_review_purpose"
	}
	if op != DocOpNew && op != DocOpFullDraft {
		return false, "ineligible_doc_operation"
	}
	if userEdited {
		return false, "user_edited"
	}
	if verbatim || hasVerbatimSignal(env.Ask()) {
		return false, "verbatim_requested"
	}
	trimmed := strings.TrimSpace(normalizeLF(rawBody))
	if trimmed == "" {
		return false, "empty_doc"
	}
	if isRawCodeOrLogDoc(trimmed) {
		return false, "raw_code_block"
	}
	if isTableDominatedDoc(trimmed) {
		return false, "table_dominated"
	}
	if hasExistingDecisionBrief(trimmed) {
		return false, "already_has_decision_brief"
	}
	return true, ""
}

// isRawCodeOrLogDoc returns true only when the document itself is essentially a raw code dump or
// log paste: either the entire trimmed document is wrapped in a single fenced code block, or
// fenced code lines plus raw command/log lines account for >= 70% of non-empty lines.
// Proposal documents that embed illustrative code snippets remain eligible.
func isRawCodeOrLogDoc(trimmed string) bool {
	lines := strings.Split(trimmed, "\n")
	if len(lines) == 0 {
		return false
	}
	if ch, n, ok := parseFenceLine(lines[0]); ok {
		closedAt := -1
		for i := 1; i < len(lines); i++ {
			if c2, n2, ok2 := parseFenceLine(lines[i]); ok2 && c2 == ch && n2 >= n &&
				strings.TrimSpace(strings.TrimLeft(strings.TrimLeft(lines[i], " \t"), string(c2))) == "" {
				closedAt = i
				break
			}
		}
		if closedAt == -1 || closedAt == len(lines)-1 {
			return true
		}
	}
	var (
		inFence   bool
		fenceChar byte
		fenceLen  int
		nonEmpty  int
		codeOrLog int
	)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if ch, n, ok := parseFenceLine(raw); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, ch, n
				nonEmpty++
				codeOrLog++
				continue
			}
			if ch == fenceChar && n >= fenceLen &&
				strings.TrimSpace(strings.TrimLeft(strings.TrimLeft(raw, " \t"), string(ch))) == "" {
				inFence = false
				nonEmpty++
				codeOrLog++
				continue
			}
		}
		if line == "" {
			continue
		}
		nonEmpty++
		if inFence || looksLikeCommandOrLogLine(line) {
			codeOrLog++
		}
	}
	return nonEmpty >= 3 && codeOrLog*10 >= nonEmpty*7
}

func isTableDominatedDoc(norm string) bool {
	lines := strings.Split(norm, "\n")
	nonEmpty := 0
	tableLines := 0
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		nonEmpty++
		if isMarkdownTableLine(line) {
			tableLines++
		}
	}
	return nonEmpty >= 3 && tableLines*10 > nonEmpty*6
}

func isMarkdownTableLine(trimmed string) bool {
	if strings.HasPrefix(trimmed, "|") && strings.Count(trimmed, "|") >= 2 {
		return true
	}
	return strings.Count(trimmed, "|") >= 2 && strings.Contains(trimmed, " | ")
}

func hasExistingDecisionBrief(trimmed string) bool {
	if strings.HasPrefix(trimmed, DocBriefMarker) {
		return true
	}
	lines := strings.Split(trimmed, "\n")
	var (
		inFence   bool
		fenceChar byte
		fenceLen  int
		checked   int
	)
	for _, raw := range lines {
		if ch, n, ok := parseFenceLine(raw); ok {
			if !inFence {
				inFence, fenceChar, fenceLen = true, ch, n
			} else if ch == fenceChar && n >= fenceLen &&
				strings.TrimSpace(strings.TrimLeft(strings.TrimLeft(raw, " \t"), string(ch))) == "" {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if line == DocBriefMarker || strings.HasPrefix(line, DocBriefMarker) {
			return true
		}
		if level, title, isH := parseMarkdownHeading(line); isH && level <= 3 && isDecisionBriefBannerHeading(title) {
			return true
		}
		checked++
		if checked >= 20 {
			break
		}
	}
	return false
}
