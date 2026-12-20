package livesnapshot

import (
	"os"
	"strings"
	"testing"
)

// The context adapter lives in the ratcheted assistant root, so this wiring
// guard stays with the radar package. A to-do's general UpdatedAt is not
// evidence that supervision resumed; only the ledger's real progress and
// follow-up timestamps may clear an unresolved schedule failure.
func TestScheduleContextWiringKeepsRealSupervisionFacts(t *testing.T) {
	src, err := os.ReadFile("../context.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if strings.Contains(text, "ProgressAt: &t.UpdatedAt") {
		t.Fatal("general to-do updates must not clear scheduled 502 failures")
	}
	for _, want := range []string{
		"Supervisor: supervisorOf(t)",
		"facts.FollowedUpAt, facts.ResumedAt = v.FollowedUpAt, v.ResumedAt",
		"facts.ProgressAt = &v.Progress.At",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("context wiring missing %q", want)
		}
	}
}
