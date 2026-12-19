package tray

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAnalysisExpiresAtTheFirstSomedayDeadline(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	first := now.Add(time.Second)
	second := first.Add(time.Second)
	todos := []assistantwire.TrayTodo{
		{ID: "failed", Title: "Rebuild search index", StartError: "did not start"},
		{ID: "retry", Title: "Rebuild search index", SomedayUntil: first.Add(500 * time.Microsecond)},
		{ID: "later", Title: "Refresh search cache", SomedayUntil: second},
	}
	before := Analyze(todos, now)
	if before.superseded["failed"] || !before.ValidAt(first.Add(-time.Nanosecond)) || before.ValidAt(first) || before.ValidAt(now.Add(-time.Millisecond)) {
		t.Fatal("analysis should apply from its build time up to, but not including, the first deadline millisecond")
	}
	after := Analyze(todos, first)
	if !after.superseded["failed"] || !after.ValidAt(first) || after.ValidAt(second) {
		t.Fatal("the newly eligible replacement should cover the failed start until the next analysis deadline")
	}
	if a := Analyze(todos, second); !a.ValidAt(second.Add(time.Hour)) || a.ValidAt(first) || a.ValidAt(time.Time{}) {
		t.Fatal("an analysis with no pending deadlines may be reused only going forward")
	}
	if a := Analyze(todos, time.Time{}); !a.ValidAt(time.UnixMilli(0)) || a.ValidAt(first) {
		t.Fatal("the zero millisecond sentinel must not be reused at a real deadline")
	}
}
