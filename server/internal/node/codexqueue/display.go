package codexqueue

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// personaBlockRe matches one leading generated <persona-...> block. The context
// snapshot is stored as its own text input item ahead of the user's words, so
// the wire text of a queued assistant message starts with it; the queue strip
// must show the owner's words, not the snapshot (Claude's projection stores
// only the user text).
var personaBlockRe = lazyre.New(`(?s)^\s*<persona-[a-z0-9-]+(?:\s[^>]*)?>.*?</persona-[a-z0-9-]+>\s*`)

// DisplayText strips leading persona context/view-error blocks
// from a wire queue text, leaving the user's own words.
func DisplayText(full string) string {
	s := full
	for {
		loc := personaBlockRe.FindStringIndex(s)
		if loc == nil {
			break
		}
		s = s[loc[1]:]
	}
	return strings.TrimSpace(s)
}

// DisplayTexts is DisplayText of each text.
func DisplayTexts(texts []string) []string {
	out := make([]string, len(texts))
	for i, t := range texts {
		out[i] = DisplayText(t)
	}
	return out
}
