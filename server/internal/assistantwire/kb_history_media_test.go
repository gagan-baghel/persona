package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
)

// kb.history.sources.<source>.media is a closed set in memory: "on", "off" or unset. In manager.json it stays the
// boolean #30028 shipped, so a build that only knows the boolean still reads what a newer manager writes. "on" / "off"
// read too; only "off" stops history attachment fetches, and a value outside the set is refused, as the boolean was.
func TestKBHistoryMediaReadsBothSpellingsAndWritesTheBoolean(t *testing.T) {
	for _, tc := range []struct {
		name, in, out string
		want          KBHistoryMedia
		allows        bool
	}{
		{"boolean true", `{"media":true}`, `{"media":true}`, KBHistoryMediaOn, true},
		{"boolean false", `{"media":false}`, `{"media":false}`, KBHistoryMediaOff, false},
		{"string on", `{"media":"on"}`, `{"media":true}`, KBHistoryMediaOn, true},
		{"string off", `{"media":"off"}`, `{"media":false}`, KBHistoryMediaOff, false},
		{"left out", `{}`, `{}`, KBHistoryMediaUnset, true},
		{"null", `{"media":null}`, `{}`, KBHistoryMediaUnset, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s KBHistorySource
			if err := json.Unmarshal([]byte(tc.in), &s); err != nil || s.Media != tc.want || s.Media.Allows() != tc.allows {
				t.Fatalf("read %s = %q, %v; want %q allowing %v", tc.in, s.Media, err, tc.want, tc.allows)
			}
			b, err := json.Marshal(s)
			if err != nil || string(b) != tc.out {
				t.Fatalf("write %s = %s, %v; want %s", tc.in, b, err, tc.out)
			}
			// What is written is what the boolean field of #30028 reads.
			var old struct {
				Media *bool `json:"media,omitempty"`
			}
			if err := json.Unmarshal(b, &old); err != nil || (old.Media == nil) != (tc.want == KBHistoryMediaUnset) ||
				old.Media != nil && *old.Media != tc.allows {
				t.Fatalf("an older build reads %s as %v, %v; want media %q", b, old.Media, err, tc.want)
			}
			var back KBHistorySource
			if err := json.Unmarshal(b, &back); err != nil || back.Media != tc.want {
				t.Fatalf("read back %s = %q, %v; want %q", b, back.Media, err, tc.want)
			}
		})
	}
	for _, in := range []string{`{"media":"maybe"}`, `{"media":1}`, `{"media":"true"}`} {
		var s KBHistorySource
		if err := json.Unmarshal([]byte(in), &s); err == nil || !strings.Contains(err.Error(), "media") {
			t.Errorf("read %s = %q, %v; want it refused", in, s.Media, err)
		}
	}
}

// The same through manager.json's kb.history, which reads sources in order with its own decoder and writes them back.
func TestKBHistoryWritesMediaAsTheBoolean(t *testing.T) {
	in := `{"enabled":true,"sources":{"a":{"media":false},"b":{"media":"on"},"c":{"profile":"careful"}}}`
	var h KBHistory
	if err := json.Unmarshal([]byte(in), &h); err != nil {
		t.Fatal(err)
	}
	a, _ := h.Source("a")
	b, _ := h.Source("b")
	c, _ := h.Source("c")
	if a.Media != KBHistoryMediaOff || b.Media != KBHistoryMediaOn || c.Media != KBHistoryMediaUnset {
		t.Fatalf("media read as a=%q b=%q c=%q", a.Media, b.Media, c.Media)
	}
	out, err := json.Marshal(h)
	want := `{"enabled":true,"sources":{"a":{"media":false},"b":{"media":true},"c":{"profile":"careful"}}}`
	if err != nil || string(out) != want {
		t.Fatalf("written as %s, %v; want %s", out, err, want)
	}
	if err := json.Unmarshal([]byte(`{"sources":{"a":{"media":"maybe"}}}`), &h); err == nil ||
		!strings.Contains(err.Error(), "kb.history.sources.a") {
		t.Fatalf("an unknown media value = %v; want it refused naming the source", err)
	}
}
