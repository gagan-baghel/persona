package screen

import (
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// A message Claude Code took back (#24231, docs/protocol/protocol.md "Withdrawn messages"): Esc before any reply puts
// its words back into the input box, as typed when they were typed (wrapped across the box's rows), and a paste Claude
// collapsed as a placeholder for it (measured on 2.1.337):
//
//	[Pasted text #5]             a one-line paste (no line breaks)
//	[Pasted text #7 +1 lines]    a paste with K line breaks ("lines" also for one)
//
// The transcript keeps such a paste in <pasted_content id="…">…</pasted_content id="…"> (a short paste Claude shows
// whole is written without it), so the line says what the box must show.

// pastedBlockRE: one paste the transcript wrapped, its content between the tags (the wrapper puts a line break on each
// side of it).
var pastedBlockRE = lazyre.New(`(?s)<pasted_content(?:\s+id="[^"]*")?\s*>(.*?)</pasted_content(?:\s+id="[^"]*")?\s*>`)

// WithdrawnBoxHolds says the input box's text (Input.Text) is exactly the message raw, as its transcript line has it,
// put back by Claude: the same characters, spaces and line breaks aside (the box wraps rows), and in place of each
// paste the transcript wrapped, the placeholder with its count of line breaks (any paste number). Anything else, a word
// added, changed or missing, is someone's draft.
func WithdrawnBoxHolds(box, raw string) bool {
	b := squash(box)
	if b == "" || strings.TrimSpace(raw) == "" {
		return false
	}
	last := 0
	for _, m := range pastedBlockRE.FindAllStringSubmatchIndex(raw, -1) {
		var ok bool
		if b, ok = strings.CutPrefix(b, squash(raw[last:m[0]])); !ok {
			return false
		}
		paste := strings.TrimSuffix(strings.TrimPrefix(raw[m[2]:m[3]], "\n"), "\n")
		if b, ok = cutPastePlaceholder(b, strings.Count(paste, "\n")); !ok {
			return false
		}
		last = m[1]
	}
	return b == squash(raw[last:])
}

// cutPastePlaceholder cuts the placeholder of a paste with k line breaks off the start of s (spaces already dropped):
// "[Pastedtext#N]" for none, "[Pastedtext#N+klines]" for k.
func cutPastePlaceholder(s string, k int) (string, bool) {
	rest, ok := strings.CutPrefix(s, "[Pastedtext#")
	if !ok {
		return s, false
	}
	digits := 0
	for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	if digits == 0 {
		return s, false
	}
	rest = rest[digits:]
	want := "]"
	if k > 0 {
		want = "+" + strconv.Itoa(k) + "lines]"
	}
	if rest, ok = strings.CutPrefix(rest, want); !ok {
		return s, false
	}
	return rest, true
}
