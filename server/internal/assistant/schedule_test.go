//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/schedulebackoff"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestDueTasksRunOnceAndStaleDailyOnesAreSkipped(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(hh, mm int) time.Time { return time.Date(2026, 10, 26, hh, mm, 0, 0, loc) }
	sc := setTasks(h,
		schedule.Task{ID: "r", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: at(9, 0).Add(-24 * time.Hour)},
		schedule.Task{ID: "f1", Repeat: schedule.RepeatOnce, At: at(9, 0).Add(30 * time.Second), Prompt: "y", Enabled: true},
		schedule.Task{ID: "f2", Repeat: schedule.RepeatOnce, At: at(12, 0), Prompt: "z", Enabled: true},
		schedule.Task{ID: "p", Title: "巡检", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: at(8, 50), Prompt: "w", Enabled: true})

	// 09:01: the daily task, the first one-off and the patrol are due (no machine, so the runs just log and give up).
	h.schedule().RunDue(context.Background(), at(9, 1))
	h.schedule().SchedState().Inflight.Wait() // the runs it started give up (no machine) before we look
	if r, _ := taskByID(h, "r"); !r.LastRun.Equal(at(9, 1)) {
		t.Fatalf("the daily task should have run at 09:01, last = %v", r.LastRun)
	}
	if f, _ := taskByID(h, "f1"); f.Enabled || !f.Done() {
		t.Fatalf("a one-off that ran is done: %+v", f)
	}
	if f, _ := taskByID(h, "f2"); !f.Enabled {
		t.Fatal("f2 is still to come")
	}
	if p, _ := taskByID(h, "p"); !p.Enabled || !p.At.Equal(at(9, 20)) {
		t.Fatalf("a little late, the patrol runs now and stays on its half hours: %+v", p)
	}
	// Down for longer than an interval: once now, then every 30 minutes from here.
	sc.Mu.Lock()
	sc.Tasks[3].At = at(7, 0)
	sc.Mu.Unlock()
	h.schedule().RunDue(context.Background(), at(9, 2))
	h.schedule().SchedState().Inflight.Wait() // the runs it started give up (no machine) before we look
	if p, _ := taskByID(h, "p"); !p.At.Equal(at(9, 32)) {
		t.Fatalf("after a long outage: %+v", p)
	}
	if len(h.schedule().TasksView(context.Background(), nil)) != 3 {
		t.Fatal("the app doesn't list a one-off that already ran")
	}
	// A hub that was down all morning does not send the morning briefing at noon.
	sc.Mu.Lock()
	sc.Tasks[0].LastRun = at(9, 0).Add(-24 * time.Hour)
	sc.Mu.Unlock()
	h.schedule().RunDue(context.Background(), at(11, 0))
	h.schedule().SchedState().Inflight.Wait() // the runs it started give up (no machine) before we look
	if r, _ := taskByID(h, "r"); !r.LastRun.Equal(at(11, 0)) || r.LastStatus != schedule.RunSkipped {
		t.Fatalf("a stale run is skipped but recorded: %+v", r)
	}
	// A day later the one-off that ran is gone.
	h.schedule().RunDue(context.Background(), at(9, 2).Add(25*time.Hour))
	h.schedule().SchedState().Inflight.Wait() // the runs it started give up (no machine) before we look
	if _, ok := taskByID(h, "f1"); ok {
		t.Fatal("a one-off that ran a day ago is only history")
	}
}

