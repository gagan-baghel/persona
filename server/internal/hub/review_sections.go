package hub

import (
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	mdFenceRe       = lazyre.New("^(`{3,}|~{3,})\\s*([^\\s`]*)")
	mdHRRe          = lazyre.New(`^(?:-{3,}|\*{3,}|_{3,})$`)
	mdHeadingRe     = lazyre.New(`^(#{1,6})\s+(.+?)\s*#*$`)
	mdTableSepCell  = lazyre.New(`^:?-{3,}:?$`)
	mdBlockquoteRe  = lazyre.New(`^\s*>`)
	mdULRe          = lazyre.New(`^\s*[-*+]\s+(.*)$`)
	mdOLRe          = lazyre.New(`^\s*\d{1,9}[.)]\s+(.*)$`)
	mdSVGStartRe    = lazyre.New(`(?i)^<svg\b`)
	mdSVGEndRe      = lazyre.New(`(?i)</svg>\s*$`)
	mdInlineLinkRe  = lazyre.New(`!?\[([^\]]*)\]\([^)]+\)`)
	mdInlineCodeRe  = lazyre.New("`([^`]+)`")
	mdInlineStyleRe = lazyre.New(`\*\*([^*]+)\*\*|__([^_]+)__|\*([^*]+)\*|_([^_]+)_|~~([^~]+)~~`)
)

