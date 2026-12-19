package schedule

import (
	"context"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

const quietBriefingWorkdays = 3

func (t Task) stockBriefing() bool {
	if !t.Facts || t.Report || t.Repeat != RepeatDaily || t.RunIf != nil || t.PageID != "" || t.TodoID != "" ||
		t.Space != "" || t.SessionID != "" || t.Delivery != nil || t.PromptSelections || t.Inbox == InboxEvery ||
		t.StateNote != nil && t.StateNote.Text != "" {
		return false
	}
	switch t.ID {
	case "morning":
		return t.Prompt == prompts.RenderMorningRoutine()
	case "evening":
		return t.Prompt == prompts.RenderEveningRoutine()
	default:
		return false
	}
}

func (r ScheduleRun) QuietBriefingSkip() bool {
	return r.Status == RunSkipped && r.Quiet && r.ConditionSkipped
}

func quietBriefingReason(lang i18n.Lang) string {
	return i18n.T(lang, "assistant-schedule.briefing_no_updates")
}

// quietBriefingPreflight lets the briefing module gather its facts once. The callback checks the inputs outside
// the fixed facts and permits a skip only when the existing schedule store has saved its history row.
func (c *Component) quietBriefingPreflight(ctx context.Context, t Task, run ScheduleRun, loc *time.Location) func() bool {
	if c.briefing == nil || run.Manual || run.Retried || run.Due.IsZero() || !t.stockBriefing() {
		return nil
	}
	return func() bool {
		return c.briefing.InputsQuiet(ctx, t, run.At) && c.recordQuietBriefingSkip(ctx, run, loc)
	}
}

// quietBriefingFloorDue requires three distinct consecutive scheduled weekdays in the owner's time zone.
// A recorded miss or a gap on a scheduled weekday breaks the sequence. Weekend skips do not count.
func quietBriefingFloorDue(runs []ScheduleRun, t Task, due time.Time, loc *time.Location) bool {
	latest := map[string]ScheduleRun{}
	var lastNonQuiet time.Time
	for _, r := range runs {
		if r.RefID != t.ID || r.Manual || r.Retried || r.Due.IsZero() || !r.Due.Before(due) {
			continue
		}
		if !r.QuietBriefingSkip() && r.Due.After(lastNonQuiet) {
			lastNonQuiet = r.Due
		}
		date := r.Due.In(loc).Format(time.DateOnly)
		if !r.Due.Before(latest[date].Due) {
			latest[date] = r
		}
	}
	day, count := due.In(loc), 0
	for range quietBriefingWorkdays * 7 { // a daily schedule can be narrowed to one weekday per week
		day = day.AddDate(0, 0, -1)
		wd := day.Weekday()
		if wd == time.Saturday || wd == time.Sunday || len(t.Weekdays) != 0 && !slices.Contains(t.Weekdays, int(wd)) {
			continue
		}
		r := latest[day.Format(time.DateOnly)]
		if !r.QuietBriefingSkip() || !r.Due.After(lastNonQuiet) {
			return false
		}
		count++
		if count == quietBriefingWorkdays {
			return true
		}
	}
	return false
}

func briefingHasScheduledFollowup(tasks []Task, run ScheduleRun, loc *time.Location) bool {
	days := 1
	if run.RefID == "evening" {
		days = 2 // the evening review also covers tomorrow's schedule
	}
	end := feedwindow.DayStart(run.At.In(loc).AddDate(0, 0, days))
	return slices.ContainsFunc(tasks, func(t Task) bool {
		return t.Enabled && t.Repeat == RepeatOnce && !t.At.IsZero() && t.At.Before(end)
	})
}

func (c *Component) recordQuietBriefingSkip(ctx context.Context, run ScheduleRun, loc *time.Location) bool {
	run.ID = "run_" + randomHex(4)
	run.Status, run.Error = RunSkipped, quietBriefingReason(c.host.Lang(ctx))
	// The existing condition-skip bit keeps this out of missed runs and failure streaks, including on downgrade.
	run.Quiet, run.ConditionSkipped = true, true
	sc, err := c.LockedSchedule(ctx)
	if err != nil {
		return false
	}
	i := sc.IndexLocked(run.RefID)
	if ctx.Err() != nil || i < 0 || !sc.Tasks[i].stockBriefing() ||
		quietBriefingFloorDue(sc.Runs, sc.Tasks[i], run.Due, loc) || briefingHasScheduledFollowup(sc.Tasks, run, loc) {
		sc.Mu.Unlock()
		return false
	}
	tasks := slices.Clone(sc.Tasks)
	if !tasks[i].LastRun.After(run.Of) {
		tasks[i].ended(run.Status, run.Error, run.Of)
	}
	err = c.SaveScheduleLocked(sc, tasks, []ScheduleRun{run})
	sc.Mu.Unlock()
	if err != nil {
		return false
	}
	c.host.SnapshotOld()
	c.BroadcastSchedule()
	return true
}