// Friday's morning briefing ran 72 hours before Monday's, a weekly task's last run 168 hours before: a hub that comes up five
// minutes late on Monday still sends them, and one too late records the miss, as on any other weekday (#3397: it looked
// back two minutes only, and the run was dropped without a trace).
func TestWeekdayTaskCatchesUpOnMonday(t *testing.T) {
	f := readyHub() // a set-up computer: a skip here is a missed time, not one for want of a computer
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	friday := time.Date(2026, 10, 30, 9, 0, 0, 0, loc)
	monday := time.Date(2026, 11, 2, 9, 0, 0, 0, loc)
	setTasks(h,
		schedule.Task{ID: "r", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true, LastRun: friday},
		schedule.Task{ID: "w", Title: "周报", Prompt: "y", Repeat: schedule.RepeatDaily, Time: "09:00", Weekdays: []int{1}, Enabled: true, LastRun: monday.Add(-7 * 24 * time.Hour)},
		schedule.Task{ID: "early", Title: "更早", Prompt: "z", Repeat: schedule.RepeatDaily, Time: "08:00", Weekdays: []int{1, 2, 3, 4, 5}, Enabled: true, LastRun: friday.Add(-time.Hour)},
		schedule.Task{ID: "new", Title: "新建", Prompt: "n", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true})

	at := monday.Add(5 * time.Minute)
	h.schedule().RunDue(context.Background(), at)
	h.schedule().SchedState().Inflight.Wait() // the runs it started give up (no machine) before we look
	for _, id := range []string{"r", "w"} {
		if r, _ := taskByID(h, id); !r.LastRun.Equal(at) || r.LastStatus == schedule.RunSkipped {
			t.Fatalf("%s, five minutes late on Monday, runs: %+v", id, r)
		}
	}
	if r, _ := taskByID(h, "early"); r.LastStatus != schedule.RunSkipped || !r.LastRun.Equal(at) {
		t.Fatalf("an hour past its time it is not sent stale, but the miss is recorded: %+v", r)
	}
	if r, _ := taskByID(h, "new"); !r.LastRun.IsZero() {
		t.Fatalf("a task that never ran still only catches up the last couple of minutes (#664): %+v", r)
	}
	// Tuesday goes by the run Monday recorded, as before.
	h.schedule().RunDue(context.Background(), monday.Add(24*time.Hour+time.Minute))
	h.schedule().SchedState().Inflight.Wait()
	if r, _ := taskByID(h, "r"); !r.LastRun.Equal(monday.Add(24*time.Hour + time.Minute)) {
		t.Fatalf("Tuesday's run: %+v", r)
	}
	if r, _ := taskByID(h, "w"); !r.LastRun.Equal(at) {
		t.Fatalf("the weekly one waits for next Monday: %+v", r)
	}
}

// The 30-minute patrol from 2026-10-31: each run ended with schedule_followup(new_conversation, at=30m, the same
// prompt), so it was a new one-off every time, gone from the app while a run was stuck. Now its first re-schedule
// turns it into one task every 30 minutes, with the launcher and mode the user picked, and later ones change nothing.
func TestARunReschedulingItselfKeepsOneTask(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	m := "server"
	prompt := "按手册巡检一次，最后用 schedule_followup（new_conversation=true，at=30m，prompt 和本条相同）安排下一次。"
	setTasks(h, schedule.Task{ID: "fu_1", Title: "30 分钟巡检", Prompt: prompt, Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute),
		LastRun: time.Now(), MachineID: "server", PermissionMode: "acceptEdits", Launcher: "claude-fast"})
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "followup", RefID: "fu_1", Status: schedule.RunOK, MachineID: "server", SessionID: "run-1"})

	copied := "⏰ 30 分钟巡检（你之前安排的跟进）\n\n" + prompt // the run copies its whole message
	args, _ := json.Marshal(map[string]any{"at": "30m", "prompt": copied, "title": "30 分钟巡检", "new_conversation": true})
	out, err := withConsentApproved(t, h, func() (string, error) {
		return h.schedule().ToolScheduleFollowup(context.Background(), m, "run-1", args)
	})
	if err != nil || !strings.Contains(out, "every 30 分钟") {
		t.Fatalf("schedule: %q, %v", out, err)
	}
	tasks := h.schedule().TasksView(context.Background(), nil)
	if len(tasks) != 1 {
		t.Fatalf("still one task, got %+v", tasks)
	}
	p := tasks[0]
	if p.ID != "fu_1" || p.Repeat != schedule.RepeatInterval || p.EveryMinutes != 30 || !p.Enabled || p.Prompt != prompt ||
		p.PermissionMode != "acceptEdits" || p.Launcher != "" {
		t.Fatalf("one repeating task with the user's settings and the prompt without the ⏰ line: %+v", p)
	}
	if got := schedule.TaskPrompt(p, p.At, p.At, time.UTC, false, false, false); !strings.Contains(got, "不用再用 schedule_followup") ||
		strings.Count(got, "⏰") != 1 {
		t.Fatalf("a repeating run is told it repeats by itself: %q", got)
	}

	// The next run still asks for "the next one": nothing new, the schedule stays.
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: "fu_1", Status: schedule.RunOK, MachineID: "server", SessionID: "run-2"})
	next := p.At
	if out, err = h.schedule().ToolScheduleFollowup(context.Background(), m, "run-2", args); err != nil || !strings.Contains(out, "already repeats") {
		t.Fatalf("again: %q, %v", out, err)
	}
	if tasks = h.schedule().TasksView(context.Background(), nil); len(tasks) != 1 || !tasks[0].At.Equal(next) {
		t.Fatalf("no second task, same next run: %+v", tasks)
	}
	// Turned off in the app: a run doesn't turn it back on.
	sc := h.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks[0].Enabled = false
	sc.Mu.Unlock()
	if out, _ = h.schedule().ToolScheduleFollowup(context.Background(), m, "run-2", args); !strings.Contains(out, "turned off") {
		t.Fatalf("off: %q", out)
	}
	if p, _ := taskByID(h, "fu_1"); p.Enabled {
		t.Fatal("stays off")
	}
	// Another conversation, or another follow-up from this one, is a new task.
	other, _ := json.Marshal(map[string]any{"at": "2h", "prompt": "看看 CI", "title": "看 CI"})
	if _, err := h.schedule().ToolScheduleFollowup(context.Background(), m, "run-2", other); err != nil {
		t.Fatal(err)
	}
	if n := len(h.schedule().TasksView(context.Background(), nil)); n != 2 {
		t.Fatalf("a different follow-up is its own task, have %d", n)
	}
}

