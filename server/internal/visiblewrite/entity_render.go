package visiblewrite

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/entityref"
)

// IsSafeHTTPURL reports whether raw is a well-formed, single-line http:// or https:// URL with a
// non-empty host and no userinfo, whitespace, control/format characters, or unsafe markup delimiters.
func IsSafeHTTPURL(raw string) bool {
	if raw == "" {
		return false
	}
	// Reject leading/trailing control characters, newlines, or invisible format runes BEFORE trimming.
	for _, r := range raw {
		if unicode.IsControl(r) || isInvisibleControlRune(r) {
			return false
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) {
			return false
		}
		switch r {
		case '\\', '<', '>', '"', '`':
			return false
		}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	if parsed.User != nil {
		return false
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return parsed.Host != "" && parsed.Hostname() != ""
}

// RenderEntityRef deterministically renders ref into format using display-first semantics and
// fail-closed URL validation. It never leaks opaque internal_key identifiers when a display name
// or URL is available, and uses the explicit anti-hallucination fallback when both are absent.
func RenderEntityRef(ref entityref.Ref, format ContentFormat) string {
	if !ref.Valid() {
		return ""
	}
	if !format.Valid() {
		format = FormatPlain
	}

	hasName := ref.HasDisplayName()
	name := ref.DisplayName()
	rawURL := ref.DisplayURL()
	hasURL := ref.HasDisplayURL() && IsSafeHTTPURL(rawURL)

	switch format {
	case FormatMarkdown:
		if ref.HasDisplayURL() && !hasURL {
			// Defense in depth: never emit an unsafe URL, and keep Markdown label escaping.
			return escapeMarkdownText(renderPlainEntityRef(ref, name, "", hasName, false))
		}
		return ref.ProjectHuman()

	case FormatHTML, FormatXMLFragment:
		return renderHTMLEntityRef(ref, name, rawURL, hasName, hasURL)

	default:
		return renderPlainEntityRef(ref, name, rawURL, hasName, hasURL)
	}
}

// RenderMentionRef deterministically renders an authorized MentionRef into format.
func RenderMentionRef(m MentionRef, format ContentFormat) string {
	if !m.Valid() {
		return ""
	}
	if !format.Valid() {
		format = FormatPlain
	}
	if format == FormatHTML || format == FormatXMLFragment {
		if m.RawToken() != "" && isAtXMLTag(m.RawToken()) {
			return m.RawToken()
		}
		label := m.DisplayName()
		if label == "" {
			label = strings.TrimPrefix(m.RawToken(), "@")
		}
		if label == "" {
			label = m.ID()
		}
		return "@" + html.EscapeString(strings.TrimPrefix(label, "@"))
	}
	if m.DisplayName() != "" {
		return "@" + strings.TrimPrefix(m.DisplayName(), "@")
	}
	if m.RawToken() != "" && !isAtXMLTag(m.RawToken()) {
		return "@" + strings.TrimPrefix(m.RawToken(), "@")
	}
	if m.ID() != "" {
		return "@" + strings.TrimPrefix(m.ID(), "@")
	}
	return ""
}

var markdownTextEscaper = strings.NewReplacer(
	`\`, `\\`,
	`[`, `\[`,
	`]`, `\]`,
)

func escapeMarkdownText(s string) string {
	return markdownTextEscaper.Replace(s)
}

var markdownURLEscaper = strings.NewReplacer(
	`\`, `%5C`,
	`(`, `%28`,
	`)`, `%29`,
)

func escapeMarkdownURL(rawURL string) string {
	return markdownURLEscaper.Replace(rawURL)
}

func renderPlainEntityRef(ref entityref.Ref, name, safeURL string, hasName, hasURL bool) string {
	switch {
	case hasName && hasURL:
		return fmt.Sprintf("%s (%s)", name, safeURL)
	case hasName:
		if ref.Role().IsHumanReference() && !containsStandaloneTokenFold(name, ref.MachineKey()) {
			return fmt.Sprintf("%s (%s)", name, ref.MachineKey())
		}
		return name
	case hasURL:
		if ref.Role().IsHumanReference() {
			return fmt.Sprintf("%s %s (%s)", ref.Kind().String(), ref.MachineKey(), safeURL)
		}
		return fmt.Sprintf("unnamed %s (%s)", ref.Kind().String(), safeURL)
	default:
		if ref.Role().IsHumanReference() {
			return ref.Kind().String() + " " + ref.MachineKey()
		}
		return fmt.Sprintf("unnamed %s, id %s", ref.Kind().String(), ref.MachineKey())
	}
}

func renderHTMLEntityRef(ref entityref.Ref, name, safeURL string, hasName, hasURL bool) string {
	switch {
	case hasName && hasURL:
		return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(safeURL), html.EscapeString(name))
	case hasName:
		label := name
		if ref.Role().IsHumanReference() && !containsStandaloneTokenFold(name, ref.MachineKey()) {
			label = fmt.Sprintf("%s (%s)", name, ref.MachineKey())
		}
		return html.EscapeString(label)
	case hasURL:
		label := fmt.Sprintf("unnamed %s", ref.Kind().String())
		if ref.Role().IsHumanReference() {
			label = ref.Kind().String() + " " + ref.MachineKey()
		}
		return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(safeURL), html.EscapeString(label))
	default:
		if ref.Role().IsHumanReference() {
			return html.EscapeString(ref.Kind().String() + " " + ref.MachineKey())
		}
		return html.EscapeString(fmt.Sprintf("unnamed %s, id %s", ref.Kind().String(), ref.MachineKey()))
	}
}

func containsStandaloneTokenFold(haystack, needle string) bool {
	return containsStandaloneToken(strings.ToLower(haystack), strings.ToLower(needle))
}

func containsStandaloneToken(haystack, needle string) bool {
	if needle == "" || len(needle) > len(haystack) {
		return false
	}
	firstRune, _ := utf8.DecodeRuneInString(needle)
	lastRune, _ := utf8.DecodeLastRuneInString(needle)
	checkLeft := isIdentContinuation(firstRune)
	checkRight := isIdentContinuation(lastRune)

	offset := 0
	for offset <= len(haystack)-len(needle) {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)

		leftOK := true
		if checkLeft && start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(haystack[:start])
			leftOK = !isIdentContinuation(prev)
		}
		rightOK := true
		if checkRight && end < len(haystack) {
			next, _ := utf8.DecodeRuneInString(haystack[end:])
			rightOK = !isIdentContinuation(next)
		}
		if leftOK && rightOK {
			return true
		}
		_, step := utf8.DecodeRuneInString(haystack[start:])
		offset = start + max(step, 1)
	}
	return false
}

func isIdentContinuation(r rune) bool {
	if r == '_' || unicode.IsDigit(r) {
		return true
	}
	if unicode.IsLetter(r) && !isCJKRune(r) {
		return true
	}
	return false
}

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r)
}

func isInvisibleControlRune(r rune) bool {
	return unicode.Is(unicode.Cf, r)
}
