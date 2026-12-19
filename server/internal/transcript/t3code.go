package transcript

import (
	"strings"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// T3 Code (docs/integrations/engines.md "T3 Code") runs Claude Code through its SDK, and the transcript it writes has
// entrypoint "t3-code". In front of a message an agent or a tool sent rather than a person typed, T3 Code writes a line
// the model reads, then a blank line:
//
//	[T3 Code: this message came through T3 Code's tools, not from the user typing in this chat.]
//
// (or that the agent of another thread, or a scheduled task, sent it). The node sends Persona's messages to a thread
// with T3 Code's command line, so every one of them comes with that note, and what Persona put at the front of its text
// is not at the front any more: its provenance block (prompts.MessageSourceText, prompts.RelayMessageText), which is
// read only as a leading block. An A2A request's relay id went unread, so the task stayed "working" after the thread
// answered, and a relayed message read as the owner's own words.
//
// The note goes where a Persona context block follows it: that block says who sent the message, the note only that
// some tool did. It goes too from the line of a message Persona sent itself, which the node ties to that send
// (CutT3CodeNote, node/echo.go): Persona's own record of the send says who sent it. Anywhere else it stays as written:
// before another agent's words it is the only sign that the owner did not write them, and in a transcript T3 Code did
// not write someone typed it.

// t3codeEntrypoint is the entrypoint of the transcript lines T3 Code writes.
const t3codeEntrypoint = "t3-code"

// t3codeNoteRe is T3 Code's sender note: one bracketed line and a blank line, at the very start.
var t3codeNoteRe = lazyre.New(`^\[T3 Code: [^\r\n]*\](?:\r?\n){2}`)

// withoutT3CodeNote is s without T3 Code's sender note when T3 Code wrote it (entrypoint) and a Persona context block
// follows it; s as it is otherwise.
func withoutT3CodeNote(s, entrypoint string) string {
	if entrypoint != t3codeEntrypoint {
		return s
	}
	rest, ok := CutT3CodeNote(s)
	if !ok || !strings.HasPrefix(rest, "<") {
		return s
	}
	if blocks, _ := compat.FindLeadingContextBlocks(rest); len(blocks) == 0 {
		return s
	}
	return rest
}

// CutT3CodeNote is s without T3 Code's sender note at its very start, whatever follows it, and whether it had one. It
// is for a reader that knows who sent the line from somewhere else: the node, for the line of a message it sent a
// thread itself (node/echo.go).
func CutT3CodeNote(s string) (string, bool) {
	if !strings.HasPrefix(s, "[T3 Code: ") {
		return s, false
	}
	m := t3codeNoteRe.FindStringIndex(s)
	if m == nil {
		return s, false
	}
	return s[m[1]:], true
}
