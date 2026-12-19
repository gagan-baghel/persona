package db

import (
	"encoding/json"
	"testing"
)

func TestNodePreparedSegmentReceiptSurvivesReload(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	var prepared NodeSession
	if err := json.Unmarshal([]byte(`{"launcher":"claude","cwd":"/example/workspace","segment_operation":"clear-operation","awaiting_first_message":true}`), &prepared); err != nil {
		t.Fatal(err)
	}
	if err := d.PutNodeSession(ctx, "machine", "segment", prepared); err != nil {
		t.Fatal(err)
	}
	// A node that did not load the receipt can still report the session.
	if err := d.PutNodeSession(ctx, "machine", "segment", NodeSession{Launcher: "claude", AwaitingFirstMessage: true}); err != nil {
		t.Fatal(err)
	}
	sessions, err := d.NodeSessions(ctx, "machine")
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(sessions["segment"])
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Operation string `json:"segment_operation"`
		Awaiting  bool   `json:"awaiting_first_message"`
	}
	if err := json.Unmarshal(out, &saved); err != nil || saved.Operation != "clear-operation" || !saved.Awaiting {
		t.Fatalf("reloaded receipt = %+v, %v", saved, err)
	}
}
