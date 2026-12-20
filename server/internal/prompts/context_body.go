package prompts

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// closingTag is anything a reader of a message could take for the end of a context block: either generation,
// any case, spaces around the slash and before '>'.
var closingTag = lazyre.New(`(?i)<\s*/\s*` + compat.ContextPattern() + `\s*>`)

// contextTag matches any literal opening or closing context tag prefix (either generation, any case, optional
// spaces around the slash), even without a closing '>'.
var contextTag = lazyre.New(`(?i)<(\s*/?\s*` + compat.ContextPattern() + `\b)`)

// escapedContextTag matches the entity-escaped form written by ContextBody.
var escapedContextTag = lazyre.New(`(?i)&lt;(\s*/?\s*` + compat.ContextPattern() + `\b)`)

// guestBodyTag matches the client-parsed attachment wrapper a block-outer visitor question must never be able to
// forge. The Lark DM admission path rejects real image/file messages, so any <attached_images> in a visitor
// question is typed text; leaving it live would make web/Android strip the question and invent a thumbnail.
var guestBodyTag = lazyre.New(`(?i)<(\s*/?\s*attached_images\b)`)

// ContextBody makes text safe to go inside a context block: every literal opening or closing context tag has its
// '<' written as '&lt;' so nothing inside the body can close the block, trigger snapshot stripping, or be rewritten
// by compatibility adapters, while readers can restore the original text losslessly. Replacing '<' with '&lt;'
// never joins surrounding fragments into a new tag, so one linear pass suffices. Templates call it as 'ctx'.
func ContextBody(s string) string {
	if !strings.ContainsRune(s, '<') {
		return s
	}
	return contextTag.ReplaceAllString(s, "&lt;$1")
}

// GuestQuestionBody renders the block-outer visitor question: it applies ContextBody's context-tag escaping and
// additionally neutralizes client attachment wrappers such as <attached_images>. The clients restore the literal
// tag text for display only after their attachment extraction, so a forged block is shown as words, never parsed as
// a real photo. Templates call it as 'guestBody'.
func GuestQuestionBody(s string) string {
	if !strings.ContainsRune(s, '<') {
		return s
	}
	s = ContextBody(s)
	return guestBodyTag.ReplaceAllString(s, "&lt;$1")
}

// UnescapeContextBody restores literal context tags escaped by ContextBody.
func UnescapeContextBody(s string) string {
	if !strings.ContainsRune(s, '&') {
		return s
	}
	return escapedContextTag.ReplaceAllString(s, "<$1")
}

// QuoteUntrusted is s as one JSON string (double quotes, backslashes, control characters, U+2028 and U+2029
// escaped) in which '<' and '>' are written \u003c and \u003e too, so text somebody else wrote (a mail subject copied
// into a title) can neither end the string it sits in, start a new line or list item, nor spell a tag of any kind
// inside a context block. The reader still gets every character back. Templates call it as 'quote'.
func QuoteUntrusted(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)              // '&' stays itself; '<' and '>' are written below
	if err := enc.Encode(s); err != nil { // a string always encodes: a fallback only for the impossible
		return `""`
	}
	out := strings.TrimSuffix(b.String(), "\n")
	return strings.NewReplacer("<", `\u003c`, ">", `\u003e`).Replace(out)
}