// A follow-up the user deleted while one of its runs was going: that run's "schedule the next one" does not bring it
// back, and another conversation's run of the same task's text is not confused with it (#4792).
func TestARunOfADeletedTaskDoesNotBringItBack(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	prompt := "按手册巡检一次，最后用 schedule_followup（new_conversation=true，at=30m，prompt 和本条相同）安排下一次。"
	setTasks(h, schedule.Task{ID: "fu_1", Title: "30 分钟巡检", Prompt: prompt, Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute),
		LastRun: time.Now(), MachineID: "server"},
		schedule.Task{ID: "fu_2", Title: "看 CI", Prompt: "看看 CI", Repeat: schedule.RepeatOnce, At: time.Now().Add(time.Hour), Enabled: true, MachineID: "server"})
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "followup", RefID: "fu_2", Title: "看 CI", At: time.Now().Add(-time.Hour), Status: schedule.RunOK, MachineID: "server", SessionID: "run-1"})
	startedAt := time.Now().Add(-55 * time.Minute)
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "followup", RefID: "fu_1", Title: "30 分钟巡检", At: startedAt,
		Status: schedule.RunOK, Phase: assistantwire.ScheduleRunning, MachineID: "server", SessionID: "run-1"})
	h.schedule().NoteRound("server", "run-1", "fu_1", "", startedAt)
	_, _ = h.schedule().SkipRunID(schedule.ScheduleRun{Kind: "followup", RefID: "fu_1", Title: "30 分钟巡检",
		At: startedAt.Add(20 * time.Minute), MachineID: "server", SessionID: "run-1"}, schedule.ErrTaskBusy)
	if ok, err := h.schedule().DeleteTask(context.Background(), "fu_1"); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}

	copied := "⏰ 30 分钟巡检（你之前安排的跟进）\n\n" + prompt
	for _, a := range []map[string]any{
		{"at": "30m", "prompt": copied, "title": "30 分钟巡检", "new_conversation": true},
		{"at": "30m", "prompt": copied, "new_conversation": true}, // no title: the prompt says which task it is
	} {
		args, _ := json.Marshal(a)
		out, err := h.schedule().ToolScheduleFollowup(context.Background(), "server", "run-1", args)
		if err != nil || !strings.Contains(out, "fu_1") {
			t.Fatalf("told it was deleted: %q, %v", out, err)
		}
		tasks := h.schedule().TasksView(context.Background(), nil)
		if len(tasks) != 1 || tasks[0].ID != "fu_2" || !tasks[0].At.After(time.Now().Add(50*time.Minute)) {
			t.Fatalf("the deleted one stays deleted, the other is untouched: %+v", tasks)
		}
	}
	// Something else asked from that conversation is still a new task.
	other, _ := json.Marshal(map[string]any{"at": "2h", "prompt": "提醒我交周报", "title": "交周报"})
	if _, err := h.schedule().ToolScheduleFollowup(context.Background(), "server", "run-1", other); err != nil {
		t.Fatal(err)
	}
	if n := len(h.schedule().TasksView(context.Background(), nil)); n != 2 {
		t.Fatalf("a different follow-up is its own task, have %d", n)
	}
}

