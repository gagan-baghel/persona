package voice

import (
	"slices"
	"strings"
	"testing"
)

// A call from the new-conversation page (docs/assistant/voice.md "6.14 Calling from a new conversation") is bound to
// a Persona conversation the app has just opened with an empty prompt: listed and idle, with no line yet. The call
// binds to it with nothing to tell of its past, and the first instruction goes in as that conversation's first message,
// is worked on there and answered on the call.
func TestBoundToAConversationStartedEmpty(t *testing.T) {
	hub := newFakeHub(t)
	hub.sessions["c1"] = &fakeSession{id: "c1", assistant: true, status: "idle"}
	hub.reply = func(string) string { return "明天下午三点有个评审会。" }
	up := boundUpstream(t, false)
	pl := testPlugin(t, liveProvider(up), hub.server(t))
	a := dialApp(t, pl, boundStart("c1", nil))
	ready := a.until(ofType("ready"))
	if target, _ := ready["target"].(map[string]any); target["kind"] != "assistant" || target["session_id"] != "c1" {
		t.Fatalf("ready: %v", ready)
	}
	if instructions := up.next("session.start")["session"].(map[string]any)["instructions"].(string); strings.Contains(instructions, "最近几轮") {
		t.Fatalf("an empty conversation has no turns to tell: %s", instructions)
	}
	a.send(map[string]any{"type": "text", "text": "明天有什么会"})
	m := hub.waitSent(1)
	if m.Session != "c1" || !strings.HasPrefix(m.Text, "明天有什么会") || !isVoiceID(m.ID) {
		t.Fatalf("sent %+v", m)
	}
	if states := a.runStates(m.ID, runDone); !slices.Equal(states, []string{runSending, runSent, runWorking, runDone}) {
		t.Fatalf("run states %v", states)
	}
	if got := content(up.nextMatch(on("dlg1"))); !strings.Contains(got, "评审会") {
		t.Fatalf("result: %s", got)
	}
	hub.mu.Lock()
	items := hub.sessions["c1"].items
	hub.mu.Unlock()
	if len(items) == 0 || items[0].Role != "user" || items[0].ClientMsgID != m.ID {
		t.Fatalf("the call's instruction is not the conversation's first line: %+v", items)
	}
}
