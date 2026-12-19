package relaypriority

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// An A2A request to a T3 Code thread on Claude, as the node reads the thread's transcript: T3 Code wrote its note in
// front of Persona's text (the node sends with T3 Code's command line). The thread answered and its turn closed, so the
// task completes with the answer; before, the request was not found in the transcript and the task stayed "working".
func TestObserveTaskFindsTheRequestInAT3CodeTranscript(t *testing.T) {
	const relay = "persona-a2a-2913de195255789e2aad7706ea0dea28-1"
	request := prompts.RelayMessageText("Count the open items in roadmap.md.",
		&proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "b4d5b896-44d7-4984-926d-4b719c5050fd"}, relay)
	user, err := json.Marshal(map[string]any{"type": "user", "uuid": "u1", "entrypoint": "t3-code",
		"timestamp": "2026-12-13T05:48:28Z", "message": map[string]any{"role": "user",
			"content": "[T3 Code: this message came through T3 Code's tools, not from the user typing in this chat.]\n\n" + request}})
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{string(user),
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","entrypoint":"t3-code","timestamp":"2026-12-13T05:48:32Z","message":{"role":"assistant","content":[{"type":"text","text":"roadmap.md has 5 open items."}]}}`,
		`{"type":"system","subtype":"turn_duration","uuid":"d1","parentUuid":"a1","durationMs":4000,"timestamp":"2026-12-13T05:48:33Z"}`,
	}
	var meta transcript.Meta
	var items []proto.Item
	for i, line := range lines {
		items = append(items, transcript.ParseLine(i+1, []byte(line), &meta)...)
	}

	state, text, _, _, _ := ObserveTask("working", "2913de195255789e2aad7706ea0dea28", relay, items,
		proto.Session{Status: proto.StatusIdle}, time.Now().Add(-time.Minute), false, "", time.Time{}, false, nil, 10*time.Minute)
	if state != "completed" || !strings.Contains(text, "roadmap.md has 5 open items.") {
		t.Fatalf("state %q text %q, want completed with the thread's answer", state, text)
	}
}