// A run that cancels its own repeating task and, in the same turn, schedules it again (the same title, to change its rule
// or prompt) gets a new task: the conversation deleted it, the user did not (#9090). Deleted in the app or by another
// conversation's tool while the run was going, it stays deleted (#4792).
func TestARunThatCancelsItsOwnTaskCanScheduleItAgain(t *testing.T) {
	ctx := context.Background()
	const title = "Midday check"
	args, _ := json.Marshal(map[string]any{"cron": "30 12 * * 1-5", "title": title, "prompt": "Look at how today's work is going.", "user_requested": true})
	for _, tc := range []struct {
		name, by string // by: "app", or the session whose cancel_followup deletes it
		again    bool
		told     string
	}{
		{"its own conversation", "run-1", true, ""},
		{"the app", "app", false, "assistant-schedule.deleted_not_again"},
		{"another conversation", "run-2", false, "assistant-schedule.deleted_elsewhere_not_again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub()
			f.settings = &Settings{Timezone: "Asia/Shanghai"}
			h := newStorelessService(t, f)
			setTasks(h, schedule.Task{ID: "fu_1", Title: title, Prompt: "Look at how the work is going.", Repeat: schedule.RepeatCron, Cron: "30 12 * * *",
				Enabled: true, LastRun: time.Now().Add(-27 * time.Minute), MachineID: "server", SessionID: "run-1"})
			h.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: "fu_1", Title: title, At: time.Now().Add(-27 * time.Minute), Status: schedule.RunOK,
				MachineID: "server", SessionID: "run-1"})
			if tc.by == "app" {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest("DELETE", "/api/v1/assistant/tasks/fu_1", nil))
				if rec.Code != http.StatusOK {
					t.Fatalf("delete in the app: %d %s", rec.Code, rec.Body)
				}
			} else if out, err := h.runTool(ctx, "server", tc.by, "cancel_followup", json.RawMessage(`{"id":"fu_1"}`)); err != nil || out != "Cancelled." {
				t.Fatalf("cancel: %q %v", out, err)
			}
			if tc.again {
				attestScheduleOwnerTurn(t, h, f, "server", "run-1", "每天定时帮我新建或修改这个周期任务")
			}
			out, err := h.schedule().ToolScheduleFollowup(ctx, "server", "run-1", args)
			if err != nil {
				t.Fatal(err)
			}
			tasks := h.schedule().TasksView(ctx, nil)
			if !tc.again {
				if want := i18n.T(h.lang(ctx), tc.told, i18n.Args{"id": "fu_1", "name": title}); out != want || len(tasks) != 0 {
					t.Fatalf("stays deleted, told so: %q (want %q), %+v", out, want, tasks)
				}
				return
			}
			if len(tasks) != 1 || tasks[0].ID == "fu_1" || tasks[0].Title != title || tasks[0].Cron != "30 12 * * 1-5" ||
				!strings.Contains(out, "Scheduled "+tasks[0].ID) {
				t.Fatalf("scheduled again as a new task: %q, %+v", out, tasks)
			}
		})
	}
}

func TestScheduleFollowupEvery(t *testing.T) {
	h := newStorelessService(t, newFakeHub())
	m := "server"
	setTasks(h)
	attestScheduleOwner(t, h, m, "s1")
	out, err := h.schedule().ToolScheduleFollowup(context.Background(), m, "s1", json.RawMessage(`{"every":"2h","prompt":"看看部署","title":"部署巡检","user_requested":true}`))
	if err != nil || !strings.Contains(out, "every 2 小时") {
		t.Fatalf("%q, %v", out, err)
	}
	tasks := h.schedule().TasksView(context.Background(), nil)
	if len(tasks) != 1 || tasks[0].Repeat != schedule.RepeatInterval || tasks[0].EveryMinutes != 120 || tasks[0].SessionID != "s1" ||
		tasks[0].CreatedBy != "assistant" || tasks[0].PermissionMode != "" {
		t.Fatalf("%+v", tasks)
	}
	if time.Until(tasks[0].At) < 119*time.Minute {
		t.Fatalf("the first run is one interval away: %v", tasks[0].At)
	}
	if _, err := h.schedule().ToolScheduleFollowup(context.Background(), m, "s1", json.RawMessage(`{"every":"1m","prompt":"x"}`)); err == nil {
		t.Fatal("more often than every 5 minutes is refused")
	}
}

// every is held to the range checkTask holds the app to: a task saved every 8 days could not be saved again from the
// app (not even switched off), so the tool refuses it too, and saves nothing.
func TestScheduleFollowupRejectsIntervalOverAWeek(t *testing.T) {
	h := newStorelessService(t, newFakeHub())
	setTasks(h)
	for _, every := range []string{"8d", "169h", "213504d"} {
		args, _ := json.Marshal(map[string]any{"every": every, "prompt": "Check the deploy", "title": "Deploy check"})
		if out, err := h.schedule().ToolScheduleFollowup(context.Background(), "server", "s1", args); err == nil || !strings.Contains(err.Error(), "7d") {
			t.Fatalf("every=%s is refused with the range: %q, %v", every, out, err)
		}
		if tasks := h.schedule().TasksView(context.Background(), nil); len(tasks) != 0 {
			t.Fatalf("every=%s saves nothing: %+v", every, tasks)
		}
	}
	attestScheduleOwner(t, h, "server", "s1")
	if _, err := h.schedule().ToolScheduleFollowup(context.Background(), "server", "s1", json.RawMessage(`{"every":"7d","prompt":"x","user_requested":true}`)); err != nil {
		t.Fatalf("every 7 days is the longest allowed: %v", err)
	}
	tasks := h.schedule().TasksView(context.Background(), nil)
	if len(tasks) != 1 || tasks[0].EveryMinutes != schedule.MaxEvery {
		t.Fatalf("one task every 7 days: %+v", tasks)
	}
	if err := schedule.CheckTask(&tasks[0], time.Now()); err != nil {
		t.Fatalf("the app can save it again: %v", err)
	}
}

