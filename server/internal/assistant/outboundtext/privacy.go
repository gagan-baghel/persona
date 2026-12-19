package outboundtext

import (
	"html"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/outboundscan"
)

// PrivacySignal is the privacy screen's rule check on a message's text: whether outboundscan finds a private detail
// once HTML entities are decoded and full-width ASCII forms (！ to ～) are folded to ASCII, so that neither hides one.
// The screen's setting and its model check stay with the root (outbound_privacy.go), which reads the store and the
// models.
func PrivacySignal(text string) bool {
	normalized := strings.Map(func(r rune) rune {
		if r >= '！' && r <= '～' {
			return r - '！' + '!'
		}
		return r
	}, html.UnescapeString(text))
	return outboundscan.HasSignal(normalized)
}
