package askroundwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/askround/askroundwire"
)

func TestReversibleStateJSON(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  askroundwire.ReversibleState
		known bool
		value bool
	}{
		{"true", askroundwire.ReversibleYes, true, true},
		{"false", askroundwire.ReversibleNo, true, false},
		{"null", askroundwire.ReversibleUnset, false, false},
	} {
		var got askroundwire.ReversibleState
		if err := json.Unmarshal([]byte(tc.raw), &got); err != nil || got != tc.want || got.Known() != tc.known || got.Bool() != tc.value {
			t.Errorf("%s = %q, %v; known=%v value=%v", tc.raw, got, err, got.Known(), got.Bool())
		}
	}
	var invalid askroundwire.ReversibleState
	if err := json.Unmarshal([]byte("1"), &invalid); err == nil {
		t.Fatal("numeric reversibility was accepted")
	}
}