func TestScheduleRoutineTool(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	attestScheduleOwnerTurn(t, h, f, "server", "s1", "每天定时帮我新建或修改这个周期任务")
	out, err := h.schedule().ToolScheduleRoutine(context.Background(), "server", "s1", json.RawMessage(`{"title":"周报","prompt":"起草周报","time":"17:00","weekdays":[5],"user_requested":true}`))
	if err != nil || !strings.Contains(out, "周五 17:00") {
		t.Fatalf("create: %q, %v", out, err)
	}
	sc := h.schedule().LoadSchedule(context.Background())
	r := sc.Tasks[len(sc.Tasks)-1]
	if r.CreatedBy != "assistant" || !r.Enabled || r.Title != "周报" || r.Repeat != schedule.RepeatDaily {
		t.Fatalf("routine %+v", r)
	}
	if _, err := h.schedule().ToolScheduleRoutine(context.Background(), "server", "s1", json.RawMessage(`{"id":"`+r.ID+`","enabled":false,"weekdays":[1,2,3,4,5,6,7],"user_requested":true}`)); err != nil {
		t.Fatal(err)
	}
	if r2 := sc.Tasks[len(sc.Tasks)-1]; r2.Enabled || r2.Weekdays != nil || r2.Prompt != "起草周报" {
		t.Fatalf("an update changes only the fields given: %+v", r2)
	}
	if _, err := h.schedule().ToolScheduleRoutine(context.Background(), "", "", json.RawMessage(`{"title":"x","prompt":"y","time":"9am"}`)); err == nil {
		t.Fatal("a bad time is refused")
	}
	if _, err := h.schedule().ToolScheduleRoutine(context.Background(), "", "", json.RawMessage(`{"title":"x","prompt":"y","time":"09:00","weekdays":[0]}`)); err == nil {
		t.Fatal("weekday 0 is refused")
	}
	if !strings.Contains(h.schedule().DescribeSchedule(context.Background(), ""), r.ID) {
		t.Fatal("list_followups shows task ids")
	}
	if ok, err := h.schedule().DeleteTask(context.Background(), r.ID); !ok || err != nil {
		t.Fatalf("delete: %v, %v", ok, err)
	}
	if ok, _ := h.schedule().DeleteTask(context.Background(), r.ID); ok {
		t.Fatal("delete once")
	}
}

