package schedule

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// The user's ask (#4658): a repeating task that keeps failing or being skipped was only a line in the run history.
// At streakLimit runs in a row that did not go through, the user gets one push naming the task, the count and the
// last reason; nothing more until it goes through once.
func TestARepeatingTaskThatKeepsNotGoingThroughIsToldOnce(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	setTasks(h, Task{ID: "p", Title: "夜间巡检", Prompt: "巡检", Repeat: RepeatDaily, Time: "02:00", Enabled: true})

	outcome(h, "p", RunFailed, "API Error: 503")
	outcome(h, "p", RunSkipped, "Persona 停机，错过了时间")
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("two in a row is still the history's business: %+v", p)
	}

	outcome(h, "p", RunFailed, "API Error: 503 upstream attempt budget is exhausted")
	p := n.pushed()
	if len(p) != 1 || !strings.Contains(p[0].Title, "夜间巡检") || !strings.Contains(p[0].Title, "3") ||
		!strings.Contains(p[0].Body, "API Error: 503 upstream attempt budget is exhausted") {
		t.Fatalf("one push naming the task, how many and the last reason: %+v", p)
	}

	// A fourth and a fifth: no second push. The streak only grows until a run goes through.
	outcome(h, "p", RunFailed, "x")
	outcome(h, "p", RunSkipped, "y")
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("nothing more until it goes through: %+v", p)
	}

	// Its automatic retry: one that fails too is the same failure over again and tells nothing, and one that went
	// through ends the streak (the task worked) and tells nothing either.
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Status: RunFailed, Retried: true, Error: "retry"})
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Status: RunOK, Retried: true})
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("a retry is quiet whichever way it went: %+v", p)
	}

	// Going through once ends it: three more in a row is news again.
	outcome(h, "p", RunOK, "")
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("a run that went through is quiet: %+v", p)
	}
	outcome(h, "p", RunFailed, "a")
	outcome(h, "p", RunFailed, "b")
	outcome(h, "p", RunFailed, "c")
	if p := n.pushed(); len(p) != 2 || !strings.Contains(p[1].Body, "c") {
		t.Fatalf("after a success the next three in a row are told again: %+v", p)
	}
}

// Only the runs that were meant to happen count: "Run now" is answered in the app (and a failure of it there), and a
// one-off is not a repeating task (its failure is pushed and retried by the run itself).
func TestAnEndTimeDoesNotCountTowardTheStreak(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	setTasks(h, Task{ID: "p", Title: "夜间巡检", Prompt: "巡检", Repeat: RepeatDaily, Time: "02:00", Enabled: false})
	reason := i18n.T(i18n.Default, "assistant-schedule.until")
	for range StreakLimit - 1 {
		h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "夜间巡检", Status: RunSkipped, Error: "missed"})
	}
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "夜间巡检", Status: RunSkipped, Error: reason, Ended: true})
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("reaching the end time is not a missed run: %+v", p)
	}
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "夜间巡检", Status: RunSkipped, Error: "missed again"})
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("the end time should have ended the streak, one skip after it is not three: %+v", p)
	}
}

func TestOnlyRepeatingTasksAndTheirScheduledRunsCountTowardsTheStreak(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	setTasks(h,
		Task{ID: "p", Title: "夜间巡检", Prompt: "巡检", Repeat: RepeatDaily, Time: "02:00", Enabled: true},
		Task{ID: "f", Title: "提醒", Prompt: "提醒", Repeat: RepeatOnce, Enabled: true})

	for i := 0; i < StreakLimit; i++ {
		h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "夜间巡检", Status: RunFailed, Error: "manual", Manual: true})
		h.RecordRun(ScheduleRun{Kind: "followup", RefID: "f", Title: "提醒", Status: RunFailed, Error: "one-off"})
	}
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("立即运行 and one-off runs are not a streak: %+v", p)
	}
	outcome(h, "p", RunFailed, "scheduled")
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("one scheduled failure is not a streak either: %+v", p)
	}
}

// A task skipped night after night because its conversation is still on the last run is a streak like any other: a
// last run stuck working is not pushed anywhere else (#4506 only tells a wait on the user), so the user is told once.
// And an automatic retry that went through ends the streak: the task worked.
func TestABusyStreakIsToldAndARetryThatWorkedEndsIt(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	setTasks(h, Task{ID: "p", Title: "夜间巡检", Prompt: "巡检", Repeat: RepeatDaily, Time: "02:00", Enabled: true})
	for i := 0; i < StreakLimit; i++ {
		h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "夜间巡检", Status: RunSkipped, Error: "上一轮还在运行，这次跳过",
			MachineID: "server", SessionID: "s1"})
	}
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("three busy skips in a row are told once: %+v", p)
	}
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Status: RunOK, Retried: true})
	outcome(h, "p", RunFailed, "a")
	outcome(h, "p", RunFailed, "b")
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("a retry that went through ended the streak, two more is not three: %+v", p)
	}
}

