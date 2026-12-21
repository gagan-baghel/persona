package sessionlist

import (
	"encoding/json"
	"testing"
)

func TestRowMachineID(t *testing.T) {
	if got, ok := RowMachineID(json.RawMessage(`{"machine_id":"m1","session_id":"s1"}`)); !ok || got != "m1" {
		t.Fatalf("RawMessage = (%q, %v), want (m1, true)", got, ok)
	}
	if got, ok := RowMachineID(map[string]any{"machine_id": "m2"}); !ok || got != "m2" {
		t.Fatalf("map = (%q, %v), want (m2, true)", got, ok)
	}
	if got, ok := RowMachineID(struct {
		MachineID string `json:"machine_id"`
	}{MachineID: "m3"}); !ok || got != "m3" {
		t.Fatalf("struct = (%q, %v), want (m3, true)", got, ok)
	}
	if _, ok := RowMachineID(json.RawMessage(`not json`)); ok {
		t.Fatal("invalid json unexpectedly succeeded")
	}
}

func TestDeltaMessage(t *testing.T) {
	got := string(DeltaMessage("m1", []json.RawMessage{json.RawMessage(`{"session_id":"s1"}`)}, []string{"s0"}))
	want := `{"machine_id":"m1","remove":["s0"],"type":"sessions_delta","upsert":[{"session_id":"s1"}]}`
	if got != want {
		t.Fatalf("DeltaMessage = %s, want %s", got, want)
	}
}

func TestSessionsMessage(t *testing.T) {
	rows := [][]byte{[]byte(`{"session_id":"s1"}`), []byte(`{"session_id":"s2"}`)}
	got := string(SessionsMessage("m1", len(rows), func(i int) []byte { return rows[i] }))
	want := `{"machine_id":"m1","sessions":[{"session_id":"s1"},{"session_id":"s2"}],"type":"sessions"}`
	if got != want {
		t.Fatalf("SessionsMessage = %s, want %s", got, want)
	}
}
