package cardpolicy

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
)

// AskText is what questions ask, for telling the same question again apart: their words, without spaces, punctuation
// or case.
func AskText(questions []proto.Question) string {
	var b strings.Builder
	for _, q := range questions {
		for _, r := range strings.ToLower(q.Question) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// SameAsk: a and b (AskText's) ask the same thing, word for word or nearly (an agent saying its line again rewords a
// little: "wait for the runner + release", "wait for the runner and release").
func SameAsk(a, b string) bool {
	if a == b {
		return true
	}
	pairs := func(s string) map[[2]rune]int {
		r := []rune(s)
		out := map[[2]rune]int{}
		for i := 0; i+1 < len(r); i++ {
			out[[2]rune{r[i], r[i+1]}]++
		}
		return out
	}
	pa, pb := pairs(a), pairs(b)
	na, nb, both := 0, 0, 0
	for k, n := range pa {
		na += n
		both += min(n, pb[k])
	}
	for _, n := range pb {
		nb += n
	}
	return na+nb > 0 && float64(2*both)/float64(na+nb) >= 0.8
}
