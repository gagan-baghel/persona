package linkwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/linkwire"
)

func TestAttentionWireCompatibility(t *testing.T) {
	const item = `{"machine_id":"m","session_id":"s","title":"","place":"","kind":"","detail":"","muted":true,"notify":false,"route":"/s/m/s"}`
	for _, tc := range []struct{ name, input, output string }{
		{"count without details", `{"rev":"a","needs_you":3,"more":3,"items":null}`, `{"rev":"a","needs_you":3,"more":3,"items":null}`},
		{"empty snapshot", `{"rev":"b","needs_you":0,"more":0,"items":[]}`, `{"rev":"b","needs_you":0,"more":0,"items":[]}`},
		{"additive peer", `{"rev":"c","needs_you":2,"more":1,"future":true,"items":[` + item + `]}`, `{"rev":"c","needs_you":2,"more":1,"items":[` + item + `]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var a linkwire.Attention
			if err := json.Unmarshal([]byte(tc.input), &a); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(a)
			if err != nil || string(got) != tc.output {
				t.Fatalf("got %s, want %s (%v)", got, tc.output, err)
			}
		})
	}
}