// The schedule lives in Postgres: after a restart nothing runs twice, a follow-up missed while the hub was down runs
// once (late), a routine missed by long is skipped, and the history keeps all of it.
func TestScheduleAcrossHubRestart(t *testing.T) {
	store := scheduleStore(t)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(h, m int) time.Time { return time.Date(2026, 10, 26, h, m, 0, 0, loc) }
	boot := func() *Service {
		f := newFakeHub()
		f.settings = &Settings{Timezone: "Asia/Shanghai"}
		return newServiceOn(t, f, store)
	}
	h1 := boot()
	sc := h1.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks = []schedule.Task{{ID: "r9", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: at(9, 0).Add(-24 * time.Hour)},
		{ID: "r11", Title: "午报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "11:00", Enabled: true, LastRun: at(11, 0).Add(-24 * time.Hour)},
		{ID: "f1", Repeat: schedule.RepeatOnce, At: at(9, 0), Prompt: "y", Enabled: true},
		{ID: "f2", Repeat: schedule.RepeatOnce, At: at(10, 0), Title: "看部署", Prompt: "z", Enabled: true}}
	if err := h1.schedule().SaveLocked(sc, sc.Tasks); err != nil {
		t.Fatal(err)
	}
	sc.Mu.Unlock()

	h1.schedule().RunDue(context.Background(), at(9, 0).Add(2*time.Second))
	runs := waitRuns(t, h1, 2) // no assistant machine here: the routine waits for one (skipped, schedule_ready.go), the
	for _, r := range runs {   // one-off is not held back and fails to start; both say so
		want := schedule.RunSkipped
		if r.RefID == "f1" {
			want = schedule.RunFailed
		}
		if r.Status != want || r.Error == "" || !r.Due.Equal(at(9, 0)) {
			t.Fatalf("run %+v", r)
		}
	}

	// The hub restarts at 09:01 and stays down until 11:45.
	h2 := boot()
	h2.schedule().RunDue(context.Background(), at(9, 1))
	if n := len(h2.schedule().LoadSchedule(context.Background()).Runs); n != 2 {
		t.Fatalf("after the restart nothing is due again, have %d runs", n)
	}
	h2.schedule().RunDue(context.Background(), at(11, 45))
	runs = waitRuns(t, h2, 4)
	byRef := map[string]schedule.ScheduleRun{}
	for _, r := range runs[2:] {
		byRef[r.RefID] = r
	}
	if r := byRef["r11"]; r.Status != schedule.RunSkipped || !r.Due.Equal(at(11, 0)) {
		t.Fatalf("the 11:00 routine missed by 45 minutes is skipped: %+v", r)
	}
	if r := byRef["f2"]; r.Kind != "followup" || !r.Due.Equal(at(10, 0)) {
		t.Fatalf("the missed follow-up still runs: %+v", r)
	}
	late := schedule.Task{Repeat: schedule.RepeatOnce, Title: "看部署", Prompt: "z"}
	if p := schedule.TaskPrompt(late, at(10, 0), at(11, 45), loc, false, false, false); !strings.Contains(p, "晚了 1 小时") || !strings.Contains(p, "10-26 10:00") {
		t.Fatalf("a late follow-up is told so: %q", p)
	}
	if p := schedule.TaskPrompt(late, at(10, 0), at(10, 0).Add(30*time.Second), loc, false, false, false); strings.Contains(p, "晚了") {
		t.Fatalf("an on-time follow-up is not: %q", p)
	}

	// A third boot sees the same history and the tasks' last status.
	h3 := boot()
	sc3 := h3.schedule().LoadSchedule(context.Background())
	if len(sc3.Runs) != 4 {
		t.Fatalf("reloaded %d runs", len(sc3.Runs))
	}
	for _, r := range sc3.Tasks {
		if r.LastStatus == "" {
			t.Fatalf("task %s has no last status", r.ID)
		}
	}
	if next := h3.schedule().NextDue(context.Background(), at(11, 46)); !next.Equal(at(9, 0).Add(24 * time.Hour)) {
		t.Fatalf("next due %v, want tomorrow 09:00", next)
	}
}

// flakyScheduleStore keeps settings in memory; reads fail while failRead is set.
type flakyScheduleStore struct {
	noPlans
	mu       sync.Mutex
	failRead bool
	data     map[string][]byte
	puts     int
}

func (s *flakyScheduleStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failRead {
		return false, errors.New("database unavailable")
	}
	b, ok := s.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, out)
}

func (s *flakyScheduleStore) PutSetting(_ context.Context, key string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.data[key] = b
	s.puts++
	return nil
}

