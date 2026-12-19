package transcript

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// t3codeToolsNote is the line T3 Code writes in front of a message its command line or MCP tools sent, the way the node
// sends Persona's messages to a thread.
const t3codeToolsNote = "[T3 Code: this message came through T3 Code's tools, not from the user typing in this chat.]"

func t3codeUserLine(t *testing.T, entrypoint, text string) []byte {
	t.Helper()
	line, err := json.Marshal(map[string]any{"type": "user", "uuid": "u1", "timestamp": "2026-12-13T05:48:28.409Z",
		"entrypoint": entrypoint, "message": map[string]any{"role": "user", "content": text}})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func t3codeUserItem(t *testing.T, entrypoint, text string) proto.Item {
	t.Helper()
	var m Meta
	items := ParseLine(0, t3codeUserLine(t, entrypoint, text), &m)
	if len(items) != 1 || items[0].Role != "user" || items[0].Kind != proto.KindText {
		t.Fatalf("items = %+v, want one user text", items)
	}
	return items[0]
}

// An A2A request Persona delivered to a T3 Code thread on Claude: T3 Code wrote its note in front of Persona's
// provenance block, so the block was not the message's leading one, the relay id was not read and the task never left
// "working" after the thread answered. The note goes where Persona's block follows it.
func TestT3CodeNoteBeforePersonaBlockIsDropped(t *testing.T) {
	relay := "persona-a2a-2913de195255789e2aad7706ea0dea28-1"
	source := &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "b4d5b896-44d7-4984-926d-4b719c5050fd",
		Title: "Studio/b4d5b896-44d7-4984-926d-4b719c5050fd"}
	delivered := prompts.RelayMessageText("Count the open items in roadmap.md.", source, relay)
	if prompts.RelayMessageID(delivered) != relay {
		t.Fatalf("fixture: Persona's own text does not carry relay %q", relay)
	}
	for _, sep := range []string{"\n\n", "\r\n\r\n"} {
		it := t3codeUserItem(t, "t3-code", t3codeToolsNote+sep+delivered)
		if got := prompts.RelayMessageID(it.Text); got != relay {
			t.Errorf("sep %q: relay id %q, want %q; text %q", sep, got, relay, it.Text)
		}
		if strings.Contains(it.Text, "[T3 Code:") {
			t.Errorf("sep %q: T3 Code's note is still in the text: %q", sep, it.Text)
		}
		if src := prompts.ItemSource(it); src == nil || src.Kind != proto.SourceConversation || src.ConversationID != source.ConversationID {
			t.Errorf("sep %q: source %+v, want the sending conversation", sep, src)
		}
	}

	// Any of T3 Code's notes (an agent of another thread, a scheduled task) before a Persona block: the block says who
	// sent it.
	other := `[T3 Code: the agent in T3 thread "thread_1" sent this message, not the user.]`
	if got := prompts.RelayMessageID(t3codeUserItem(t, "t3-code", other+"\n\n"+delivered).Text); got != relay {
		t.Errorf("another note: relay id %q, want %q", got, relay)
	}
}

// What stays as written: a note with nothing of Persona's after it (another agent's message: the only word that the
// owner did not write it), and the same text in a transcript T3 Code did not write (someone typed or pasted it).
func TestT3CodeNoteStaysOtherwise(t *testing.T) {
	delivered := prompts.RelayMessageText("hi", &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "c"},
		"persona-a2a-x-1")
	for _, c := range []struct{ name, entrypoint, text string }{
		{"another agent's words", "t3-code", t3codeToolsNote + "\n\nPlease review the diff."},
		{"Persona's block later in the text", "t3-code", t3codeToolsNote + "\n\nSee this:\n" + delivered},
		{"no blank line after the note", "t3-code", t3codeToolsNote + "\n" + delivered},
		{"typed in a terminal", "cli", t3codeToolsNote + "\n\n" + delivered},
		{"no entrypoint", "", t3codeToolsNote + "\n\n" + delivered},
	} {
		it := t3codeUserItem(t, c.entrypoint, c.text)
		if !strings.HasPrefix(it.Text, "[T3 Code: ") {
			t.Errorf("%s: note dropped: %q", c.name, it.Text)
		}
	}
}
