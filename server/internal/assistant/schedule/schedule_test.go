package schedule

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulebackoff"
)

func TestCheckTask(t *testing.T) {
	now := time.Now()
	ok := []Task{
		{Repeat: RepeatDaily, Title: "早报", Prompt: "x", Time: "09:00", Weekdays: []int{5, 1, 1}},
		{Repeat: RepeatInterval, Prompt: "x", EveryMinutes: 30, PermissionMode: "bypassPermissions", Effort: "high", Launcher: "claude-fast"},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Enabled: true, PermissionMode: "acceptEdits"},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(-time.Hour)},                                    // off: a past time is fine
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Launcher: "codex", Effort: "ultra"}, // #6181: a codex task takes its launcher's own levels
	}
	for _, task := range ok {
		if err := CheckTask(&task, now); err != nil {
			t.Fatalf("%+v: %v", task, err)
		}
	}
	d := ok[0]
	_ = CheckTask(&d, now)
	if len(d.Weekdays) != 2 || d.Weekdays[0] != 1 {
		t.Fatalf("weekdays tidied: %v", d.Weekdays)
	}
	bad := []Task{
		{Repeat: RepeatDaily, Title: "x", Prompt: "x", Time: "9am"},
		{Repeat: RepeatDaily, Title: "x", Prompt: "x", Time: "09:00", Weekdays: []int{0}},
		{Repeat: RepeatInterval, Prompt: "x", EveryMinutes: 2},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(-time.Hour), Enabled: true},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), PermissionMode: "yolo"},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Effort: "huge"},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Launcher: "claude", Effort: "ultra"}, // ultra is Codex-only
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Launcher: "codex", Effort: "huge"},
		{Repeat: RepeatOnce, Prompt: "x", At: now.Add(time.Hour), Launcher: "rm -rf"},
		{Repeat: "weekly", Prompt: "x"},
		{Repeat: RepeatOnce, At: now.Add(time.Hour)},
	}
	for _, task := range bad {
		if err := CheckTask(&task, now); err == nil {
			t.Fatalf("%+v should be refused", task)
		}
	}
}

func TestEditTask(t *testing.T) {
	now := time.Now()
	old := Task{ID: "p", Repeat: RepeatInterval, EveryMinutes: 30, At: now.Add(10 * time.Minute), Enabled: true, SessionID: "s1",
		MachineID: "server", LastStatus: RunOK, CreatedBy: "assistant"}
	in := old
	in.LastStatus, in.CreatedBy, in.SessionID, in.MachineID = "", "", "s-other", "elsewhere"
	in.PermissionMode = "bypassPermissions"
	got := editTask(old, in, now)
	if got.LastStatus != RunOK || got.CreatedBy != "assistant" || got.SessionID != "s1" || got.MachineID != "server" ||
		got.PermissionMode != "bypassPermissions" || !got.At.Equal(old.At) {
		t.Fatalf("the hub's fields stay, the conversation can't be pointed elsewhere, the next run stays: %+v", got)
	}
	in.EveryMinutes, in.SessionID = 60, ""
	got = editTask(old, in, now)
	if got.SessionID != "" || !got.At.Equal(now.Add(time.Hour)) {
		t.Fatalf("a new interval starts from now; clearing the conversation means a new one each run: %+v", got)
	}
}

