package titlelang

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// localTabWord recognizes a word of at least three ASCII letters. Digits adjoining
// the letters are part of the same token, as in PR123 or P1.
var localTabWord = lazyre.New(`(?:^|[^a-zA-Z0-9])[a-zA-Z]{3,}(?:[^a-zA-Z0-9]|$)`)

// LocalTabName starts an Agent without a model call. If the first line has text
// outside ASCII or the slug would leave only fragments, use the "persona" placeholder so
// the background naming pass can replace it with a localized readable title.
func LocalTabName(prompt string) string {
	line := tabNameFirstLine(prompt)
	if strings.ContainsFunc(line, func(r rune) bool {
		return r > unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r))
	}) {
		return "persona"
	}
	slug := TabSlug(line)
	// Check the source as well as the result. Stripping punctuation can join
	// short fragments into a word, and truncation can cut off the useful text.
	if localTabWord.MatchString(line) && localTabWord.MatchString(slug) {
		return slug
	}
	return "persona"
}

func tabNameFirstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// TabSlug keeps lowercase ASCII letters and digits with single hyphens, at most 24 characters,
// for synchronous local placeholders before background model naming lands.
func TabSlug(s string) string {
	s = tabNameFirstLine(s)
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '/':
			dash = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	return strings.Trim(b.String()[:min(b.Len(), 24)], "-")
}
