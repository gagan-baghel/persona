package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestReadonlyStopDetailsClosedEnums(t *testing.T) {
	got := NewReadonlyStopDetails("PowerShell", "write_denied")
	if got.Tool != ReadonlyStopToolPowerShell || got.Reason != ReadonlyStopReasonWriteDenied {
		t.Fatalf("unexpected details: %+v", got)
	}
	unknown := NewReadonlyStopDetails("rm -rf /", "secret_reason")
	if unknown.Tool != ReadonlyStopToolUnknown || unknown.Reason != ReadonlyStopReasonUnknown {
		t.Fatalf("expected unknown fallbacks, got %+v", unknown)
	}
	var decoded ReadonlyStopDetails
	if err := json.Unmarshal([]byte(`{"readonly_tool":"Bash","readonly_reason":"deny_command_unproven"}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Tool != ReadonlyStopToolBash || decoded.Reason != ReadonlyStopReasonUnprovenCommand {
		t.Fatalf("unexpected decoded details: %+v", decoded)
	}
	if err := json.Unmarshal([]byte(`{"readonly_tool":"custom","readonly_reason":"other"}`), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Tool != ReadonlyStopToolUnknown || decoded.Reason != ReadonlyStopReasonUnknown {
		t.Fatalf("expected unknown on unmarshal, got %+v", decoded)
	}
}
