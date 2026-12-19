package schedule

import (
	"testing"
	"time"
)

func TestMissedRunsTimeAndAppendOrder(t *testing.T) {
	since := time.Date(2026, 11, 8, 18, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		runs []ScheduleRun
		want int
	}{
		{"at boundary", []ScheduleRun{{At: since, Status: RunFailed}}, 1},
		{"before boundary", []ScheduleRun{{At: since.Add(-time.Second), Status: RunFailed}}, 0},
		{"equal time later success", []ScheduleRun{{At: since, Status: RunFailed}, {At: since, Status: RunOK}}, 0},
		{"equal time earlier success", []ScheduleRun{{At: since, Status: RunOK}, {At: since, Status: RunFailed}}, 1},
		{"later start appended first", []ScheduleRun{{At: since.Add(time.Minute), Status: RunOK}, {At: since, Status: RunFailed}}, 0},
		{"earlier start appended last", []ScheduleRun{{At: since.Add(time.Minute), Status: RunFailed}, {At: since, Status: RunOK}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sc := &Schedule{Runs: tc.runs}
			sc.Mu.Lock()
			defer sc.Mu.Unlock()
			if got := sc.MissedRuns(since); len(got) != tc.want {
				t.Fatalf("missedRuns = %v, want %d", got, tc.want)
			}
		})
	}
}
