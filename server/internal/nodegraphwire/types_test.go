package nodegraphwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNodeIDRoundTrip(t *testing.T) {
	id := NewNodeID("task", "mgr-1", "t-42")
	raw := id.String()
	if raw != "task:mgr-1:t-42" {
		t.Fatalf("unexpected NodeID string: %q", raw)
	}
	got, err := ParseNodeID(raw)
	if err != nil {
		t.Fatalf("ParseNodeID(%q): %v", raw, err)
	}
	if got != id {
		t.Fatalf("round-trip mismatch: got %+v want %+v", got, id)
	}
}

func TestValidName(t *testing.T) {
	valid := []string{"a", "task", "ext.lark.thread", "schedule_wait-1", "a.b-c_0"}
	for _, s := range valid {
		if !ValidName(s) {
			t.Errorf("expected ValidName(%q) == true", s)
		}
	}
	invalid := []string{"", "Upper", "1start", ".dot", "has space", "bad/slash", "bad:colon"}
	for _, s := range invalid {
		if ValidName(s) {
			t.Errorf("expected ValidName(%q) == false", s)
		}
	}
}

func TestOpaqueJSONAndSignalRoundTrip(t *testing.T) {
	sig := Signal{
		ID:        "sig-1",
		Kind:      "schedule.delayed_wait",
		Dst:       NewNodeID("wait", "default", "w-1"),
		State:     SignalPending,
		Payload:   OpaqueJSON(`{"key":"val","n":3}`),
		LastError: SignalFailure{Code: SignalFailureRetry, Message: "transient"},
	}
	raw, err := json.Marshal(sig)
	if err != nil {
		t.Fatalf("json.Marshal(Signal): %v", err)
	}
	if !strings.Contains(string(raw), `"payload":{"key":"val","n":3}`) {
		t.Fatalf("OpaqueJSON did not marshal verbatim: %s", raw)
	}
	if strings.Contains(string(raw), `"lease_until"`) || strings.Contains(string(raw), `"delivered_at"`) {
		t.Fatalf("zero timestamps should be omitted: %s", raw)
	}
	var got Signal
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal(Signal): %v", err)
	}
	if string(got.Payload) != `{"key":"val","n":3}` {
		t.Fatalf("Payload round-trip = %q", got.Payload)
	}
	if got.LastError != sig.LastError {
		t.Fatalf("LastError round-trip = %+v want %+v", got.LastError, sig.LastError)
	}
}
