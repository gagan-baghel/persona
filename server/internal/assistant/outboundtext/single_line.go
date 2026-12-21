package outboundtext

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// SingleLine strips ANSI/CSI/OSC/DCS/SOS/PM/APC terminal escapes, C0/C1 controls, invalid UTF-8, Unicode
// format/BiDi controls, and line separators, collapses whitespace into a single line, and clips cleanly at rune
// boundaries to at most maxRunes (none when maxRunes <= 0).
func SingleLine(raw string, maxRunes int) string {
	valid := strings.ToValidUTF8(raw, "")
	stripped := textfmt.StripTerminalEscapes(valid)
	var b strings.Builder
	b.Grow(len(stripped))
	for _, r := range stripped {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x2028 || r == 0x2029 {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || IsUnsafeBidiRune(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 || clean == "" {
		return clean
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}
