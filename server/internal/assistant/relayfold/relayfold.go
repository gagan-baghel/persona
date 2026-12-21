// Package relayfold renders the index a folded block of quiet conversation relays shows in place of a leading excerpt
// (#34743): each relay's usual header and the start of its text, sized to the event's excerpt budget. The assistant
// root folds the relays and stores them in full for expand_event; this package only computes from its arguments.
//
//persona:layer library
package relayfold

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/prompts"
)

// StartBytes is the shortest start of a relay's text worth listing; below it the index lists fewer relays and counts
// the rest instead.
const StartBytes = 48

// Index renders each relay with its usual header and the start of its text, cut so the whole index fits limit bytes
// once JSON-encoded. Relays that do not fit even with the shortest start are counted in a closing line.
func Index(items []prompts.RelayLaterItem, language string, limit int) string {
	if len(items) == 0 {
		return ""
	}
	fits := func(index string) bool {
		encoded, _ := json.Marshal(index)
		return len(encoded)-2 <= limit
	}
	for n := min(len(items), limit/StartBytes); n > 0; n-- {
		for room := limit / n; room >= StartBytes; room = room * 4 / 5 {
			shown := slices.Clone(items[:n])
			for i := range shown {
				shown[i].Text = start(shown[i].Text, room)
			}
			_, index, _ := strings.Cut(prompts.RenderRelayLater(prompts.RelayLater{Language: language, Items: shown}), "\n")
			_, index, _ = strings.Cut(index, "\n")
			index = strings.TrimSpace(strings.TrimSuffix(index, "</persona-context>"))
			if more := len(items) - n; more > 0 {
				index += "\n" + prompts.RenderRelayLaterMore(more)
			}
			if fits(index) {
				return index
			}
		}
	}
	return prompts.RenderRelayLaterMore(len(items))
}

// start is text on one line, cut to at most limit bytes at a UTF-8 boundary and marked when cut.
func start(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if len(text) <= limit {
		return text
	}
	const mark = "…"
	cut := limit - len(mark)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + mark
}
