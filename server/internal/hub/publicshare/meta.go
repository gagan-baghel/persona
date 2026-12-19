package publicshare

import (
	"bytes"
	"html"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/lazyre"
)

const (
	shareOGDefaultTitle = "Shared conversation"
	shareOGDescription  = "A shared read-only conversation on Persona."
)

var (
	shareTitleTagRe  = lazyre.New(`(?is)<title>.*?</title>`)
	shareSocialTagRe = lazyre.New(`(?is)\s*<meta\b[^>]*\b(?:property\s*=\s*["']og:[^"']*["']|name\s*=\s*["']twitter:[^"']*["'])[^>]*/?>`)
)

// SanitizeMetaTitle collapses control/whitespace runs into single spaces and
// caps the title at 160 runes while preserving UTF-8 boundaries.
func SanitizeMetaTitle(raw string) string {
	var b strings.Builder
	runes := 0
	space := false
	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			if runes > 0 {
				space = true
			}
			continue
		}
		if space {
			if runes >= 160 {
				break
			}
			b.WriteByte(' ')
			runes++
			space = false
		}
		if runes >= 160 {
			break
		}
		b.WriteRune(r)
		runes++
	}
	return b.String()
}

// InjectPageMeta writes safely escaped title and Open Graph / Twitter preview
// metadata (title and generic description only, never message content) while
// preserving robots noindex/noarchive and no-referrer directives.
func InjectPageMeta(doc []byte, title string) []byte {
	clean := SanitizeMetaTitle(title)
	docTitle := "Persona"
	ogTitle := shareOGDefaultTitle
	if clean != "" {
		docTitle = clean + " — Persona"
		ogTitle = clean
	}
	escDocTitle := html.EscapeString(docTitle)
	escOGTitle := html.EscapeString(ogTitle)
	escDesc := html.EscapeString(shareOGDescription)

	out := shareSocialTagRe.ReplaceAll(doc, nil)
	titleTag := []byte("<title>" + escDocTitle + "</title>")
	if shareTitleTagRe.Match(out) {
		out = shareTitleTagRe.Regexp().ReplaceAllLiteral(out, titleTag)
	}
	metaBlock := []byte(
		"\n    <meta property=\"og:type\" content=\"article\" />" +
			"\n    <meta property=\"og:site_name\" content=\"Persona\" />" +
			"\n    <meta property=\"og:title\" content=\"" + escOGTitle + "\" />" +
			"\n    <meta property=\"og:description\" content=\"" + escDesc + "\" />" +
			"\n    <meta name=\"twitter:card\" content=\"summary\" />" +
			"\n    <meta name=\"twitter:title\" content=\"" + escOGTitle + "\" />" +
			"\n    <meta name=\"twitter:description\" content=\"" + escDesc + "\" />\n  ")
	if idx := indexASCIICaseInsensitiveBytes(out, "</head>"); idx >= 0 {
		var buf bytes.Buffer
		buf.Grow(len(out) + len(metaBlock))
		buf.Write(out[:idx])
		buf.Write(metaBlock)
		buf.Write(out[idx:])
		return buf.Bytes()
	}
	return out
}

// indexASCIICaseInsensitiveBytes returns the byte offset of the first ASCII
// case-insensitive match of lowerNeedle (lowercase ASCII) in haystack, or -1
// if absent. Scanning haystack directly avoids byte-offset drift from Unicode
// runes whose UTF-8 byte length changes under bytes.ToLower.
func indexASCIICaseInsensitiveBytes(haystack []byte, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if len(haystack) < n {
		return -1
	}
	for i := 0; i <= len(haystack)-n; i++ {
		matched := true
		for j := 0; j < n; j++ {
			b := haystack[i+j]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			if b != lowerNeedle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
