package proto

import (
	"strings"
	"testing"
)

func TestSentAuthoredAndToneCardID(t *testing.T) {
	for _, a := range SentAuthoreds {
		if !a.Valid() || a.String() != string(a) {
			t.Errorf("SentAuthored(%q): Valid %v String %q", a, a.Valid(), a.String())
		}
	}
	for _, bad := range []SentAuthored{"", "Model", "assistant", "bot"} {
		if bad.Valid() {
			t.Errorf("SentAuthored(%q).Valid() = true, want false", bad)
		}
	}
	if !SentAuthoredModel.ByModel() || !SentAuthoredModelEdited.ByModel() || SentAuthoredOwner.ByModel() || SentAuthored("").ByModel() ||
		SentAuthored("someone_new").ByModel() {
		t.Error("ByModel: only model and model_edited are the model's")
	}
	long := strings.Repeat("x", ToneCardIDMost)
	for _, ok := range []ToneCardID{"warm-brief", "card:2026/1", "tc_0123456789abcdef", ToneCardID(long), ToneCardID(strings.Repeat("é", ToneCardIDMost))} {
		if !ok.Valid() || ok.String() != string(ok) {
			t.Errorf("ToneCardID(%q).Valid() = false, want true", ok)
		}
	}
	for _, bad := range []ToneCardID{"", " card", "card ", "a\nb", "a\x00b", ToneCardID(long + "x"), ToneCardID("\xff"),
		"warm\u202ebrief", "warm\u2066brief\u2069", "warm\u200bbrief", "warm\u2028brief", "warm\u0085brief"} { // bidi override and isolate, zero-width space, separators
		if bad.Valid() {
			t.Errorf("ToneCardID(%q).Valid() = true, want false", bad)
		}
	}
}

// A tone card's version is 1 to ToneCardVersionMost, kept only beside a card the ledger can keep (#28305).
func TestToneCardVersionAndRef(t *testing.T) {
	for v, ok := range map[ToneCardVersion]bool{0: false, -1: false, 1: true, ToneCardVersionMost: true, ToneCardVersionMost + 1: false} {
		if v.Valid() != ok {
			t.Errorf("ToneCardVersion(%d).Valid() = %v", v, !ok)
		}
	}
	for _, c := range []struct{ in, want ToneCardRef }{
		{ToneCardRef{ID: "warm-brief", Version: 3}, ToneCardRef{ID: "warm-brief", Version: 3}},
		{ToneCardRef{ID: "warm-brief", Version: -2}, ToneCardRef{ID: "warm-brief"}},
		{ToneCardRef{ID: " padded", Version: 3}, ToneCardRef{}},
		{ToneCardRef{Version: 3}, ToneCardRef{}},
	} {
		if got := c.in.Kept(); got != c.want {
			t.Errorf("%+v.Kept() = %+v, want %+v", c.in, got, c.want)
		}
	}
}