// Runs are recorded when they start and turned failed when their turn ends, so the count can jump past streakLimit
// (#4785): two failures; the third is sent and recorded ok; the fourth is skipped (the conversation is still on the
// third); then the third's turn ends in an error. That is four in a row at once, never exactly three: told then, and
// once only.
func TestAStreakThatJumpsPastTheLimitIsStillToldOnce(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	setTasks(h, Task{ID: "p", Title: "值守", Prompt: "巡检", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})

	outcome(h, "p", RunFailed, "API Error: 503")
	outcome(h, "p", RunFailed, "API Error: 503")
	third := h.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "值守", Status: RunOK})
	outcome(h, "p", RunSkipped, "上一轮还在运行，这次跳过")
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("the third went through as far as anyone knows: %+v", p)
	}

	if !h.UpdateRun(ScheduleRun{ID: third, RefID: "p"}, RunFailed, "API Error: 529 overloaded") {
		t.Error("updateRun says the streak notice went out")
	}
	p := n.pushed()
	if len(p) != 1 || !strings.Contains(p[0].Title, "值守") || !strings.Contains(p[0].Body, "529") {
		t.Fatalf("four in a row is told, with the reason of the run that made it: %+v", p)
	}

	// The same streak growing on is not told again.
	outcome(h, "p", RunFailed, "x")
	outcome(h, "p", RunSkipped, "y")
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("one streak, one notice: %+v", p)
	}
	// A run that goes through ends it; the next three in a row are a new streak, told again.
	outcome(h, "p", RunOK, "")
	outcome(h, "p", RunFailed, "a")
	outcome(h, "p", RunFailed, "b")
	outcome(h, "p", RunFailed, "c")
	if p := n.pushed(); len(p) != 2 || !strings.Contains(p[1].Body, "c") {
		t.Fatalf("a new streak is told once more: %+v", p)
	}
}

// A streak already over the limit when the hub was upgraded was told by #4670's code, which marked nothing (#4881).
// Its next failure is not a new streak: no second notice. A run that goes through still starts one that is told.
func TestAStreakToldBeforeMarksExistedIsNotToldAgain(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	sc := setTasks(h, Task{ID: "p", Title: "值守", Prompt: "巡检", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})
	sc.Mu.Lock()
	for i := range StreakLimit + 1 { // the history as the old code left it: told at the third, no StreakTold
		sc.Runs = append(sc.Runs, ScheduleRun{ID: "run_old" + string(rune('a'+i)), Kind: "routine", RefID: "p", Title: "值守",
			Status: RunFailed, Error: "API Error: 503"})
	}
	sc.Mu.Unlock()

	outcome(h, "p", RunFailed, "API Error: 503")
	if p := n.pushed(); len(p) != 0 {
		t.Fatalf("the fifth in a row of a streak told before the upgrade: %+v", p)
	}
	outcome(h, "p", RunOK, "")
	for range StreakLimit {
		outcome(h, "p", RunFailed, "again")
	}
	if p := n.pushed(); len(p) != 1 || !strings.Contains(p[0].Body, "again") {
		t.Fatalf("a new streak after a run that went through is told: %+v", p)
	}
}

// The history keeps maxRuns runs for all tasks together (#4881): a task that keeps failing outlives the run that told
// its streak. The streak was over the limit before each of those runs, so it is not told again.
func TestAStreakWhoseToldRunFellOutOfTheHistoryIsNotToldAgain(t *testing.T) {
	n := newFakeHubL4().withMachine()
	h := newStorelessL4(t, n)
	sc := setTasks(h, Task{ID: "p", Title: "值守", Prompt: "巡检", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true})

	for range StreakLimit {
		outcome(h, "p", RunFailed, "API Error: 503")
	}
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("three in a row are told: %+v", p)
	}
	for range MaxRuns {
		outcome(h, "p", RunFailed, "API Error: 503")
	}
	if p := n.pushed(); len(p) != 1 {
		t.Fatalf("the same streak is told once, its mark gone or not: %d pushes", len(p))
	}
	sc.Mu.Lock()
	marked := slices.ContainsFunc(sc.Runs, func(r ScheduleRun) bool { return r.StreakTold })
	kept := len(sc.Runs)
	sc.Mu.Unlock()
	if marked || kept != MaxRuns {
		t.Fatalf("the told run is out of the %d kept (marked %v, kept %d)", MaxRuns, marked, kept)
	}
}

// The root's helpers in schedule_streak_test.go these tests use; the root keeps them for its tests that stay.

// outcome records one run of task ref as it ends (recordRun is where the history and the streak are kept).
func outcome(h *Component, ref, status, why string) {
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: ref, Title: ref, Status: status, Error: why})
}
