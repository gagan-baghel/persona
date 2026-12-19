package translatesegment

import (
	"strings"
	"unicode"
)

// ForeignScript reports whether text is in another writing system than target's. Scripts, not languages: English
// mail is translated for a Chinese target, French is not for an English one (both Latin). Too little text says no.
func ForeignScript(text, target string) bool {
	var han, kana, hangul, latin, cyrillic, letters int
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Latin, r):
			latin++
		case unicode.Is(unicode.Cyrillic, r):
			cyrillic++
		default:
			continue
		}
		letters++
	}
	if letters < 12 {
		return false
	}
	share := func(n int) float64 { return float64(n) / float64(letters) }
	switch strings.SplitN(target, "-", 2)[0] {
	case "zh":
		// Latin words inside Chinese mail (names, code) are common: Chinese is a fifth of the letters at least.
		return share(han) < 0.2 || share(kana) > 0.1
	case "ja":
		return share(kana) < 0.05
	case "ko":
		return share(hangul) < 0.2
	case "ru":
		return share(cyrillic) < 0.3
	default:
		return share(latin) < 0.5
	}
}
