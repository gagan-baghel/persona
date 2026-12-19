package outboundtext_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
)

// SingleLine strips ANSI, BiDi and control characters and invalid UTF-8, and clips oversized text with an ellipsis.
func TestSingleLineSanitizes(t *testing.T) {
	const maxRunes = 200
	dirty := "\x1b[31mRed\x1b[0m \x1b]8;;https://example.com\x07Link\x1b]8;;\x07 " +
		"bad\u202Ebidi\u202C\u2066iso\u2069\u200Frlm\x00\x07\x7f\nline2\u2028sep " +
		string([]byte{0xff, 0xfe}) + strings.Repeat("字", 300)
	clean := outboundtext.SingleLine(dirty, maxRunes)
	if !utf8.ValidString(clean) {
		t.Fatalf("sanitized text is not valid UTF-8: %q", clean)
	}
	if got := utf8.RuneCountInString(clean); got != maxRunes || !strings.HasSuffix(clean, "…") {
		t.Fatalf("sanitized rune count = %d, want %d ending with an ellipsis: %q", got, maxRunes, clean)
	}
	for _, forbidden := range []string{"\x1b", "\u202E", "\u202C", "\u2066", "\u2069", "\u200F", "\x00", "\x07", "\x7f", "\n", "\r", "\u2028", "https://example.com"} {
		if strings.Contains(clean, forbidden) {
			t.Errorf("sanitized text still contains forbidden sequence %q: %q", forbidden, clean)
		}
	}
	if !strings.Contains(clean, "Red Link badbidiisorlm line2 sep") {
		t.Errorf("unexpected sanitized content: %q", clean)
	}
}
