package wire

import "testing"

func TestPayloadTypeValid(t *testing.T) {
	for _, tc := range []struct {
		value PayloadType
		valid bool
	}{
		{"", true}, // The SDK leaves the field empty in event and ping frames.
		{"json", true},
		{"JSON", false},
		{"future", false},
	} {
		if got := tc.value.Valid(); got != tc.valid {
			t.Errorf("payload type %q valid = %t, want %t", tc.value, got, tc.valid)
		}
	}
}
