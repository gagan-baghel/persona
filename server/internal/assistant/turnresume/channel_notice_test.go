package turnresume

import (
	"testing"

	"github.com/nwverse/persona/server/internal/transcript"
)

func TestAnchorKey(t *testing.T) {
	if got := anchorKey("m1", "s1"); got != "m1/s1" {
		t.Fatalf("anchor key = %q", got)
	}
}

// The continuation id prefix is shared with the channel read layer so an
// ordinary tooled resume is treated as the same channel turn.
func TestContinuationPrefixMatchesChannelContract(t *testing.T) {
	if !transcript.IsAutoResumeContinuationID(transcript.AutoResumeClientIDPrefix + "tok") {
		t.Fatal("turn-resume id must be recognized")
	}
	if transcript.IsAutoResumeContinuationID("larkx-123") {
		t.Fatal("channel id must not be treated as a resume continuation")
	}
}
