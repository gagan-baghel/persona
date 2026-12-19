package schedule

import (
	"testing"
	"time"
)

func TestBriefingPreflightFloorRequiresConsecutiveWeekdays(t *testing.T) {
	loc := time.UTC
	thursday := time.Date(2026, 11, 5, 9, 0, 0, 0, loc)
	task := Task{ID: "morning"}
	quiet := func(day int) ScheduleRun {
		return ScheduleRun{RefID: task.ID, Due: thursday.AddDate(0, 0, day), Quiet: true, Status: RunSkipped, ConditionSkipped: true}
	}
	tuesday := thursday.AddDate(0, 0, 5)
	friday, saturday := quiet(1), quiet(2)
	friday.Status, friday.Quiet = RunFailed, false
	for _, runs := range [][]ScheduleRun{
		{quiet(0), quiet(1), saturday},
		{quiet(0), friday, quiet(4)},
		{quiet(0), quiet(0), quiet(4)},
	} {
		if quietBriefingFloorDue(runs, task, tuesday, loc) {
			t.Fatalf("interrupted weekdays triggered a run: %+v", runs)
		}
	}
}

func TestBriefingPreflightIncludesLocalFollowups(t *testing.T) {
	loc := time.UTC
	at := time.Date(2026, 11, 5, 9, 0, 0, 0, loc)
	morning := ScheduleRun{RefID: "morning", At: at}
	evening := ScheduleRun{RefID: "evening", At: at.Add(12 * time.Hour)}
	followups := []Task{{Repeat: RepeatOnce, Enabled: true, At: at.Add(2 * time.Hour)}}
	if !briefingHasScheduledFollowup(followups, morning, loc) {
		t.Fatal("the morning brief missed a follow-up later today")
	}
	followups[0].At = at.AddDate(0, 0, 1)
	if briefingHasScheduledFollowup(followups, morning, loc) || !briefingHasScheduledFollowup(followups, evening, loc) {
		t.Fatal("tomorrow's follow-up belongs to the evening review")
	}
}
