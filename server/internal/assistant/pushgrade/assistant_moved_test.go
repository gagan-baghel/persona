package pushgrade_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/pushgrade"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

// A skipped copy is not told in notify_user's answer: a hub without Feishu answers as with no copy at all.
func TestNotifyAnswerLeavesOutSkippedCopies(t *testing.T) {
	devices := 1
	res := assistantwire.NotifyResult{OK: true, Devices: &devices}
	skipped := []pushgrade.Copy{{Channel: channel.Feishu, State: pushgrade.CopySkipped}}
	if got, want := pushgrade.AnswerText("en", res, skipped), pushgrade.AnswerText("en", res, nil); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
	zero := 0
	res = assistantwire.NotifyResult{OK: true, Devices: &zero, Reason: "no_device"}
	if got, want := pushgrade.AnswerText("en", res, skipped), pushgrade.AnswerText("en", res, nil); got != want {
		t.Fatalf("%q, want %q", got, want)
	}
}
