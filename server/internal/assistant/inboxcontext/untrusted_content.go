package inboxcontext

import (
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// External PR/review text is untrusted input: it is wrapped in an explicit envelope so prompt injection cannot
// escape the delimiter, and any embedded closing tag is neutralized (#34981 moves this pure rule out of the
// assistant root package).

const (
	// UntrustedOpenTag opens the envelope; attributes follow it.
	UntrustedOpenTag = "<untrusted_external_content"
	// UntrustedCloseTag closes the envelope.
	UntrustedCloseTag = "</untrusted_external_content>"
	// UntrustedBodyLimit caps the embedded external body in runes.
	UntrustedBodyLimit = 2000
)

var untrustedClosingTag = lazyre.New(`(?i)</untrusted_external_content`)

// WrapUntrustedExternalContent encloses external PR/review text in an explicit untrusted-content envelope and
// neutralizes any embedded closing tag so untrusted text cannot break out of the delimiter.
func WrapUntrustedExternalContent(source, author, prURL, headSHA, body string) string {
	sanitized := untrustedClosingTag.ReplaceAllStringFunc(textfmt.Clip(strings.TrimSpace(body), UntrustedBodyLimit), func(tag string) string {
		return "&lt;" + tag[1:]
	})
	var attrs strings.Builder
	fmt.Fprintf(&attrs, `source=%q`, source)
	if author != "" {
		fmt.Fprintf(&attrs, ` author=%q`, textfmt.OneLine(author))
	}
	fmt.Fprintf(&attrs, ` pr_url=%q head_sha=%q`, prURL, headSHA)
	if sanitized == "" {
		return fmt.Sprintf("%s %s>(no inline body; inspect the PR thread directly)%s",
			UntrustedOpenTag, attrs.String(), UntrustedCloseTag)
	}
	return fmt.Sprintf("%s %s>\n%s\n%s", UntrustedOpenTag, attrs.String(), sanitized, UntrustedCloseTag)
}
