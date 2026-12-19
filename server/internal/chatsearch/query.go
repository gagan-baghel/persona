package chatsearch

import (
	"slices"
	"strings"
	"unicode"
)

// searchMaxRunes is the longest query read; searchMaxWords the most words of it that must all match.
const (
	searchMaxRunes = 200
	searchMaxWords = 8
)

// QueryPrefix bounds the trimmed query before normalization can expand or combine runes.
func QueryPrefix(q string) string {
	r := []rune(strings.TrimSpace(q))
	if len(r) > searchMaxRunes {
		r = r[:searchMaxRunes]
	}
	return string(r)
}

// DistinctWords takes the first distinct words of a folded query in input order.
func DistinctWords(folded string) []string {
	var out []string
	for _, w := range strings.Fields(folded) {
		if len(out) == searchMaxWords {
			break
		}
		if !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// Holds reports whether folded contains every word of a nonempty query.
func Holds(folded string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(folded, w) {
			return false
		}
	}
	return len(words) > 0
}

// How much of the text a snippet shows before and after the first match, in characters.
const (
	snippetBefore = 40
	snippetAfter  = 80
)

// Window shows the window around a match in original rune positions [first, after).
// An empty match shows the start of the body.
func Window(runes []rune, first, after int) string {
	start, end := 0, min(len(runes), snippetBefore+snippetAfter)
	if after > first {
		start, end = max(0, first-snippetBefore), min(len(runes), after+snippetAfter)
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(searchOneLine(string(runes[start:end])))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

// searchOneLine joins a text's lines with a space, as the apps' snippets do.
func searchOneLine(s string) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := range lines {
		lines[i] = strings.TrimFunc(lines[i], unicode.IsSpace)
	}
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return l == "" }), " ")
}
