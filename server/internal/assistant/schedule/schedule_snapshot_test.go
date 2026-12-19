package schedule

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestSnapshotScheduleSpaceScope(t *testing.T) {
	c := newStorelessL4(t, newFakeHubL4())
	now := time.Date(2026, 1, 9, 9, 0, 0, 0, time.FixedZone("fixture", 8*60*60))
	failedAt := now.Add(-time.Hour)
	mainTask := Task{ID: "daily", Title: "Morning check", Repeat: RepeatDaily, Time: "09:00", Enabled: true,
		LastRun: now, StatusRun: failedAt, LastStatus: RunFailed, LastError: "task summary is not run evidence"}
	followup := Task{ID: "reminder", Title: "Read the notes", Repeat: RepeatInterval, EveryMinutes: 45, Enabled: true, At: now.Add(time.Hour)}
	other := Task{ID: "review", Title: "Team check", Space: "work", Repeat: RepeatDaily, Enabled: true, LastRun: failedAt, LastStatus: RunSkipped}
	var tasks []Task
	var runs []ScheduleRun
	for i := range 12 {
		id := fmt.Sprintf("fixture-%d", i)
		tasks = append(tasks, Task{ID: id, Space: "health", Title: "Other routine", Repeat: RepeatDaily, Enabled: true},
			Task{ID: id + "-once", Space: "health", Title: "Other reminder", Repeat: RepeatOnce, Enabled: true, At: now})
		runs = append(runs, ScheduleRun{RefID: id, SpaceAtRun: new("health"), At: now, Status: RunFailed, Title: "Other miss"})
	}
	tasks = append(tasks, mainTask, followup, other)
	sc := setTasks(c, tasks...)
	sc.Runs = append(runs,
		ScheduleRun{RefID: mainTask.ID, SpaceAtRun: new(""), At: failedAt.Add(time.Minute), Of: failedAt, Status: RunFailed, Title: "Morning run", Error: "first line\nsecond line"},
		ScheduleRun{RefID: mainTask.ID, SpaceAtRun: new("health"), At: now, Status: RunOK}, // cannot clear main's failure
		ScheduleRun{RefID: mainTask.ID, SpaceAtRun: new("health"), At: failedAt, Status: RunFailed, Title: "Before move", Error: "different space"},
		ScheduleRun{RefID: mainTask.ID, At: now, Status: RunFailed, Title: "Legacy unattributed"},
		ScheduleRun{RefID: "deleted", SpaceAtRun: new(""), At: now, Status: RunFailed, Title: "No current task"},
		ScheduleRun{RefID: other.ID, SpaceAtRun: new("work"), At: failedAt, Status: RunSkipped, Title: "Work run", Error: "did not start"},
	)

	got := prompts.Snapshot{Now: now}
	c.FillSnapshot(t.Context(), "", &got)
	if got.RoutinesTotal != 1 || len(got.Routines) != 1 || got.FollowupsTotal != 1 || len(got.Followups) != 1 || got.MissedTotal != 1 || len(got.Missed) != 1 {
		t.Fatalf("main scope: routines=%v/%d follow-ups=%v/%d misses=%v/%d", got.Routines, got.RoutinesTotal, got.Followups, got.FollowupsTotal, got.Missed, got.MissedTotal)
	}
	if r := got.Routines[0]; r.Label != "Morning check" || !r.LastAt.Equal(failedAt) || r.LastStatus != RunFailed || r.LastWhy != "first line second line" {
		t.Fatalf("in-scope routine outcome: %+v", r)
	}
	if f := got.Followups[0]; f.Label != "Read the notes" || f.At != followup.At || f.Every != EveryText(45) {
		t.Fatalf("in-scope follow-up: %+v", f)
	}
	if m := got.Missed[0]; m.Label != "Morning run" || m.Why != "first line second line" || m.Skipped {
		t.Fatalf("in-scope missed run: %+v", m)
	}
	work := prompts.Snapshot{Now: now}
	c.FillSnapshot(t.Context(), "work", &work)
	if work.RoutinesTotal != 1 || len(work.Routines) != 1 || work.Routines[0].Label != "Team check" || work.FollowupsTotal != 0 ||
		work.MissedTotal != 1 || len(work.Missed) != 1 || work.Missed[0].Label != "Work run" || !work.Missed[0].Skipped {
		t.Fatalf("work scope: routines=%v follow-ups=%v misses=%v", work.Routines, work.Followups, work.Missed)
	}
	move := func(id, space string) {
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		sc.Tasks[sc.IndexLocked(id)].Space = space
	}
	move(mainTask.ID, "health")
	moved := prompts.Snapshot{Now: now}
	c.FillSnapshot(t.Context(), "", &moved)
	if moved.RoutinesTotal != 0 || moved.MissedTotal != 0 || moved.FollowupsTotal != 1 {
		t.Fatalf("previously visible task still shown after move: routines=%v misses=%v", moved.Routines, moved.Missed)
	}
	move(other.ID, "")
	movedIn := prompts.Snapshot{Now: now}
	c.FillSnapshot(t.Context(), "", &movedIn)
	if len(movedIn.Routines) != 1 || movedIn.Routines[0].Label != "Team check" || !movedIn.Routines[0].LastAt.IsZero() ||
		movedIn.Routines[0].LastStatus != "" || movedIn.Routines[0].LastWhy != "" || movedIn.MissedTotal != 0 {
		t.Fatalf("task brought its old space's outcome: routines=%v misses=%v", movedIn.Routines, movedIn.Missed)
	}
	t.Run("while a write holds the schedule lock", func(t *testing.T) {
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		got := prompts.Snapshot{Now: now}
		c.FillSnapshot(t.Context(), "", &got)
		if got.RoutinesTotal != 0 || len(got.Routines) != 0 {
			t.Fatalf("busy schedule should be omitted, got %v", got.Routines)
		}
	})
}

// The settings store must keep a known main space distinct from a missing value.
func TestRunHistoryKeepsTheRecordedSpace(t *testing.T) {
	for _, tc := range []struct {
		name string
		want *string
	}{
		{"legacy", nil}, {"main", new("")}, {"other", new("work")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(ScheduleRun{SpaceAtRun: tc.want})
			if err != nil {
				t.Fatal(err)
			}
			var got ScheduleRun
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if got.SpaceAtRun != nil || strings.Contains(string(data), "space_at_run") {
					t.Fatalf("unattributed legacy run changed: %s", data)
				}
			} else if got.SpaceAtRun == nil || *got.SpaceAtRun != *tc.want {
				t.Fatalf("known run space not retained: %s", data)
			}
		})
	}
}
