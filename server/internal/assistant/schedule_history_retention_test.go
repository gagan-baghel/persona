//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
)

func TestRunHistoryRetainsEnabledRecurringTaskFloorAndPreservesStreak(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	setTasks(h,
		schedule.Task{ID: "nightly", Title: "Nightly audit", Prompt: "audit", Repeat: schedule.RepeatDaily, Time: "02:00", Enabled: true},
		schedule.Task{ID: "patrol", Title: "Fast patrol", Prompt: "patrol", Repeat: schedule.RepeatInterval, EveryMinutes: 5, Enabled: true},
		schedule.Task{ID: "paused", Title: "Paused check", Prompt: "paused", Repeat: schedule.RepeatDaily, Time: "03:00", Enabled: false},
		schedule.Task{ID: "once", Title: "One-off", Prompt: "once", Repeat: schedule.RepeatOnce, Enabled: false},
	)

	// Night 1 and Night 2 fail; paused and one-off also have runs.
	outcome(h, "nightly", schedule.RunFailed, "night 1 failed")
	outcome(h, "paused", schedule.RunFailed, "paused failed")
	outcome(h, "once", schedule.RunOK, "")
	for range schedule.MaxRuns + 50 {
		outcome(h, "patrol", schedule.RunOK, "")
	}
	outcome(h, "nightly", schedule.RunFailed, "night 2 failed")
	for range schedule.MaxRuns + 50 {
		outcome(h, "patrol", schedule.RunOK, "")
	}

	sc := h.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	runs := slices.Clone(sc.Runs)
	sc.Mu.Unlock()
	if len(runs) != schedule.MaxRuns {
		t.Fatalf("kept %d runs, want global cap %d", len(runs), schedule.MaxRuns)
	}
	nightlyCount, pausedCount, onceCount := 0, 0, 0
	for _, r := range runs {
		switch r.RefID {
		case "nightly":
			nightlyCount++
		case "paused":
			pausedCount++
		case "once":
			onceCount++
		}
	}
	if nightlyCount != 2 {
		t.Fatalf("enabled recurring task kept %d runs after high-frequency patrol, want 2", nightlyCount)
	}
	if pausedCount != 0 || onceCount != 0 {
		t.Fatalf("disabled/one-off tasks should not take protected floor slots: paused=%d once=%d", pausedCount, onceCount)
	}

	// Night 3 fails: streak alert must fire even though 500 patrol runs happened in between.
	outcome(h, "nightly", schedule.RunFailed, "night 3 failed")
	pushes := n.pushed()
	if len(pushes) != 1 || !strings.Contains(pushes[0].Title, "Nightly audit") || !strings.Contains(pushes[0].Body, "night 3 failed") {
		t.Fatalf("streak alert did not fire after high-frequency patrol runs: %+v", pushes)
	}

	// A 4th failure after another wave of patrol runs must not re-alert the same streak.
	for range schedule.MaxRuns + 50 {
		outcome(h, "patrol", schedule.RunOK, "")
	}
	outcome(h, "nightly", schedule.RunFailed, "night 4 failed")
	if got := len(n.pushed()); got != 1 {
		t.Fatalf("same streak alerted %d times, want 1", got)
	}
}