// A failed read used to mark the schedule loaded with the two default routines, and the next save wrote them over
// the stored routines and follow-ups (found in review, 2026-11-02). Now nothing is written, and nothing is changed in
// memory either, until a read succeeds: the tools and the app get an error, the scheduler skips its turn.
func TestScheduleReadFailureNeverOverwrites(t *testing.T) {
	ctx := context.Background()
	store := &flakyScheduleStore{data: map[string][]byte{}}
	// Lists from before tasks were one: the first successful read moves them over (and writes).
	_ = store.PutSetting(ctx, schedule.RoutinesKey, []schedule.Routine{{ID: "rt_mine", Title: "我的", Prompt: "p", Time: "08:00", Enabled: true}})
	_ = store.PutSetting(ctx, schedule.FollowupsKey, []schedule.Followup{{ID: "fu_mine", At: time.Now().Add(time.Hour).UTC(), Prompt: "q"}})
	before := map[string]string{}
	for k, v := range store.data {
		before[k] = string(v)
	}
	store.puts, store.failRead = 0, true
	h := newServiceOn(t, newFakeHub(), store)
	m := "server"

	if _, err := h.schedule().ToolScheduleRoutine(ctx, "", "", json.RawMessage(`{"title":"x","prompt":"y","time":"09:00"}`)); !errors.Is(err, schedule.ErrScheduleUnavailable) {
		t.Fatalf("schedule_routine while unreadable: %v", err)
	}
	if _, err := h.schedule().ToolScheduleFollowup(ctx, m, "s1", json.RawMessage(`{"at":"30m","prompt":"y"}`)); !errors.Is(err, schedule.ErrScheduleUnavailable) {
		t.Fatalf("schedule_followup while unreadable: %v", err)
	}
	if _, err := h.schedule().DeleteTask(ctx, "rt_mine"); !errors.Is(err, schedule.ErrScheduleUnavailable) {
		t.Fatalf("delete while unreadable: %v", err)
	}
	if got := h.schedule().DescribeSchedule(ctx, ""); got != schedule.ErrScheduleUnavailable.Error() {
		t.Fatalf("list_followups while unreadable: %q", got)
	}
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: "rt_mine", Status: "ok", At: time.Now().UTC()})
	h.schedule().RunDue(ctx, time.Now())
	if next := h.schedule().NextDue(ctx, time.Now()); !next.IsZero() {
		t.Fatalf("next due while unreadable: %v", next)
	}
	mux := h // the routes the hub relays
	for _, req := range []struct{ method, path, body string }{
		{"GET", "/api/v1/assistant/tasks", ""},
		{"GET", "/api/v1/assistant/routines", ""},
		{"GET", "/api/v1/assistant/followups", ""},
		{"GET", "/api/v1/assistant/runs", ""},
		{"POST", "/api/v1/assistant/tasks", `{"title":"喝水","prompt":"提醒我喝水","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true}`},
		{"PUT", "/api/v1/assistant/tasks/rt_mine", `{"title":"我的","prompt":"p","repeat":"daily","time":"08:00","enabled":false}`},
		{"PUT", "/api/v1/assistant/routines", `{"routines":[]}`},
		{"POST", "/api/v1/assistant/tasks/rt_mine/run", ""},
		{"POST", "/api/v1/assistant/tasks/rt_mine/fresh", ""},
		{"DELETE", "/api/v1/assistant/tasks/fu_mine", ""},
		{"DELETE", "/api/v1/assistant/followups/fu_mine", ""},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(req.method, req.path, strings.NewReader(req.body)))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s while unreadable: %d %s", req.method, req.path, rec.Code, rec.Body)
		}
	}
	if store.puts != 0 {
		t.Fatalf("%d writes while the schedule could not be read", store.puts)
	}
	for k, v := range store.data {
		if before[k] != string(v) {
			t.Fatalf("%s changed while unreadable: %s", k, v)
		}
	}

	// Once the database answers, the stored lists come back (not the defaults) and changes are saved again.
	store.mu.Lock()
	store.failRead = false
	store.mu.Unlock()
	tasks := h.schedule().TasksView(ctx, nil)
	if len(tasks) != 2 || tasks[0].ID != "rt_mine" || tasks[1].ID != "fu_mine" {
		t.Fatalf("tasks after recovery: %+v", tasks)
	}
	puts := store.puts
	if ok, err := h.schedule().DeleteTask(ctx, "fu_mine"); !ok || err != nil {
		t.Fatalf("delete after recovery: %v, %v", ok, err)
	}
	if store.puts == puts {
		t.Fatal("a change after recovery is saved")
	}
}

