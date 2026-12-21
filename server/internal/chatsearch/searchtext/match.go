package searchtext

import (
	"strings"
	"unicode/utf16"

	"github.com/nwverse/persona/server/internal/chatsearch"
	"golang.org/x/text/unicode/norm"
)

// Fold is what a search matches: NFKC (full and half width alike) and lower case.
func Fold(s string) string { return strings.ToLower(norm.NFKC.String(s)) }

// Words folds the bounded query as a whole, before splitting it into words.
func Words(q string) []string {
	return chatsearch.DistinctWords(Fold(chatsearch.QueryPrefix(q)))
}

// Matches checks raw text against the folded query words.
func Matches(text string, words []string) bool {
	return chatsearch.Holds(Fold(text), words)
}

// Snippet is the text around the first match of words in body, on one line, with "…" where it was cut, and the
// [start, end) of every match in it as UTF-16 offsets (as the apps count them); the start of body when no word is
// found in it rune by rune (a match only the whole text's normalization makes).
func Snippet(body string, words []string) (string, [][2]int) {
	runes := []rune(body)
	folded, from := searchFoldRunes(runes)
	first, after := 0, 0
	for _, w := range words {
		sub := []rune(w)
		if at := searchIndexRunes(folded, sub, 0); at >= 0 {
			first, after = from[at], from[at+len(sub)-1]+1
			break
		}
	}
	snippet := chatsearch.Window(runes, first, after)
	return snippet, searchMatchRanges(snippet, words)
}

// searchFoldRunes folds a text rune by rune, and for each folded rune the index of the rune it came from.
func searchFoldRunes(runes []rune) ([]rune, []int) {
	folded := make([]rune, 0, len(runes))
	from := make([]int, 0, len(runes))
	for i, r := range runes {
		for _, f := range Fold(string(r)) {
			folded = append(folded, f)
			from = append(from, i)
		}
	}
	return folded, from
}

func searchIndexRunes(s, sub []rune, at int) int {
	if len(sub) == 0 {
		return -1
	}
	for i := at; i+len(sub) <= len(s); i++ {
		match := true
		for j := range sub {
			if s[i+j] != sub[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// searchMatchRanges is every match of words in text as UTF-16 [start, end), in order, overlaps joined.
func searchMatchRanges(text string, words []string) [][2]int {
	runes := []rune(text)
	folded, from := searchFoldRunes(runes)
	// the UTF-16 offset each rune starts at, and the end
	at := make([]int, len(runes)+1)
	for i, r := range runes {
		at[i+1] = at[i] + len(utf16.Encode([]rune{r}))
	}
	marked := make([]bool, len(runes))
	for _, w := range words {
		sub := []rune(w)
		for i := searchIndexRunes(folded, sub, 0); i >= 0; i = searchIndexRunes(folded, sub, i+len(sub)) {
			for j := i; j < i+len(sub); j++ {
				marked[from[j]] = true
			}
		}
	}
	var out [][2]int
	for i := 0; i < len(runes); {
		if !marked[i] {
			i++
			continue
		}
		j := i
		for j < len(runes) && marked[j] {
			j++
		}
		out = append(out, [2]int{at[i], at[j]})
		i = j
	}
	return out
}
