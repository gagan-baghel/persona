package taskworkspace

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// An operation_unknown Problem must carry the underlying cause in its error and JSON reason (#21297).
func TestFailureReasonCarriesCause(t *testing.T) {
	cause := errors.New("rpc call session.start: context deadline exceeded")
	p := FailureReason("operation_unknown", "start", "op_1", "", "/ws", cause)
	if p.Reason != cause.Error() {
		t.Fatalf("reason = %q", p.Reason)
	}
	if !strings.Contains(p.Error(), "task_workspace_operation_unknown") || !strings.Contains(p.Error(), "deadline exceeded") {
		t.Fatalf("Error() should name code and cause, got %q", p.Error())
	}

	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["reason"] != cause.Error() {
		t.Fatalf("JSON reason = %v in %s", m["reason"], b)
	}
}

// Without a reason the wire record stays byte-compatible: no reason key and the historical bare Error().
func TestFailureWithoutReasonStaysLegacy(t *testing.T) {
	p := Failure("operation_unknown", "start", "op_2", "", "/ws")
	if p.Error() != "task_workspace_operation_unknown" {
		t.Fatalf("bare error changed: %q", p.Error())
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "reason") {
		t.Fatalf("empty reason must be omitted: %s", b)
	}

	// A nil cause is a no-op rather than recording "<nil>".
	p.WithReason(nil)
	if p.Reason != "" {
		t.Fatalf("nil cause set reason %q", p.Reason)
	}
}
