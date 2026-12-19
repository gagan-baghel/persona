package conversationhistory

import (
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// assistant.messages marks a user message a voice call passed on, with the owner's own lines, and one with
// pasted-looking parts, with the words without them; the owner's plain words and the replies carry no mark (#28296).
func TestMessageMarksVoiceAndPastedWords(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	user := func(seq int, text, id string) proto.Item {
		return proto.Item{ID: "u", Seq: seq, TS: at, Role: "user", Kind: proto.KindText, Text: text, ClientMsgID: id}
	}
	voice := prompts.RenderVoiceDelegated(prompts.VoiceDelegated{Lang: "ja", Task: "明日の会議資料をまとめて。", // i18n-ignore: an invented voice task
		History: []prompts.VoiceLine{{Role: "user", Text: "明日の会議の資料、まとめておいてくれる？"}}}) // i18n-ignore: an invented spoken line
	msg, ok := Message(user(1, voice, "voice-0a1b2c3d4e5f6a7b"))
	if !ok || msg.Via != assistantwire.AssistantMessageViaVoice || msg.Text != "明日の会議資料をまとめて。" || // i18n-ignore: as above
		!slices.Equal(msg.Spoken, []string{"明日の会議の資料、まとめておいてくれる？"}) { // i18n-ignore: as above
		t.Errorf("voice: %v %+v", ok, msg)
	}
	msg, ok = Message(user(2, "> Are we still on for lunch?\nYes, see you at noon.", "op-2"))
	if !ok || !slices.Equal(msg.Pasted, []assistantwire.AssistantPastedKind{assistantwire.AssistantPastedQuote}) || msg.OwnText != "Yes, see you at noon." {
		t.Errorf("quote: %v %+v", ok, msg)
	}
	msg, ok = Message(user(3, "```\nmake test\n```", "op-3"))
	if !ok || !slices.Equal(msg.Pasted, []assistantwire.AssistantPastedKind{assistantwire.AssistantPastedCode}) || msg.OwnText != "" {
		t.Errorf("all code: %v %+v", ok, msg)
	}
	for _, it := range []proto.Item{user(4, "Book a table for two at seven.", "op-4"), {Seq: 5, TS: at, Role: "assistant", Kind: proto.KindText, Text: "> Done.\n```\nok\n```"}} {
		msg, ok = Message(it)
		if !ok || msg.Via != "" || msg.Pasted != nil || msg.OwnText != "" || msg.Spoken != nil {
			t.Errorf("unmarked %q: %v %+v", it.Text, ok, msg)
		}
	}
	if _, ok := Message(user(6, "/compact", "op-6")); ok {
		t.Error("a slash command was given")
	}
}
