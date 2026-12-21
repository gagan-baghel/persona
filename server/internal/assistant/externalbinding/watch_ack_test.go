package externalbinding_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

func TestParseWatchAckText(t *testing.T) {
	for raw, want := range map[string]string{
		"":                           "",
		"   ":                        "",
		"  Got it, I will look.  ":   "Got it, I will look.",
		strings.Repeat("é", 200):     strings.Repeat("é", 200),
		"Thanks <b>team</b>":         "Thanks <b>team</b>",
		"Reply in a moment @someone": "Reply in a moment @someone",
	} {
		if domaintest.Ok(t, externalbinding.ParseWatchAckText(raw)) != domaintest.Ok(t, externalbinding.ParseWatchAckText(want)) {
			t.Errorf("ParseWatchAckText(%q) is not ParseWatchAckText(%q)", raw, want)
		}
	}
	if domaintest.Ok(t, externalbinding.ParseWatchAckText("")) == domaintest.Ok(t, externalbinding.ParseWatchAckText("On it.")) {
		t.Fatal("an empty ack text equals a set one")
	}
	for raw, want := range map[string]string{
		strings.Repeat("a", 201):           "invalid externalbinding.watch.ack_text.length ackText.length",
		strings.Repeat("é", 201):           "invalid externalbinding.watch.ack_text.length ackText.length",
		"first line\nsecond line":          "invalid externalbinding.watch.ack_text.control ackText.control",
		"tab\there":                        "invalid externalbinding.watch.ack_text.control ackText.control",
		"carriage\rreturn":                 "invalid externalbinding.watch.ack_text.control ackText.control",
		"bell\x07":                         "invalid externalbinding.watch.ack_text.control ackText.control",
		"line\u2028separator":              "invalid externalbinding.watch.ack_text.control ackText.control",
		"bad \xff byte":                    "invalid externalbinding.watch.ack_text.encoding ackText.encoding",
		`<at user_id="ou_1">Alice</at> hi`: "invalid externalbinding.watch.ack_text.mention ackText.mention",
		`hi <AT id="all"></AT>`:            "invalid externalbinding.watch.ack_text.mention ackText.mention",
		"ping <At>":                        "invalid externalbinding.watch.ack_text.mention ackText.mention",
	} {
		if got := domaintest.Fails(t, externalbinding.ParseWatchAckText(raw)); got != want {
			t.Errorf("ParseWatchAckText(%q) failed with %q, want %q", raw, got, want)
		}
	}
}