func splitReviewTableRow(line string) []string {
	t := strings.TrimSpace(line)
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	parts := strings.Split(t, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func isReviewTableSeparator(line string) bool {
	cells := splitReviewTableRow(line)
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if !mdTableSepCell.MatchString(c) {
			return false
		}
	}
	return true
}

func stripReviewInlineMarkdown(raw string) string {
	s := mdInlineLinkRe.ReplaceAllString(raw, "$1")
	s = mdInlineCodeRe.ReplaceAllString(s, "$1")
	for range 2 {
		s = mdInlineStyleRe.ReplaceAllStringFunc(s, func(tok string) string {
			for _, prefix := range []string{"**", "__", "~~", "*", "_"} {
				if strings.HasPrefix(tok, prefix) && strings.HasSuffix(tok, prefix) && len(tok) > 2*len(prefix) {
					return tok[len(prefix) : len(tok)-len(prefix)]
				}
			}
			return tok
		})
	}
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

func truncateReviewSectionLabel(raw string) string {
	clean := stripReviewInlineMarkdown(raw)
	if clean == "" {
		clean = strings.TrimSpace(strings.Join(strings.Fields(raw), " "))
	}
	runes := []rune(clean)
	if len(runes) <= 72 {
		return clean
	}
	return strings.TrimSpace(string(runes[:71])) + "…"
}

type reviewSectionBlock struct {
	key        string
	label      string
	searchText string
}

func normalizeReviewSearchText(raw string) string {
	return stripReviewInlineMarkdown(raw)
}

func parseReviewMarkdownBlocks(markdown string) []reviewSectionBlock {
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\r", "\n")
	lines := strings.Split(norm, "\n")
	var out []reviewSectionBlock
	idx := 0
	secIdx := 0

	push := func(labelRaw, bodyRaw string) {
		secIdx++
		key := fmt.Sprintf("sec-%d", secIdx)
		out = append(out, reviewSectionBlock{
			key:        key,
			label:      truncateReviewSectionLabel(labelRaw),
			searchText: normalizeReviewSearchText(bodyRaw),
		})
	}

	for idx < len(lines) {
		line := lines[idx]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			idx++
			continue
		}

		if m := mdFenceRe.FindStringSubmatch(trimmed); m != nil {
			fence := m[1]
			lang := m[2]
			fenceChar := fence[:1]
			idx++
			var buf []string
			for idx < len(lines) {
				cur := strings.TrimSpace(lines[idx])
				if strings.HasPrefix(cur, strings.Repeat(fenceChar, len(fence))) &&
					strings.TrimSpace(strings.TrimLeft(cur[len(fence):], fenceChar)) == "" {
					idx++
					break
				}
				buf = append(buf, lines[idx])
				idx++
			}
			label := "code"
			if lang != "" {
				label = "code (" + lang + ")"
			}
			push(label, strings.Join(buf, " "))
			continue
		}

		if mdSVGStartRe.MatchString(trimmed) {
			svgLines := []string{line}
			closed := mdSVGEndRe.MatchString(trimmed)
			idx++
			for !closed && idx < len(lines) {
				svgLines = append(svgLines, lines[idx])
				if mdSVGEndRe.MatchString(strings.TrimSpace(lines[idx])) {
					closed = true
				}
				idx++
			}
			push("diagram", strings.Join(svgLines, " "))
			continue
		}

		if mdHRRe.MatchString(trimmed) {
			push("---", "---")
			idx++
			continue
		}

		if m := mdHeadingRe.FindStringSubmatch(trimmed); m != nil {
			push(m[2], m[2])
			idx++
			continue
		}

		if strings.Contains(line, "|") && idx+1 < len(lines) && isReviewTableSeparator(lines[idx+1]) {
			headers := splitReviewTableRow(line)
			var tableText []string
			tableText = append(tableText, strings.Join(headers, " "))
			idx += 2
			for idx < len(lines) && strings.Contains(lines[idx], "|") && strings.TrimSpace(lines[idx]) != "" {
				tableText = append(tableText, strings.Join(splitReviewTableRow(lines[idx]), " "))
				idx++
			}
			push(strings.Join(headers, " | "), strings.Join(tableText, " "))
			continue
		}

		if mdBlockquoteRe.MatchString(line) {
			var qLines []string
			for idx < len(lines) && mdBlockquoteRe.MatchString(lines[idx]) {
				q := strings.TrimSpace(lines[idx])
				q = strings.TrimSpace(strings.TrimPrefix(q, ">"))
				qLines = append(qLines, q)
				idx++
			}
			if len(qLines) > 0 && qLines[0] != "" {
				push(qLines[0], strings.Join(qLines, " "))
			} else {
				push("quote", strings.Join(qLines, " "))
			}
			continue
		}

		ulM := mdULRe.FindStringSubmatch(line)
		olM := mdOLRe.FindStringSubmatch(line)
		if ulM != nil || olM != nil {
			ordered := olM != nil
			firstText := ""
			var listItems []string
			baseCols := 0
			for _, ch := range line {
				if ch == ' ' {
					baseCols++
				} else if ch == '\t' {
					baseCols += 4
				} else {
					break
				}
			}
			for idx < len(lines) {
				cur := lines[idx]
				mUl := mdULRe.FindStringSubmatch(cur)
				mOl := mdOLRe.FindStringSubmatch(cur)
				curOrdered := mOl != nil
				m := mUl
				if ordered {
					if mOl != nil {
						m = mOl
					}
				} else if mUl == nil && mOl != nil {
					m = mOl
				}
				if m == nil {
					break
				}
				curCols := 0
				for _, ch := range cur {
					if ch == ' ' {
						curCols++
					} else if ch == '\t' {
						curCols += 4
					} else {
						break
					}
				}
				if curCols <= baseCols && curOrdered != ordered {
					break
				}
				if firstText == "" {
					firstText = m[1]
				}
				listItems = append(listItems, m[1])
				idx++
			}
			if firstText == "" {
				firstText = "list"
			}
			push(firstText, strings.Join(listItems, " "))
			continue
		}

		var pLines []string
		for idx < len(lines) {
			cur := lines[idx]
			curTrim := strings.TrimSpace(cur)
			if curTrim == "" {
				break
			}
			if len(pLines) > 0 && (mdHeadingRe.MatchString(curTrim) ||
				mdFenceRe.MatchString(curTrim) ||
				mdBlockquoteRe.MatchString(cur) ||
				mdULRe.MatchString(cur) ||
				mdOLRe.MatchString(cur) ||
				mdHRRe.MatchString(curTrim) ||
				mdSVGStartRe.MatchString(curTrim)) {
				break
			}
			pLines = append(pLines, cur)
			idx++
		}
		joined := strings.Join(pLines, " ")
		push(joined, joined)
	}

	return out
}

// reviewSectionLabels parses markdown blocks in the same sequence as
// web/public-review/markdown.ts (sec-1 .. sec-N) and returns readable
// plain-text labels keyed by section_key.
func reviewSectionLabels(markdown string) map[string]string {
	blocks := parseReviewMarkdownBlocks(markdown)
	out := make(map[string]string, len(blocks))
	for _, b := range blocks {
		out[b.key] = b.label
	}
	return out
}

func resolveCommentSectionLabelFromBlocks(sectionKey, storedLabel, quoteText string, blocks []reviewSectionBlock, labels map[string]string) string {
	if clean := strings.TrimSpace(storedLabel); clean != "" {
		return clean
	}
	normQuote := normalizeReviewSearchText(quoteText)
	if normQuote != "" && len(blocks) > 0 {
		for _, b := range blocks {
			if b.key == sectionKey && strings.Contains(b.searchText, normQuote) {
				return b.label
			}
		}
		probe := normQuote
		if runes := []rune(probe); len(runes) > 48 {
			probe = string(runes[:48])
		}
		for _, b := range blocks {
			if strings.Contains(b.searchText, normQuote) || (probe != normQuote && strings.Contains(b.searchText, probe)) {
				return b.label
			}
		}
	}
	if lbl := strings.TrimSpace(labels[sectionKey]); lbl != "" {
		return lbl
	}
	return sectionKey
}

func enrichCommentsSectionLabels(comments []db.ReviewComment, markdown string) []db.ReviewComment {
	blocks := parseReviewMarkdownBlocks(markdown)
	labels := make(map[string]string, len(blocks))
	for _, b := range blocks {
		labels[b.key] = b.label
	}
	out := make([]db.ReviewComment, len(comments))
	for i, c := range comments {
		c.SectionLabel = resolveCommentSectionLabelFromBlocks(c.SectionKey, c.SectionLabel, c.QuoteText, blocks, labels)
		out[i] = c
	}
	return out
}
