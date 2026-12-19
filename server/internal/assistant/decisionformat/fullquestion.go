package decisionformat

import (
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// FullQuestion returns the complete question for API/Web/mobile clients and supervisor signals without losing
// explicit evidence_detail or duplicating headline/reason overflow.
func FullQuestion(reasonRaw, headlineRaw, evidenceRaw string) string {
	reason := strings.TrimSpace(reasonRaw)
	headline := strings.TrimSpace(headlineRaw)
	var out []string
	switch {
	case headline != "" && reason != "" && reason != headline:
		prefix := strings.TrimSpace(strings.TrimSuffix(headline, "…"))
		if prefix != "" && strings.Contains(textfmt.OneLine(reason), prefix) {
			out = append(out, reason)
		} else {
			out = append(out, headline, reason)
		}
	default:
		if base := firstNonEmpty(reason, headline); base != "" {
			out = append(out, base)
		}
	}
	detail := strings.TrimSpace(evidenceRaw)
	if detail == "" {
		return strings.Join(out, "\n\n")
	}
	paras := strings.Split(detail, "\n\n")
	start := 0
	if len(out) > 0 && headline != "" && out[0] == headline && strings.HasSuffix(headline, "…") && len(paras) > 0 {
		first := strings.TrimSpace(paras[0])
		prefix := strings.TrimSpace(strings.TrimSuffix(headline, "…"))
		if prefix != "" && strings.Contains(first, prefix) && utf8.RuneCountInString(first) >= utf8.RuneCountInString(prefix) {
			out[0] = first
			start = 1
		}
	}
	isCovered := func(p string) bool {
		for _, existing := range out {
			if p == existing || strings.Contains(existing, p) {
				return true
			}
			if strings.HasSuffix(p, "…") {
				trimmed := strings.TrimSpace(strings.TrimSuffix(p, "…"))
				if utf8.RuneCountInString(trimmed) >= 12 && strings.Contains(existing, trimmed) {
					return true
				}
			}
		}
		return false
	}
	for _, raw := range paras[start:] {
		p := strings.TrimSpace(raw)
		if p == "" || isCovered(p) {
			continue
		}
		out = append(out, p)
	}
	return strings.Join(out, "\n\n")
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