func TestNextRun(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	weekdays := Task{Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true}
	fri := time.Date(2026, 10, 30, 10, 0, 0, 0, loc) // Friday after the run
	if got := schedulebackoff.NextDailyRun(weekdays.Time, weekdays.Weekdays, fri, loc); !got.Equal(time.Date(2026, 11, 2, 9, 0, 0, 0, loc)) {
		t.Fatalf("after Friday 10:00 the next weekday run is Monday 09:00, got %v", got)
	}
	before := time.Date(2026, 10, 26, 8, 59, 0, 0, loc)
	if got := schedulebackoff.NextDailyRun(weekdays.Time, weekdays.Weekdays, before, loc); !got.Equal(time.Date(2026, 10, 26, 9, 0, 0, 0, loc)) {
		t.Fatalf("same day, got %v", got)
	}
	every := Task{Repeat: RepeatDaily, Time: "21:30"}
	if got := schedulebackoff.NextDailyRun(every.Time, every.Weekdays, time.Date(2026, 10, 31, 22, 0, 0, 0, loc), loc); !got.Equal(time.Date(2026, 11, 1, 21, 30, 0, 0, loc)) {
		t.Fatalf("every day, got %v", got)
	}
	if got := schedulebackoff.NextDailyRun("9am", nil, before, loc); !got.IsZero() {
		t.Fatalf("bad time should never run, got %v", got)
	}
	at := before.Add(time.Hour)
	if got := (Task{Repeat: RepeatInterval, At: at, Enabled: true}).Next(before, loc); !got.Equal(at) {
		t.Fatalf("an interval task's next run is its At, got %v", got)
	}
	if got := (Task{Repeat: RepeatOnce, At: at}).Next(before, loc); !got.IsZero() {
		t.Fatalf("a task that is off has no next run, got %v", got)
	}
}

func TestNextRunAcrossClockChanges(t *testing.T) {
	daily := Task{Repeat: RepeatDaily, Time: "02:30", Enabled: true}
	for _, tc := range []struct {
		name, zone   string
		after, first time.Time
		following    time.Time
	}{
		{name: "spring gap", zone: "America/New_York",
			after: time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC),
			first: time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC), following: time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)},
		{name: "fall repeated hour", zone: "Europe/Berlin",
			after: time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC),
			first: time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC), following: time.Date(2026, 10, 26, 1, 30, 0, 0, time.UTC)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loc := mustZone(t, tc.zone)
			first := schedulebackoff.NextDailyRun(daily.Time, daily.Weekdays, tc.after, loc)
			if !first.Equal(tc.first) {
				t.Fatalf("first run = %v (%v), want %v", first, first.In(loc), tc.first)
			}
			if following := schedulebackoff.NextDailyRun(daily.Time, daily.Weekdays, first, loc); !following.Equal(tc.following) {
				t.Fatalf("following run = %v (%v), want %v", following, following.In(loc), tc.following)
			}
		})
	}
}

