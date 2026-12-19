package schedule

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func catchUpPlannerChecks(busy bool) dueChecks {
	return dueChecks{
		lang:      func() i18n.Lang { return i18n.En },
		blocked:   func(Task) bool { return false },
		backoff:   func(Task) (bool, bool) { return false, false },
		busy:      func(*Task, map[string]time.Time) bool { return busy },
		ownerHold: func(Task, time.Time) time.Duration { return 0 },
		retire:    func(Task) bool { return false },
	}
}

func planCatchUpTask(t *testing.T, task Task, now time.Time, busy bool) dueBatch {
	t.Helper()
	sc := &Schedule{Tasks: []Task{task}}
	return sc.planDue(now, time.UTC, catchUpPlannerChecks(busy))
}

func dailyCatchUpTask(window int) Task {
	return Task{
		ID: "daily-brief", Title: "Morning brief", Prompt: "Summarize", Repeat: RepeatDaily, Time: "09:00",
		Enabled: true, LastRun: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC), CatchUpMinutes: window,
	}
}

func TestDailyCatchUpWindow(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	due := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		window     int
		wantDue    bool
		wantSkip   bool
		wantLateAt time.Time
	}{
		{name: "default keeps thirty minute cutoff", window: 0, wantSkip: true},
		{name: "inside twelve hour window", window: 720, wantDue: true, wantLateAt: due},
		{name: "outside six hour window", window: 360, wantSkip: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			batch := planCatchUpTask(t, dailyCatchUpTask(tc.window), now, false)
			if tc.wantDue {
				if len(batch.due) != 1 || len(batch.skipped) != 0 {
					t.Fatalf("due=%d skipped=%d, want one run", len(batch.due), len(batch.skipped))
				}
				if batch.due[0].due != tc.wantLateAt {
					t.Fatalf("due = %v, want %v", batch.due[0].due, tc.wantLateAt)
				}
				return
			}
			if len(batch.due) != 0 || len(batch.skipped) != 1 {
				t.Fatalf("due=%d skipped=%d, want one skip", len(batch.due), len(batch.skipped))
			}
			if batch.skipped[0].Due != due {
				t.Fatalf("skip due = %v, want %v", batch.skipped[0].Due, due)
			}
		})
	}
}

func TestCronCatchUpCoalescesLatestMissedSlot(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 45, 0, 0, time.UTC)
	latest := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	task := Task{
		ID: "hourly-check", Title: "Hourly check", Prompt: "Check", Repeat: RepeatCron, Cron: "0 * * * *",
		Enabled: true, LastRun: time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC),
	}

	for _, tc := range []struct {
		name     string
		window   int
		wantRuns int
	}{
		{name: "default skips latest slot forty five minutes late", window: 0, wantRuns: 0},
		{name: "opt in runs only the latest slot", window: 120, wantRuns: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task.CatchUpMinutes = tc.window
			batch := planCatchUpTask(t, task, now, false)
			if len(batch.due) != tc.wantRuns {
				t.Fatalf("due runs = %d, want %d (skipped %d)", len(batch.due), tc.wantRuns, len(batch.skipped))
			}
			if tc.wantRuns == 1 && batch.due[0].due != latest {
				t.Fatalf("dispatched due = %v, want latest %v", batch.due[0].due, latest)
			}
			if tc.wantRuns == 0 && len(batch.skipped) != 1 {
				t.Fatalf("skipped = %d, want one collapsed skip", len(batch.skipped))
			}
		})
	}
}

func TestCatchUpWaitsForRunningConversationWithoutPilingUp(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	task := dailyCatchUpTask(120)
	task.LastRun = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

	busy := planCatchUpTask(t, task, now, true)
	if len(busy.due) != 0 || len(busy.skipped) != 0 || busy.changed {
		t.Fatalf("busy plan = due %d, skipped %d, changed %v; want the occurrence held unconsumed", len(busy.due), len(busy.skipped), busy.changed)
	}

	idle := planCatchUpTask(t, task, now.Add(5*time.Minute), false)
	if len(idle.due) != 1 || len(idle.skipped) != 0 {
		t.Fatalf("after idle: due=%d skipped=%d, want one run", len(idle.due), len(idle.skipped))
	}
}

func TestCatchUpWindowValidationAndEditPreservation(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, n := range []int{-1, 1, 29, 1441} {
		task := dailyCatchUpTask(n)
		if err := CheckTask(&task, now); err == nil {
			t.Fatalf("window %d accepted, want a range error", n)
		}
	}
	for _, n := range []int{0, 30, 720, 1440} {
		task := dailyCatchUpTask(n)
		task.Title, task.Prompt = "Brief", "Summarize"
		if err := CheckTask(&task, now); err != nil {
			t.Fatalf("window %d rejected: %v", n, err)
		}
	}
	for _, repeat := range []string{RepeatOnce, RepeatInterval} {
		task := dailyCatchUpTask(120)
		task.Repeat = repeat
		if repeat == RepeatOnce {
			task.At = now.Add(time.Hour)
		} else {
			task.EveryMinutes = 30
		}
		if err := checkCatchUpWindow(&task); err == nil {
			t.Fatalf("%s accepted a calendar-only catch-up window", repeat)
		}
	}

	old := dailyCatchUpTask(720)
	raw := map[string]json.RawMessage{}
	in, err := decodeTaskEdit(raw, old)
	if err != nil {
		t.Fatal(err)
	}
	if got := editTask(old, in, now).CatchUpMinutes; got != 720 {
		t.Fatalf("omitted field changed the stored window to %d", got)
	}
	raw["catch_up_window_minutes"] = json.RawMessage(`180`)
	in, err = decodeTaskEdit(raw, old)
	if err != nil {
		t.Fatal(err)
	}
	if got := editTask(old, in, now).CatchUpMinutes; got != 180 {
		t.Fatalf("sent field saved %d, want 180", got)
	}

	// An older client changing the rule to an interval cannot send the new field; the edit still works and drops
	// the calendar-only setting instead of failing validation.
	raw = map[string]json.RawMessage{
		"repeat":        json.RawMessage(`"interval"`),
		"every_minutes": json.RawMessage(`30`),
	}
	in, err = decodeTaskEdit(raw, old)
	if err != nil {
		t.Fatal(err)
	}
	if in.CatchUpMinutes != 0 {
		t.Fatalf("interval conversion kept catch-up window %d", in.CatchUpMinutes)
	}
}

func TestBriefingSlotUsesCatchUpWindow(t *testing.T) {
	now := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	due := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		window int
		want   time.Time
	}{
		{window: 0},
		{window: 360},
		{window: 720, want: due},
	} {
		task := dailyCatchUpTask(tc.window)
		task.Enabled = true
		if got := task.briefingSlot(now, time.UTC); got != tc.want {
			t.Fatalf("window %d: briefing slot = %v, want %v", tc.window, got, tc.want)
		}
	}
}

func TestCatchUpWindowBoundary(t *testing.T) {
	due := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		window int
		age    time.Duration
		want   bool
	}{
		{window: 0, age: 29 * time.Minute, want: true},
		{window: 0, age: 30 * time.Minute, want: false},
		{window: 120, age: 119 * time.Minute, want: true},
		{window: 120, age: 120 * time.Minute, want: false},
	} {
		task := Task{CatchUpMinutes: tc.window}
		if got := task.withinCatchUp(due, due.Add(tc.age)); got != tc.want {
			t.Fatalf("window=%d age=%v: within=%v want %v", tc.window, tc.age, got, tc.want)
		}
	}
}
