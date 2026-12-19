package schedule

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// saveTasksForDispatchTest is the root's (schedule_dispatch_recovery_test.go), whose dispatch tests keep it there.
func saveTasksForDispatchTest(t *testing.T, s *Component, tasks ...Task) {
	t.Helper()
	sc := setTasks(s, tasks...)
	sc.Mu.Lock()
	err := s.SaveLocked(sc, sc.Tasks)
	sc.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
}

func TestRunHistoryKeepsPerTaskFloorAndGlobalCap(t *testing.T) {
	n := newFakeHubST().withMachine()
	h := newStorelessST(t, n)
	setTasks(h,
		Task{ID: "nightly", Title: "Nightly audit", Prompt: "audit", Repeat: RepeatDaily, Time: "02:00", Enabled: true},
		Task{ID: "patrol", Title: "Fast patrol", Prompt: "patrol", Repeat: RepeatInterval, EveryMinutes: 5, Enabled: true},
	)

	const nightlyTotal = MinEnabledRecurringRuns + 5
	for i := 1; i <= nightlyTotal; i++ {
		h.RecordRun(ScheduleRun{ID: fmt.Sprintf("nightly-%d", i), Kind: "routine", RefID: "nightly", Status: RunOK})
	}
	const patrolTotal = MaxRuns + 100
	for i := 1; i <= patrolTotal; i++ {
		h.RecordRun(ScheduleRun{ID: fmt.Sprintf("patrol-%d", i), Kind: "routine", RefID: "patrol", Status: RunOK})
	}

	_, runs := scheduleState(h)
	if len(runs) != MaxRuns {
		t.Fatalf("total runs = %d, want global cap %d", len(runs), MaxRuns)
	}
	var nightlyIDs, patrolIDs []string
	for _, r := range runs {
		switch r.RefID {
		case "nightly":
			nightlyIDs = append(nightlyIDs, r.ID)
		case "patrol":
			patrolIDs = append(patrolIDs, r.ID)
		}
	}
	if len(nightlyIDs) != MinEnabledRecurringRuns {
		t.Fatalf("nightly kept %d runs, want floor %d: %v", len(nightlyIDs), MinEnabledRecurringRuns, nightlyIDs)
	}
	// Must keep the exact newest contiguous suffix in chronological order.
	for i, id := range nightlyIDs {
		want := fmt.Sprintf("nightly-%d", nightlyTotal-MinEnabledRecurringRuns+1+i)
		if id != want {
			t.Fatalf("nightly[%d] = %q, want %q (all: %v)", i, id, want, nightlyIDs)
		}
	}
	wantPatrol := MaxRuns - MinEnabledRecurringRuns
	if len(patrolIDs) != wantPatrol {
		t.Fatalf("patrol kept %d runs, want %d", len(patrolIDs), wantPatrol)
	}
	for i, id := range patrolIDs {
		want := fmt.Sprintf("patrol-%d", patrolTotal-wantPatrol+1+i)
		if id != want {
			t.Fatalf("patrol[%d] = %q, want %q", i, id, want)
		}
	}
}

func TestRunHistoryFloorSurvivesOwnerSkipSaveAndUpdateMissing(t *testing.T) {
	st := &platformtest.MemStore{}
	n := readyHubST()
	h := newServiceOnST(t, n, st)
	now := time.Now().UTC()
	tasks := []Task{
		{ID: "nightly", Title: "Nightly", Prompt: "audit", Repeat: RepeatDaily, Time: "02:00", Enabled: true},
		{ID: "patrol", Title: "Patrol", Prompt: "patrol", Repeat: RepeatInterval, EveryMinutes: 5, At: now.Add(time.Hour), Enabled: true},
	}
	saveTasksForDispatchTest(t, h, tasks...)

	h.RecordRun(ScheduleRun{ID: "nightly-keep", Kind: "routine", RefID: "nightly", Status: RunFailed, Error: "err"})
	for range MaxRuns {
		h.RecordRun(ScheduleRun{Kind: "routine", RefID: "patrol", Status: RunOK})
	}
	// saveScheduleLocked with ownerSkips must also preserve nightly's floor.
	sc := h.LoadSchedule(context.Background())
	sc.Mu.Lock()
	err := h.SaveScheduleLocked(sc, sc.Tasks, []ScheduleRun{{ID: "owner-skip", Kind: "routine", RefID: "patrol", Status: RunSkipped, OwnerSkipped: true}})
	sc.Mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	// updateRunResultMissing appending an unknown run must also preserve nightly's floor.
	if _, err := h.UpdateRunResultMissing(ScheduleRun{ID: "unknown-missing", Kind: "routine", RefID: "patrol", DeliveryUnknown: true}, RunFailed, "unknown", true); err != nil {
		t.Fatal(err)
	}
	_, runs := scheduleState(h)
	if len(runs) != MaxRuns {
		t.Fatalf("len(runs) = %d, want %d", len(runs), MaxRuns)
	}
	if !slices.ContainsFunc(runs, func(r ScheduleRun) bool { return r.ID == "nightly-keep" }) {
		t.Fatal("nightly floor run was evicted by owner skip or missing-run update")
	}
}
