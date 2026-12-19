package schedule

import (
	"fmt"
	"testing"
)

func TestRunHistoryManyEnabledRecurringTasksShareGlobalCapFairly(t *testing.T) {
	const taskCount = 25 // 25 * 10 = 250 > maxRuns (200)
	tasks := make([]Task, 0, taskCount+1)
	for i := range taskCount {
		tasks = append(tasks, Task{
			ID: fmt.Sprintf("rt-%02d", i), Title: fmt.Sprintf("Task %02d", i), Prompt: "check",
			Repeat: RepeatDaily, Time: "09:00", Enabled: true,
		})
	}
	tasks = append(tasks, Task{ID: "once-last", Title: "One-off", Prompt: "once", Repeat: RepeatOnce, Enabled: false})

	runs := make([]ScheduleRun, 0, taskCount*12+1)
	for round := 1; round <= 12; round++ {
		for i := range taskCount {
			runs = append(runs, ScheduleRun{
				ID: fmt.Sprintf("rt-%02d-%02d", i, round), Kind: "routine", RefID: fmt.Sprintf("rt-%02d", i), Status: RunOK,
			})
		}
	}
	lastRun := ScheduleRun{ID: "once-newest", Kind: "followup", RefID: "once-last", Status: RunOK}
	runs = append(runs, lastRun)

	trimmed := trimRuns(runs, tasks)
	if len(trimmed) != MaxRuns {
		t.Fatalf("trimmed len = %d, want global cap %d", len(trimmed), MaxRuns)
	}
	if trimmed[len(trimmed)-1].ID != lastRun.ID {
		t.Fatalf("newest appended run was not retained at end: got %q, want %q", trimmed[len(trimmed)-1].ID, lastRun.ID)
	}
	counts := map[string]int{}
	lastRound := map[string]int{}
	for _, r := range trimmed {
		if r.RefID == "once-last" {
			continue
		}
		counts[r.RefID]++
		var idx, round int
		if _, err := fmt.Sscanf(r.ID, "rt-%02d-%02d", &idx, &round); err != nil {
			t.Fatal(err)
		}
		if prev := lastRound[r.RefID]; prev != 0 && round != prev+1 {
			t.Fatalf("%s history has a gap: round %d after %d", r.RefID, round, prev)
		}
		lastRound[r.RefID] = round
	}
	for i := range taskCount {
		id := fmt.Sprintf("rt-%02d", i)
		if counts[id] < 7 || lastRound[id] != 12 {
			t.Fatalf("%s kept %d runs ending at round %d, want >=7 ending at 12", id, counts[id], lastRound[id])
		}
	}
}
