package writers

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestRecapTodoTimeWindow(t *testing.T) {
	// Said again much later: another task.
	todos := []RecapTodo{{Task: recapTaskKey(" bo ", "BO 负责发布"), At: 0, Todo: "todo_1"}}
	later := &DayRecap{Actions: []MinutesAction{{Who: "Bo", What: "Bo 负责发布", At: 3600}, {Who: "Bo", What: "Bo 负责发布", At: 300}}}
	keepRecapTodos(later, todos)
	if later.Actions[0].TodoID != "" || later.Actions[1].TodoID != "todo_1" {
		t.Errorf("near %+v", later.Actions)
	}
}

func TestDayRecapPendingAfterCutoff(t *testing.T) {
	e := ruleEngine()
	pending := &recordingwire.RecordingCoverage{To: 7 * 3600, Gaps: []CoverageGap{{From: 3600, To: 3 * 3600, Reason: GapPending}}}
	// Past its cutoff a gap still pending holds nothing back.
	if held := e.heldGaps(&Recording{Day: "2026-11-11", Coverage: pending}, time.Date(2026, 11, 12, 6, 0, 0, 0, goldenZone)); held != nil {
		t.Errorf("held past the cutoff: %+v", held)
	}
}

func TestDayRecapJobBudget(t *testing.T) {
	e := ruleEngine()
	budget := 2*minutesCallTimeout - time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), minutesJobTimeout)
	defer cancel()
	e.jobLeft = func(context.Context) time.Duration { return budget }
	if left := e.timeLeft(ctx); left != budget {
		t.Fatalf("remaining budget %v, want %v", left, budget)
	}
}
