package textfmt

import (
	"strings"
	"unicode/utf8"
)

// Bigrams returns the adjacent rune pairs used by lightweight duplicate similarity. Whitespace, punctuation and
// ASCII characters outside letters/digits are dropped, so Chinese and Latin text use the same ranking signal.
func Bigrams(s string) []string {
	var r []rune
	for _, c := range strings.ToLower(s) {
		if c == ' ' || c == '\t' || utf8.RuneLen(c) == 1 && !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') ||
			strings.ContainsRune("，。、：；！？「」（）《》【】·…—", c) {
			continue
		}
		r = append(r, c)
	}
	out := make([]string, 0, len(r))
	for i := 0; i+1 < len(r); i++ {
		out = append(out, string(r[i:i+2]))
	}
	return out
}
