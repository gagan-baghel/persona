//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Both ways of ending a direction hand open tasks back to Main (#11394, #13346).

func TestEndDirectionHandsOpenTasksToMain(t *testing.T) {
	e := newUnpinEnv(t)
	e.conversations(proto.StatusIdle) // main and lead1 can take messages: nothing waits for a turn
	if w := serve(e.s, "POST", "/api/v1/assistant/directions/lead1/end", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"ended":true`) {
		t.Fatalf("end direction: %d %s", w.Code, w.Body)
	}
	if e.s.isLeader(t.Context(), "lead1") {
		t.Fatal("lead1 is still a lead")
	}
	e.handedBack(e.s)
	e.delivered()
	e.restartAndRepin()
}

func TestApprovedLeadersChangeHandsTheRemovedDirectionsOpenTasksToMain(t *testing.T) {
	e := newUnpinEnv(t)
	e.conversations(proto.StatusIdle)
	ctx := t.Context()
	raw, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.leaders", "value": []string{"lead2"}})
	out := make(chan string, 1)
	go func() {
		r := e.s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: raw, MachineID: "server", SessionID: "conv1"})
		out <- r.Content[0].Text
	}()
	q, ok := awaitCard(e.s)
	if !ok {
		t.Fatal("no approval card")
	}
	allow := true
	answer, _ := json.Marshal(proto.Resolution{Allow: &allow})
	if _, err := e.s.Action(ctx, Action{Op: "answer", InteractionID: q.ID, Answer: answer}); err != nil {
		t.Fatal(err)
	}
	got := <-out
	if e.s.isLeader(ctx, "lead1") || !e.s.isLeader(ctx, "lead2") {
		t.Fatalf("leaders: %v (%s)", e.s.settings(ctx).Leaders, got)
	}
	e.handedBack(e.s)
	e.delivered()
	// Making the chat a direction again leaves the transferred tasks with Main.
	if !strings.HasPrefix(got, "assistant.leaders is") || !strings.Contains(got, "The 3 open tasks of the leads taken out") ||
		!strings.Contains(got, "does not take them back") {
		t.Errorf("approved: %s", got)
	}
	e.restartAndRepin()
}
