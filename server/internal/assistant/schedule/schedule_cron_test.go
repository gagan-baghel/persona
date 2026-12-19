package schedule

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Cron tasks sit beside the other three in one list: checkTask tidies each to its own fields, and what was stored before
// reads as it did.
func TestCronTasksBesideTheOtherRules(t *testing.T) {
	now := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	cronTask := Task{Title: "巡检", Prompt: "看看", Repeat: RepeatCron, Cron: "  */30   9-18 * * 1-5 ", Time: "09:00", Weekdays: []int{1},
		EveryMinutes: 30, At: now, Enabled: true}
	if err := CheckTask(&cronTask, now); err != nil {
		t.Fatal(err)
	}
	if cronTask.Cron != "*/30 9-18 * * 1-5" || cronTask.Time != "" || cronTask.Weekdays != nil || cronTask.EveryMinutes != 0 || !cronTask.At.IsZero() {
		t.Fatalf("a cron task keeps only its expression: %+v", cronTask)
	}
	bad := Task{Title: "x", Prompt: "y", Repeat: RepeatCron, Cron: "*/1 * * * *", Enabled: true}
	if err := CheckTask(&bad, now); err == nil || !strings.Contains(err.Error(), "at most every 5 minutes") {
		t.Fatalf("a cron task too often is refused: %v", err)
	}
	none := Task{Title: "x", Prompt: "y", Repeat: RepeatCron, Enabled: true}
	if err := CheckTask(&none, now); err == nil {
		t.Fatal("a cron task needs an expression")
	}
	for _, other := range []Task{
		{Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Cron: "0 9 * * *", Enabled: true},
		{Title: "巡检", Prompt: "x", Repeat: RepeatInterval, EveryMinutes: 30, Cron: "0 9 * * *", Enabled: true},
		{Prompt: "x", Repeat: RepeatOnce, At: now.Add(time.Hour), Cron: "0 9 * * *", Enabled: true},
	} {
		if err := CheckTask(&other, now); err != nil || other.Cron != "" {
			t.Fatalf("a %s task drops an expression: %+v %v", other.Repeat, other, err)
		}
	}
	// A list stored before cron tasks (no cron field) reads the same, and writes nothing new for them.
	stored := `[{"id":"morning","title":"早报","prompt":"x","repeat":"daily","time":"09:00","weekdays":[1,2,3,4,5],"enabled":true},` +
		`{"id":"p","title":"巡检","prompt":"y","repeat":"interval","every_minutes":30,"at":"2026-11-11T10:30:00Z","enabled":true}]`
	var tasks []Task
	if err := json.Unmarshal([]byte(stored), &tasks); err != nil {
		t.Fatal(err)
	}
	again, _ := json.Marshal(tasks)
	if strings.Contains(string(again), `"cron`) || strings.Contains(string(again), `"next_runs"`) {
		t.Fatalf("old tasks gain no cron fields: %s", again)
	}
	tpe := mustZone(t, "Asia/Taipei")
	if n := tasks[0].Next(now, tpe); !n.Equal(time.Date(2026, 11, 12, 9, 0, 0, 0, tpe)) {
		t.Fatalf("the daily task: %v", n)
	}
	if n := tasks[1].Next(now, tpe); !n.Equal(time.Date(2026, 11, 11, 10, 30, 0, 0, time.UTC)) {
		t.Fatalf("the interval task: %v", n)
	}
	cronTask.ID = "c"
	if n := cronTask.Next(now, tpe); !n.Equal(time.Date(2026, 11, 11, 18, 30, 0, 0, tpe)) { // 10:00 UTC is 18:00 in Taipei
		t.Fatalf("the cron task: %v", n)
	}
	// Changing the expression, or switching the task on, arms it as a daily one is armed.
	on := cronTask
	Rearm(cronTask, &on, now)
	if !on.ArmedAt.IsZero() {
		t.Fatal("nothing changed: not rearmed")
	}
	on.Cron = "0 9 * * *"
	if Rearm(cronTask, &on, now); on.ArmedAt.IsZero() {
		t.Fatal("another expression rearms it")
	}
}
