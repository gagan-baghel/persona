package sessionsearch

import (
	"github.com/nwverse/persona/server/internal/chatsearch/searchtext"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// ItemText is the text of it that sessions.search indexes, and the role a hit on it reports. ok is false for
// an item the search never looks inside (thinking, images, an injected or delivered message: the same items
// searchtext.IndexText already excludes) or, without includeTools, a tool call or its output. The text returned is
// never redacted yet: HitFor redacts it before it ever becomes a snippet.
func ItemText(it proto.Item, includeTools bool) (text, role string, ok bool) {
	if text, ok := searchtext.IndexText(it); ok {
		return text, it.Role, true
	}
	if !includeTools {
		return "", "", false
	}
	switch it.Kind {
	case proto.KindToolUse:
		text := it.ToolName
		if args := proto.RedactArgs(it.ToolInput); args != "" {
			text += "\n" + args
		}
		if text == "" {
			return "", "", false
		}
		return text, "tool", true
	case proto.KindToolResult:
		if it.Text == "" {
			return "", "", false
		}
		return it.Text, "tool", true
	default:
		return "", "", false
	}
}

// HitFor is the hit words makes on text, or ok=false when there is none to show. It redacts text whole
// before cutting a snippet from it (transcript.SanitizeShareText, then searchtext.Snippet), as
// docs/plans/plan-session-search.md "Privacy and redaction" requires: a credential split across a snippet's edge
// is never shown half-redacted, and a match that SanitizeShareText's own replacement swallowed is not a match
// anymore — searchtext.Matches on the *sanitized* text is both the only existence check this function needs and the
// rule that drops a hit whose matched words fell inside a redacted span, since a word redaction consumed is no
// longer a substring of the sanitized text at all. SanitizeShareText's own error (a component over its size limit,
// share_sanitize.go ErrShareComponentLimit) drops the hit rather than show unchecked text.
func HitFor(text string, words []string) (snippet string, ranges [][2]int, ok bool) {
	sanitized, err := transcript.SanitizeShareText(text)
	if err != nil {
		return "", nil, false
	}
	if !searchtext.Matches(sanitized, words) {
		return "", nil, false
	}
	snippet, ranges = searchtext.Snippet(sanitized, words)
	return snippet, ranges, true
}
