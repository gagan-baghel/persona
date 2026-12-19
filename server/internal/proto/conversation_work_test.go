package proto

import (
	"encoding/json"
	"testing"
)

func TestConversationWorkCountsWireRoundTrip(t *testing.T) {
	s := Session{SessionID: "conversation", Work: &ConversationWork{
		Running: 2, NeedsYou: 1, Failed: 3, DoneRecent: 4,
	}}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var fields struct {
		Work map[string]json.RawMessage `json:"work"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"running": "2", "needs_you": "1", "failed": "3", "done_recent": "4",
	} {
		if got := string(fields.Work[key]); got != want {
			t.Errorf("work.%s = %s, want %s (raw %s)", key, got, want, raw)
		}
	}
	var decoded Session
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Work == nil || decoded.Work.Running != 2 || decoded.Work.NeedsYou != 1 ||
		decoded.Work.Failed != 3 || decoded.Work.DoneRecent != 4 {
		t.Fatalf("decoded Work = %+v", decoded.Work)
	}
}

func TestConversationWorkZeroCountsAreOmitted(t *testing.T) {
	raw, err := json.Marshal(Session{SessionID: "conversation", Work: &WorkState{Phase: WorkWorking}})
	if err != nil {
		t.Fatal(err)
	}
	var fields struct {
		Work map[string]json.RawMessage `json:"work"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"running", "needs_you", "failed", "done_recent"} {
		if _, ok := fields.Work[key]; ok {
			t.Errorf("zero count %s was encoded: %s", key, raw)
		}
	}
}