// A task switched on again, or retimed to earlier today, after its time has gone by: the run due before that is no
// run the hub missed, so nothing is recorded as "Persona was down and missed the time" and the next run comes as usual (#3816).
// Retimed to later today it still runs today; a hub that really was down still records the miss.
func TestNoMissRecordedForARunBeforeTheTaskWasArmed(t *testing.T) {
	f := readyHub() // a set-up computer: a skip here is a missed time, not one for want of a computer
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	wed := func(hh, mm int) time.Time { return time.Date(2026, 11, 4, hh, mm, 0, 0, loc) }
	off := schedule.Task{ID: "r", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: false, LastRun: wed(9, 0).Add(-5 * 24 * time.Hour)}
	on := off
	on.Enabled = true
	schedule.Rearm(off, &on, wed(10, 0)) // switched on at 10:00, an hour after its time
	moved := schedule.Task{ID: "m", Title: "午报", Prompt: "y", Repeat: schedule.RepeatDaily, Time: "11:00", Enabled: true, LastRun: wed(11, 0).Add(-24 * time.Hour)}
	earlier := moved
	earlier.Time = "09:00"
	schedule.Rearm(moved, &earlier, wed(10, 0)) // at 10:00, 11:00 → 09:00
	later := schedule.Task{ID: "l", Title: "晚报", Prompt: "z", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: wed(9, 0).Add(-24 * time.Hour)}
	retimed := later
	retimed.Time = "10:20"
	schedule.Rearm(later, &retimed, wed(10, 0)) // moved to later today
	down := schedule.Task{ID: "d", Title: "日报", Prompt: "w", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: wed(9, 0).Add(-24 * time.Hour)}
	setTasks(h, on, earlier, retimed, down)

	h.schedule().RunDue(context.Background(), wed(10, 1))
	h.schedule().SchedState().Inflight.Wait()
	for _, id := range []string{"r", "m"} {
		if r, _ := taskByID(h, id); r.LastStatus == schedule.RunSkipped || !r.LastRun.Before(wed(10, 0)) {
			t.Fatalf("%s: armed after its time, nothing is due or missed today: %+v", id, r)
		}
	}
	if r, _ := taskByID(h, "d"); r.LastStatus != schedule.RunSkipped {
		t.Fatalf("a task the hub really missed still records it: %+v", r)
	}
	sc := h.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	for _, run := range sc.Runs {
		if run.RefID == "r" || run.RefID == "m" {
			sc.Mu.Unlock()
			t.Fatalf("no run recorded for a task armed after its time: %+v", run)
		}
	}
	sc.Mu.Unlock()

	h.schedule().RunDue(context.Background(), wed(10, 21))
	h.schedule().SchedState().Inflight.Wait()
	if r, _ := taskByID(h, "l"); !r.LastRun.Equal(wed(10, 21)) || r.LastStatus == schedule.RunSkipped {
		t.Fatalf("retimed to later today, it runs today: %+v", r)
	}
	// Thursday they run as ever.
	thu := wed(9, 1).Add(24 * time.Hour)
	h.schedule().RunDue(context.Background(), thu)
	h.schedule().SchedState().Inflight.Wait()
	for _, id := range []string{"r", "m"} {
		if r, _ := taskByID(h, id); !r.LastRun.Equal(thu) || r.LastStatus == schedule.RunSkipped {
			t.Fatalf("%s runs the next day: %+v", id, r)
		}
	}
}

// A task created, or retimed, during its own minute still runs today: at 10:05:20 the owner sets one for 10:05 to
// try it (review of #3915: armed at 10:05:20 it waited until tomorrow). Through the app's routes, as the app does it.
func TestTaskArmedDuringItsMinuteRunsToday(t *testing.T) {
	f := readyHub() // a set-up computer: a skip here is a missed time, not one for want of a computer
	f.settings = &Settings{Timezone: "Asia/Shanghai"}
	h := newStorelessService(t, f)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := time.Date(2026, 11, 4, 10, 5, 20, 0, loc)

	created := schedule.Task{ID: "c", Title: "试一下", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "10:05", Enabled: true}
	schedule.Rearm(schedule.Task{}, &created, at) // created at 10:05:20
	ran := schedule.Task{ID: "r", Title: "早报", Prompt: "y", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: at.Add(-24 * time.Hour)}
	retimed := ran
	retimed.Time = "10:05"
	schedule.Rearm(ran, &retimed, at) // retimed to 10:05 at 10:05:20
	setTasks(h, created, retimed)

	h.schedule().RunDue(context.Background(), at.Add(time.Second))
	h.schedule().SchedState().Inflight.Wait()
	for _, id := range []string{"c", "r"} {
		if r, _ := taskByID(h, id); !r.LastRun.Equal(at.Add(time.Second)) || r.LastStatus == schedule.RunSkipped {
			t.Fatalf("%s, armed during its minute, runs today: %+v", id, r)
		}
	}

	// The app's PUT arms it the same way: switched on during its minute, it runs at once.
	h2 := newStorelessService(t, newFakeHub())
	if sec := time.Now().Second(); sec >= 57 {
		time.Sleep(time.Duration(61-sec) * time.Second) // not across a minute's end
	}
	now := time.Now().In(time.Local)
	hhmm := now.Format("15:04")
	setTasks(h2, schedule.Task{ID: "a", Title: "试", Prompt: "z", Repeat: schedule.RepeatDaily, Time: hhmm, Enabled: false, LastRun: now.Add(-48 * time.Hour)})
	rec := httptest.NewRecorder()
	h2.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/tasks/a",
		strings.NewReader(`{"title":"试","prompt":"z","repeat":"daily","time":"`+hhmm+`","enabled":true}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	a, _ := taskByID(h2, "a")
	if a.ArmedAt.IsZero() || !a.ArmedAt.Before(now.Truncate(time.Minute)) {
		t.Fatalf("armed from the start of the minute: %v (now %v)", a.ArmedAt, now)
	}
	if next := schedulebackoff.NextDailyRun(a.Time, a.Weekdays, a.ArmedAt, time.Local); next.After(now) {
		t.Fatalf("switched on during its minute, its run is due now, not %v", next)
	}
}
