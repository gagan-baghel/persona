package schedule

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// The snapshot tells the morning / evening briefing what went wrong overnight without a tool call (#4124): each daily task with how
// its last run went, and the scheduled runs that failed or were skipped since yesterday 18:00, newest first, bounded.
func TestSnapshotScheduleTellsMisses(t *testing.T) {
	c := newStorelessL4(t, newFakeHubL4())
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 11, 5, 8, 30, 0, 0, loc)
	setTasks(c,
		Task{ID: "m", Title: "Morning check", Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true,
			LastRun: now.Add(-23 * time.Hour), LastStatus: RunOK},
		Task{ID: "p", Title: "System check", Repeat: RepeatDaily, Time: "02:00", Enabled: true, LastRun: now.Add(-6 * time.Hour), LastStatus: RunFailed,
			LastError: "Temporary service failure"},
		Task{ID: "off", Title: "Disabled task", Repeat: RepeatDaily, Time: "07:00", Enabled: false}, Task{ID: "x", Title: "Evening check"})
	sc := c.LoadSchedule(t.Context())
	sc.Mu.Lock()
	sc.Runs = []ScheduleRun{
		{SpaceAtRun: new(""), RefID: "p", Title: "System check", At: now.Add(-40 * time.Hour), Status: RunFailed, Error: "Before the reporting window"},
		{SpaceAtRun: new(""), RefID: "m", Title: "Morning check", At: now.Add(-23 * time.Hour), Status: RunOK},
		{SpaceAtRun: new(""), RefID: "p", Title: "System check", At: now.Add(-6 * time.Hour), Status: RunFailed, Error: "Temporary service failure"},
	}
	for i := 0; i < 7; i++ {
		sc.Runs = append(sc.Runs, ScheduleRun{SpaceAtRun: new(""), RefID: "x", Title: "Evening check", At: now.Add(-time.Duration(5-i/2) * time.Hour), Status: RunSkipped, Error: "The scheduler was offline"})
	}
	sc.Mu.Unlock()

	snap := prompts.Snapshot{Now: now, Zone: loc.String()}
	c.FillSnapshot(t.Context(), "", &snap)
	routines, routinesTotal, misses, total := snap.Routines, snap.RoutinesTotal, snap.Missed, snap.MissedTotal
	if len(routines) != 2 || routinesTotal != 2 || !strings.HasSuffix(routines[0].Rule, " 09:00") || routines[0].LastStatus != RunOK ||
		routines[1].LastStatus != RunFailed || routines[1].LastWhy != "Temporary service failure" {
		t.Fatalf("routines: %+v (%d)", routines, routinesTotal)
	}
	if total != 8 || len(misses) != 6 {
		t.Fatalf("misses: %d of %d, want 6 of 8 (the one before yesterday 18:00 left out)", len(misses), total)
	}
	if !misses[0].Skipped || misses[0].Label != "Evening check" {
		t.Fatalf("newest first: %+v", misses[0])
	}
	text := prompts.RenderSnapshot(snap)
	for _, want := range []string{"Evening check", "Morning check", "11-04 09:30", "11-05 02:30", "Temporary service failure"} {
		if !strings.Contains(text, want) {
			t.Errorf("snapshot omitted %q: %s", want, text)
		}
	}
	for _, r := range misses {
		if len([]rune(r.Why)) > 61 {
			t.Fatalf("a reason is kept short: %q", r.Why)
		}
	}
}

// Runs are kept in the order they ended and At is when they started: a long 17:59 run recorded at 18:05 sits after an
// 18:01 failure, and must not hide it. More than eight daily tasks say how many there are (#4124 review).
func TestSnapshotScheduleLateRecordedRunAndTotals(t *testing.T) {
	c := newStorelessL4(t, newFakeHubL4())
	loc := time.FixedZone("UTC+8", 8*60*60)
	now := time.Date(2026, 11, 5, 8, 30, 0, 0, loc)
	at := func(d, hh, mm int) time.Time { return time.Date(2026, 11, d, hh, mm, 0, 0, loc) }
	var tasks []Task
	for i := 0; i < 10; i++ {
		tasks = append(tasks, Task{ID: fmt.Sprintf("d%d", i), Title: fmt.Sprintf("Daily task %d", i), Repeat: RepeatDaily, Time: "09:00", Enabled: true})
	}
	setTasks(c, append(tasks, Task{ID: "x"}, Task{ID: "z"})...)
	sc := c.LoadSchedule(t.Context())
	sc.Mu.Lock()
	sc.Runs = []ScheduleRun{
		{SpaceAtRun: new(""), RefID: "x", Title: "System check", At: at(4, 18, 1), Status: RunFailed, Error: "Failed at 18:01"},              // ended first
		{SpaceAtRun: new(""), RefID: "x", Title: "Long run", At: at(4, 17, 59), Status: RunOK},                                               // started before 18:00, recorded later
		{SpaceAtRun: new(""), RefID: "z", Title: "Overnight check", At: at(5, 2, 0), Status: RunSkipped, Error: "The scheduler was offline"}, // newest
	}
	sc.Mu.Unlock()

	snap := prompts.Snapshot{Now: now, Zone: loc.String()}
	c.FillSnapshot(t.Context(), "", &snap)
	routines, routinesTotal, misses, total := snap.Routines, snap.RoutinesTotal, snap.Missed, snap.MissedTotal
	if len(routines) != 8 || routinesTotal != 10 {
		t.Fatalf("daily tasks: %d shown of %d, want 8 of 10", len(routines), routinesTotal)
	}
	if total != 2 || len(misses) != 2 || misses[0].Label != "Overnight check" || misses[1].Label != "System check" {
		t.Fatalf("misses: %+v (%d), want the 02:00 skip then the 18:01 failure", misses, total)
	}
	text := prompts.RenderSnapshot(snap)
	if !strings.Contains(text, "Daily task 7") || strings.Contains(text, "Daily task 8") {
		t.Fatalf("snapshot should render only the first eight tasks: %s", text)
	}
}