func TestParseWhen(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Shanghai")
	now := time.Date(2026, 10, 26, 16, 0, 0, 0, loc)
	cases := map[string]time.Time{
		"30m":                       now.Add(30 * time.Minute),
		"2h":                        now.Add(2 * time.Hour),
		"1d":                        now.Add(24 * time.Hour),
		"2026-10-27T09:50:00+08:00": time.Date(2026, 10, 27, 9, 50, 0, 0, loc),
		"2026-10-27 09:50":          time.Date(2026, 10, 27, 9, 50, 0, 0, loc),
	}
	for in, want := range cases {
		got, err := ParseWhen(in, now, loc)
		if err != nil || !got.Equal(want) {
			t.Fatalf("%q: got %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseWhen("tomorrow", now, loc); err == nil {
		t.Fatal("expected an error")
	}
}

// rearm marks a daily task only when it starts counting anew: created, switched on, retimed or given other days.
func TestRearm(t *testing.T) {
	now := time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	base := Task{Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2}, Enabled: true}
	for _, c := range []struct {
		name string
		old  Task
		edit func(*Task)
		want bool
	}{
		{"new", Task{}, func(*Task) {}, true},
		{"switched on", Task{Repeat: RepeatDaily, Time: "09:00", Weekdays: []int{1, 2}}, func(*Task) {}, true},
		{"retimed", base, func(t *Task) { t.Time = "08:00" }, true},
		{"other days", base, func(t *Task) { t.Weekdays = []int{1} }, true},
		{"prompt only", base, func(t *Task) { t.Prompt = "新的" }, false},
		{"switched off", base, func(t *Task) { t.Enabled = false }, false},
	} {
		t2 := base
		c.edit(&t2)
		Rearm(c.old, &t2, now)
		if got := !t2.ArmedAt.IsZero(); got != c.want {
			t.Errorf("%s: armed %v, want %v", c.name, got, c.want)
		}
	}
}

// A day count whose duration does not fit is refused: 213504d wrapped around to about 25 minutes, so at=213504d ran
// soon instead of never. A negative one is refused too.
func TestRelativeRejectsOverflow(t *testing.T) {
	cases := map[string]bool{
		"213504d":      false,
		"106752d":      false, // the first day count past the largest duration
		"99999999999d": false,
		"-1d":          false,
		"106751d":      true,
		"1d":           true,
		"30m":          true,
	}
	for in, want := range cases {
		if d, ok := relative(in); ok != want || (ok && d <= 0) {
			t.Errorf("relative(%q) = %v, %v; want ok %v", in, d, ok, want)
		}
	}
	if _, err := ParseWhen("213504d", time.Now(), time.UTC); err == nil {
		t.Error("at=213504d is refused, not scheduled about 25 minutes from now")
	}
}

func TestStripScheduleHeader(t *testing.T) {
	in := "⏰ 30 分钟巡检（你之前安排的跟进）\n（本该 10-31 11:00 运行，Persona 当时没在运行，晚了 25 分钟；看看还有没有必要按原计划做。）\n\n" +
		"⏰ 30 分钟巡检（定时任务，每 30 分钟）\n（Persona 会按时再运行它，不用再用 schedule_followup 安排下一次。）\n\n跑 detect.sh"
	if got := StripScheduleHeader(in); got != "跑 detect.sh" {
		t.Fatalf("%q", got)
	}
	if got := StripScheduleHeader("⏰ 提醒我喝水"); got != "⏰ 提醒我喝水" {
		t.Fatalf("a prompt of the user's own is kept: %q", got)
	}
}

func TestStripScheduleHeaderPreservesLegacyTaskIdentity(t *testing.T) {
	const body = "巡检"
	for _, brand := range []string{"Persona", "Persona"} {
		prompt := "⏰ 巡检（定时任务，每 30 分钟）\n（" + brand + " 会按时再运行它，不用再用 schedule_followup 安排下一次。）\n\n" + body
		if got := StripScheduleHeader(prompt); got != body {
			t.Fatalf("%s task header remained: %q", brand, got)
		}
		if !SameText(prompt, body) {
			t.Fatalf("%s task no longer matches its saved prompt", brand)
		}
		mixed := "（Persona 会按时再运行它。）\n（Persona 会按时再运行它。）\n\n" + prompt
		if got := StripScheduleHeader(mixed); got != body {
			t.Fatalf("mixed task headers remained: %q", got)
		}
	}
}

// From the model configuration (docs/assistant/model-config.md): a task never carries a model of its own.
func TestTaskEditsCannotCreateModelOverrides(t *testing.T) {
	old := Task{ID: "one", Launcher: "old", Model: "old-model", Effort: "high"}
	in := Task{Title: "任务", Launcher: "requested", Model: "requested-model", Effort: "low", PermissionMode: "bypassPermissions"}
	task := editTask(old, in, old.CreatedAt)
	if task.Launcher != "" || task.Model != "" || task.Effort != "" || task.PermissionMode != "bypassPermissions" {
		t.Fatalf("task edit created a hidden model override: %+v", task)
	}
}

func TestRoutineCheckReadPipeline(t *testing.T) {
	for line, want := range map[string]bool{"gh pr checks 42 | grep ready": true, "gh pr checks 42 | sh": false, "gh pr checks 42 | head | wc": false, "rm file": false, "cat .env": false, "docker ps > file": false} {
		var check RoutineCheck
		check.Command = line
		got, err := new(Component).ApproveRoutineCheck(t.Context(), "machine", "session", &check)
		if got != want || want != (err == nil) {
			t.Fatalf("%s: %v %v", line, got, err)
		}
	}
}
