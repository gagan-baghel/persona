package parkwatch

import (
	"slices"
	"strings"
	"testing"
)

func TestProgressKeepsStableProducts(t *testing.T) {
	blocker, got := ReadProgress("Missing: approval\nWaiting: Build pending!\nArtifact: commit abc1234\nArtifact: checking again", []string{"poll at 10", "branch ready"}, []string{"previous"})
	if blocker != "build pending" || !slices.Equal(got, []string{"previous", "branch ready", "commit abc1234"}) {
		t.Fatalf("blocker=%q products=%q", blocker, got)
	}
	if !strings.Contains(ProgressWarning(2, true), "reminder only") || !strings.Contains(ProgressWarning(2, false), "reason must differ") {
		t.Fatal("event reminders and repeated parks must have distinct recovery instructions")
	}
}
