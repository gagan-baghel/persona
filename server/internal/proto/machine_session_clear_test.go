package proto

import (
	"encoding/json"
	"testing"
)

func TestMachineSessionClearWireStates(t *testing.T) {
	for _, tc := range []struct {
		support SessionClearSupport
		wire    string
	}{
		{SessionClearUnreported, ""},
		{SessionClearSupportSupported, `"supported"`},
		{SessionClearSupportUnsupported, `"unsupported"`},
	} {
		body, err := json.Marshal(Machine{SessionClear: tc.support})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(body, &fields); err != nil {
			t.Fatal(err)
		}
		if got := string(fields["session_clear"]); got != tc.wire {
			t.Errorf("session_clear = %q, want %q", got, tc.wire)
		}
		var roundTrip Machine
		if err := json.Unmarshal(body, &roundTrip); err != nil || roundTrip.SessionClear != tc.support {
			t.Errorf("decode session_clear = %q, err = %v, want %q", roundTrip.SessionClear, err, tc.support)
		}
	}
}
