package proto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Session.pending_switch (#5035) on the wire: the launcher and the time always, model and effort only when picked;
// nothing for a session with no switch waiting.
func TestPendingSwitchWire(t *testing.T) {
	at := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	b, err := json.Marshal(Session{SessionID: "s1",
		SessionPending: &SessionPending{PendingSwitch: &PendingSwitch{Launcher: "work", Model: "opus", At: at}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `"pending_switch":{"launcher":"work","model":"opus","at":"2026-11-12T10:00:00Z"}`; !strings.Contains(string(b), want) {
		t.Fatalf("%s lacks %s", b, want)
	}
	if b, _ = json.Marshal(Session{SessionID: "s1"}); strings.Contains(string(b), "pending_switch") {
		t.Fatalf("a session with no switch has one: %s", b)
	}
	var back Session
	if err := json.Unmarshal(b, &back); err != nil || back.PendingSwitchValue() != nil {
		t.Fatalf("decoded %+v %v", back.PendingSwitchValue(), err)
	}
}

func TestPendingModelWire(t *testing.T) {
	const want = `"pending_model":{"model":"opus","effort":"high","at":"2026-11-12T10:00:00Z","error":"model refused"}`
	var s Session
	s.SetPendingChanges(&PendingSwitch{Launcher: "work"}, &QueuedModel{
		Model: "opus", Effort: "high", At: time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC), Error: "model refused",
	})
	s.Capabilities = &SessionCapabilities{ModelQueue: true}
	b, err := json.Marshal(s)
	if err != nil || !strings.Contains(string(b), want) || !strings.Contains(string(b), `"pending_switch":`) ||
		!strings.Contains(string(b), `"model_queue":true`) {
		t.Fatalf("queued wire = %s, %v", b, err)
	}
	var back Session
	if err := json.Unmarshal(b, &back); err != nil || back.PendingModelValue() == nil || back.PendingSwitchValue() == nil ||
		*back.PendingModelValue() != *s.PendingModelValue() || back.Capabilities == nil || !back.Capabilities.ModelQueue {
		t.Fatalf("queued round trip = %+v, %v", back.SessionPending, err)
	}
	before := back
	if err := json.Unmarshal([]byte(`{"pending_model":{"model":"sonnet"},"pending_switch":null}`), &back); err != nil {
		t.Fatal(err)
	}
	if back.PendingSwitchValue() != nil || back.PendingModelValue().Model != "sonnet" ||
		before.PendingSwitchValue() == nil || before.PendingModelValue().Model != "opus" {
		t.Fatalf("merge affected a shared row: decoded=%+v previous=%+v", back.SessionPending, before.SessionPending)
	}
}
