//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/proto"
)

// The scheduling tools default new recurring tasks (every, cron, daily routine) to push: "asked" when push is
// omitted, keep one-shot follow-ups pushing every run, accept explicit push: "every" / "asked", and preserve
// an existing task's push when omitted. Changing push alone does not turn a follow-up into a daily routine.
func TestScheduleToolsTakePush(t *testing.T) {
	h := newStorelessService(t, newFakeHub().withMachine())
	ctx := context.Background()
	setSettings(t, h, func(v *Settings) { v.Main, v.MachineID = "main", "server" })
	tool := func(session, name string, args map[string]any) (string, error) {
		attestScheduleOwner(t, h, "server", session)
		args["user_requested"] = true
		res := awaitConsentResult(t, startConsentToolCall(t.Context(), h, "server", session, name, args)) // no card waits
		return res.out, res.err
	}
	only := func(prefix string) schedule.Task {
		t.Helper()
		sc := h.schedule().LoadSchedule(ctx)
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		var found []schedule.Task
		for _, task := range sc.Tasks {
			if strings.HasPrefix(task.ID, prefix) {
				found = append(found, task)
			}
		}
		if len(found) != 1 {
			t.Fatalf("tasks %s*: %+v", prefix, found)
		}
		return found[0]
	}
	// The owner asks for push every in this turn: the notice is granted with no card (the card's own tests are the
	// schedule component's TestScheduleRoutineNotice*).
	setEvery := func(id string) (string, error) {
		return tool("main", "schedule_routine", map[string]any{"id": id, "push": "every"})
	}

	out, err := tool("main", "schedule_routine", map[string]any{"title": "日报", "prompt": "有要紧的才告诉我", "time": "18:00", "push": "asked"})
	if err != nil || !strings.Contains(out, "notify_user") {
		t.Fatalf("schedule_routine push asked: %q %v", out, err)
	}
	rt := only("rt_")
	if rt.Push != schedule.PushAsked {
		t.Fatalf("routine: %+v", rt)
	}
	if _, err := tool("main", "schedule_routine", map[string]any{"id": rt.ID, "enabled": false}); err != nil || only("rt_").Push != schedule.PushAsked {
		t.Fatalf("a change without push keeps it: %v %+v", err, only("rt_"))
	}
	if _, err := setEvery(rt.ID); err != nil || only("rt_").Push != schedule.PushEvery || !only("rt_").ScheduledBriefingAllowed() {
		t.Fatalf("push every: %v %+v", err, only("rt_"))
	}
	if _, err := tool("main", "schedule_routine", map[string]any{"id": rt.ID, "enabled": true}); err != nil ||
		!only("rt_").EveryRunNotice || !only("rt_").ScheduledBriefingAllowed() {
		t.Fatalf("an edit without push lost explicit every or its approval: %v %+v", err, only("rt_"))
	}
	if _, err := tool("main", "schedule_routine", map[string]any{"id": rt.ID, "prompt": "Different briefing"}); err != nil ||
		!only("rt_").EveryRunNotice || only("rt_").ScheduledBriefingAllowed() {
		t.Fatalf("an unapproved prompt edit can reuse the grant: %v %+v", err, only("rt_"))
	}
	if _, err := tool("main", "schedule_routine", map[string]any{"id": rt.ID, "push": "sometimes"}); err == nil || only("rt_").Push != schedule.PushEvery {
		t.Fatalf("an unknown push is refused: %v %+v", err, only("rt_"))
	}

	out, err = tool("main", "schedule_followup", map[string]any{"prompt": "看看邮箱有没有新邮件", "title": "新邮件", "every": "5m", "push": "asked"})
	if err != nil || !strings.Contains(out, "notify_user") {
		t.Fatalf("schedule_followup push asked: %q %v", out, err)
	}
	fu := only("fu_")
	if fu.Push != schedule.PushAsked || fu.Repeat != schedule.RepeatInterval || fu.SessionID != "" {
		t.Fatalf("a follow-up that pushes only what it sends runs in its own conversation, not the main one: %+v", fu)
	}
	// Asked from another conversation (a leader's patrol), it goes on there (#3673).
	out, err = tool("lead1", "schedule_followup", map[string]any{"prompt": "巡检一遍待办", "title": "巡检", "every": "30m", "push": "asked"})
	if err != nil || !strings.Contains(out, "notify_user") || !strings.Contains(out, "the conversation it came from") {
		t.Fatalf("schedule_followup push asked from a leader conversation: %q %v", out, err)
	}
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	var patrol schedule.Task
	for _, task := range sc.Tasks {
		if task.Title == "巡检" {
			patrol = task
		}
	}
	sc.Mu.Unlock()
	if patrol.Push != schedule.PushAsked || patrol.SessionID != "lead1" || patrol.Repeat != schedule.RepeatInterval {
		t.Fatalf("a quiet follow-up keeps the conversation it came from, other than the main one: %+v", patrol)
	}
	if _, err := h.schedule().DeleteTask(ctx, patrol.ID); err != nil {
		t.Fatal(err)
	}
	// schedule_routine with an id changes any task's push, and only that.
	if _, err := setEvery(fu.ID); err != nil {
		t.Fatal(err)
	}
	if got := only("fu_"); got.Push != schedule.PushEvery || got.Repeat != schedule.RepeatInterval || got.EveryMinutes != 5 || !got.ScheduledBriefingAllowed() {
		t.Fatalf("push changed, nothing else: %+v", got)
	}
	if _, err := tool("main", "schedule_followup", map[string]any{"prompt": "x", "at": "30m", "push": "never"}); err == nil {
		t.Fatal("schedule_followup refuses an unknown push")
	}

	// list_followups says which tasks push only what they send.
	if _, err := tool("main", "schedule_routine", map[string]any{"id": fu.ID, "push": "asked"}); err != nil {
		t.Fatal(err)
	}
	list := h.schedule().DescribeSchedule(ctx, "")
	line := ""
	for _, l := range strings.Split(list, "\n") {
		if strings.Contains(l, fu.ID) {
			line = l
		}
	}
	if !strings.Contains(line, "notify_user") {
		t.Fatalf("list_followups says the follow-up pushes only what it sends: %s", list)
	}
	for _, l := range strings.Split(list, "\n") {
		if strings.Contains(l, rt.ID) && strings.Contains(l, "notify_user") {
			t.Fatalf("a task that pushes every run is listed plainly: %s", l)
		}
	}
}

// New recurring tasks (every, cron, daily routine) created without push default to asked (#21109);
// one-shot follow-ups keep pushing every run, and explicit push: "every" still overrides the default.
func TestNewRecurringTasksDefaultToPushAsked(t *testing.T) {
	h := newStorelessService(t, newFakeHub().withMachine())
	ctx := context.Background()
	setSettings(t, h, func(v *Settings) { v.Main, v.MachineID = "main", "server" })
	tool := func(session, name string, args map[string]any) string {
		t.Helper()
		attestScheduleOwner(t, h, "server", session)
		args["user_requested"] = true
		res := awaitConsentResult(t, startConsentToolCall(t.Context(), h, "server", session, name, args)) // no card waits
		if res.err != nil {
			t.Fatalf("%s(%v): %v", name, args, res.err)
		}
		return res.out
	}
	byTitle := func(title string) schedule.Task {
		t.Helper()
		sc := h.schedule().LoadSchedule(ctx)
		sc.Mu.Lock()
		defer sc.Mu.Unlock()
		for _, task := range sc.Tasks {
			if task.Title == title {
				return task
			}
		}
		t.Fatalf("task %q not found", title)
		return schedule.Task{}
	}

	// Omitted push on recurring tasks defaults to asked.
	out := tool("main", "schedule_followup", map[string]any{"title": "every-default", "prompt": "巡检", "every": "30m"})
	if !strings.Contains(out, "notify_user") {
		t.Fatalf("every without push should explain notify_user: %q", out)
	}
	if got := byTitle("every-default"); got.Repeat != schedule.RepeatInterval || got.Push != schedule.PushAsked || got.SessionID != "" {
		t.Fatalf("every without push: %+v", got)
	}

	out = tool("main", "schedule_followup", map[string]any{"title": "cron-default", "prompt": "巡检", "cron": "0 9 * * 1-5"})
	if !strings.Contains(out, "notify_user") {
		t.Fatalf("cron without push should explain notify_user: %q", out)
	}
	if got := byTitle("cron-default"); got.Repeat != schedule.RepeatCron || got.Push != schedule.PushAsked || got.SessionID != "" {
		t.Fatalf("cron without push: %+v", got)
	}

	out = tool("main", "schedule_routine", map[string]any{"title": "daily-default", "prompt": "巡检", "time": "09:00"})
	if !strings.Contains(out, "notify_user") {
		t.Fatalf("daily routine without push should explain notify_user: %q", out)
	}
	if got := byTitle("daily-default"); got.Repeat != schedule.RepeatDaily || got.Push != schedule.PushAsked {
		t.Fatalf("daily routine without push: %+v", got)
	}

	out = tool("main", "schedule_routine", map[string]any{"title": "routine-cron-default", "prompt": "巡检", "cron": "0 10 * * 1-5"})
	if !strings.Contains(out, "notify_user") {
		t.Fatalf("cron routine without push should explain notify_user: %q", out)
	}
	if got := byTitle("routine-cron-default"); got.Repeat != schedule.RepeatCron || got.Push != schedule.PushAsked {
		t.Fatalf("cron routine without push: %+v", got)
	}

	// One-shot follow-up without push keeps every-run push.
	out = tool("main", "schedule_followup", map[string]any{"title": "once-default", "prompt": "提醒开会", "at": "30m"})
	if strings.Contains(out, "notify_user") {
		t.Fatalf("one-shot without push should push every run: %q", out)
	}
	if got := byTitle("once-default"); got.Repeat != schedule.RepeatOnce || got.Push != schedule.PushEvery || got.SessionID != "main" {
		t.Fatalf("one-shot without push: %+v", got)
	}

	// Explicit push: "every" overrides the new recurring default on all recurring paths.
	out = tool("main", "schedule_followup", map[string]any{"title": "every-explicit", "prompt": "报进度", "every": "1h", "push": "every"})
	if strings.Contains(out, "notify_user") {
		t.Fatalf("every with push=every should push every run: %q", out)
	}
	if got := byTitle("every-explicit"); got.Repeat != schedule.RepeatInterval || got.Push != schedule.PushEvery {
		t.Fatalf("every with push=every: %+v", got)
	}

	out = tool("main", "schedule_followup", map[string]any{"title": "cron-explicit", "prompt": "周报", "cron": "0 17 * * 5", "push": "every"})
	if strings.Contains(out, "notify_user") {
		t.Fatalf("cron with push=every should push every run: %q", out)
	}
	if got := byTitle("cron-explicit"); got.Repeat != schedule.RepeatCron || got.Push != schedule.PushEvery {
		t.Fatalf("cron with push=every: %+v", got)
	}

	out = tool("main", "schedule_routine", map[string]any{"title": "daily-explicit", "prompt": "早报", "time": "08:30", "push": "every"})
	if strings.Contains(out, "notify_user") {
		t.Fatalf("daily routine with push=every should push every run: %q", out)
	}
	if got := byTitle("daily-explicit"); got.Repeat != schedule.RepeatDaily || got.Push != schedule.PushEvery || !got.ScheduledBriefingAllowed() {
		t.Fatalf("daily routine with push=every: %+v", got)
	}
}

// Existing stored tasks — including recurring tasks persisted without any "push" JSON field — must keep their
// every-run push behavior unchanged across load, views, completion gating, schedule_routine edits, PUT edits,
// legacy routines PUT, and scheduleOwn reschedules (#21109). Built-in default morning/evening briefings also
// keep pushing every run.
func TestExistingTasksWithoutPushFieldPreserveEveryRunBehavior(t *testing.T) {
	ctx := context.Background()
	n := newFakeHub().withMachine()
	st := memStoreOf(map[string][]byte{
		// Stored JSON intentionally omits the "push" key on daily, interval, and cron tasks (and has one explicit "asked").
		schedule.TasksKey: []byte(`[
			{"id":"legacy_daily","title":"旧早报","prompt":"给我早报","repeat":"daily","time":"09:00","enabled":true,"run_machine_id":"server","run_session_id":"own-legacy-daily"},
			{"id":"legacy_interval","title":"旧巡检","prompt":"查一下","repeat":"interval","every_minutes":30,"at":"2099-01-01T09:00:00Z","enabled":true,"run_machine_id":"server","run_session_id":"own-legacy-interval"},
			{"id":"legacy_cron","title":"旧周报","prompt":"写周报","repeat":"cron","cron":"0 17 * * 5","enabled":true,"run_machine_id":"server","run_session_id":"own-legacy-cron"},
			{"id":"legacy_asked","title":"旧静默","prompt":"盯邮箱","repeat":"interval","every_minutes":10,"at":"2099-01-01T09:00:00Z","enabled":true,"push":"asked","run_machine_id":"server","run_session_id":"own-legacy-asked"}
		]`),
	})
	h := newServiceOn(t, n, st)
	setSettings(t, h, func(v *Settings) { v.Main, v.MachineID = "main-1", "server" })

	// 1. Loaded tasks without a stored "push" field read as pushEvery (""), NOT pushAsked.
	for _, id := range []string{"legacy_daily", "legacy_interval", "legacy_cron"} {
		got, ok := taskByID(h, id)
		if !ok {
			t.Fatalf("missing task %s", id)
		}
		if got.Push != schedule.PushEvery || got.PushesOnlyAsked() {
			t.Fatalf("stored %s without push field turned into %q", id, got.Push)
		}
	}
	if got, ok := taskByID(h, "legacy_asked"); !ok || got.Push != schedule.PushAsked {
		t.Fatalf("stored legacy_asked lost push=asked: %+v", got)
	}

	// 2. Completion push / mirror gating keeps pushing legacy tasks without "push", while legacy_asked stays quiet.
	for _, sid := range []string{"own-legacy-daily", "own-legacy-interval", "own-legacy-cron"} {
		sess := proto.Session{SessionID: sid, Status: proto.StatusDone, Assistant: true, LastText: "结果好了。"}
		n.setSessions("server", sess)
		if h.schedule().QuietTaskOwnFinish(ctx, sess) || h.quietTaskTurn(ctx, "server", sid) {
			t.Fatalf("legacy task %s without push field must not be suppressed", sid)
		}
	}
	askedSess := proto.Session{SessionID: "own-legacy-asked", Status: proto.StatusDone, Assistant: true, LastText: "没有新邮件。"}
	n.setSessions("server", askedSess)
	if !h.schedule().QuietTaskOwnFinish(ctx, askedSess) || !h.quietTaskTurn(ctx, "server", "own-legacy-asked") {
		t.Fatal("legacy_asked should remain quiet")
	}

	// 3. TaskViews preserve empty Push on legacy tasks.
	views := h.schedule().TaskViews(ctx)
	for _, v := range views {
		if strings.HasPrefix(v.ID, "legacy_") && v.ID != "legacy_asked" && v.Push != schedule.PushEvery {
			t.Fatalf("taskView %s push = %q, want %q", v.ID, v.Push, schedule.PushEvery)
		}
	}

	// 4. Editing a legacy task via schedule_routine (with id, omitting push) keeps pushEvery.
	attestScheduleOwner(t, h, "server", "main-1")
	raw, _ := json.Marshal(map[string]any{"id": "legacy_daily", "time": "09:30", "user_requested": true})
	if _, err := h.runTool(ctx, "server", "main-1", "schedule_routine", raw); err != nil {
		t.Fatalf("schedule_routine edit legacy_daily: %v", err)
	}
	if got, _ := taskByID(h, "legacy_daily"); got.Push != schedule.PushEvery || got.Time != "09:30" {
		t.Fatalf("schedule_routine edit without push changed legacy_daily push: %+v", got)
	}

	// 5. Editing a legacy task via PUT /api/v1/assistant/tasks/{id} omitting push keeps pushEvery.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/tasks/legacy_cron", strings.NewReader(
		`{"title":"旧周报","prompt":"写周报 v2","repeat":"cron","cron":"0 17 * * 5","enabled":true}`)))
	if rec.Code != 200 {
		t.Fatalf("PUT legacy_cron: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, "legacy_cron"); got.Push != schedule.PushEvery {
		t.Fatalf("PUT without push changed legacy_cron push: %+v", got)
	}

	// 6. Legacy PUT /api/v1/assistant/routines keeps pushEvery on legacy_daily.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/assistant/routines", strings.NewReader(
		`{"routines":[{"id":"legacy_daily","title":"旧早报","prompt":"给我早报","time":"09:15","enabled":true}]}`)))
	if rec.Code != 200 {
		t.Fatalf("PUT routines: %d %s", rec.Code, rec.Body)
	}
	if got, _ := taskByID(h, "legacy_daily"); got.Push != schedule.PushEvery || got.Time != "09:15" {
		t.Fatalf("legacy routines PUT changed legacy_daily push: %+v", got)
	}

	// 7. Rescheduling an existing interval task via scheduleOwn without push keeps pushEvery.
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: "legacy_interval", SessionID: "own-legacy-interval", Status: schedule.RunOK})
	sc.Mu.Unlock()
	raw, _ = json.Marshal(map[string]any{"title": "旧巡检", "prompt": "查一下 v2", "every": "30m"})
	if _, err := withConsentApproved(t, h, func() (string, error) {
		return h.runTool(ctx, "server", "own-legacy-interval", "schedule_followup", raw)
	}); err != nil {
		t.Fatalf("scheduleOwn legacy_interval: %v", err)
	}
	if got, _ := taskByID(h, "legacy_interval"); got.Push != schedule.PushEvery {
		t.Fatalf("scheduleOwn without push changed legacy_interval push: %+v", got)
	}

	// 8. Built-in default morning/evening briefings still push every run.
	for _, def := range schedule.TasksFrom(schedule.DefaultRoutines("zh-Hans"), nil) {
		if def.Push != schedule.PushEvery {
			t.Fatalf("default routine %s push = %q, want %q", def.ID, def.Push, schedule.PushEvery)
		}
	}
}

// A follow-up a task's own run schedules for itself reschedules that task (scheduleOwn): it keeps the task's push
// unless the call gives one.
func TestScheduleOwnKeepsPush(t *testing.T) {
	h := newStorelessService(t, newFakeHub().withMachine())
	ctx := context.Background()
	setTasks(h, schedule.Task{ID: "fu_own", Title: "新邮件", Prompt: "看看邮箱", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute), Enabled: false,
		MachineID: "server", Push: schedule.PushAsked, LastRun: time.Now().Add(-time.Minute)})
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: "fu_own", SessionID: "run-1", Status: schedule.RunOK})
	sc.Mu.Unlock()
	tool := func(args map[string]any) {
		t.Helper()
		raw, _ := json.Marshal(args)
		if _, err := withConsentApproved(t, h, func() (string, error) {
			return h.runTool(ctx, "server", "run-1", "schedule_followup", raw)
		}); err != nil {
			t.Fatal(err)
		}
	}
	tool(map[string]any{"prompt": "看看邮箱", "title": "新邮件", "at": "30m"})
	if got, _ := taskByID(h, "fu_own"); got.Push != schedule.PushAsked || !got.Enabled {
		t.Fatalf("rescheduled without push: %+v", got)
	}
	tool(map[string]any{"prompt": "看看邮箱", "title": "新邮件", "at": "30m", "push": "every"})
	if got, _ := taskByID(h, "fu_own"); got.Push != schedule.PushEvery {
		t.Fatalf("rescheduled with push every: %+v", got)
	}
}

// A run rescheduling a follow-up that continues a conversation cannot give it its own launcher: those runs keep the
// conversation's. Refused before the task is touched.
func TestScheduleOwnRefusesAModelOverrideIntoASourceConversation(t *testing.T) {
	h := newStorelessService(t, newFakeHub().withMachine())
	ctx := context.Background()
	setTasks(h, schedule.Task{ID: "fu_own", Title: "新邮件", Prompt: "看看邮箱", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute), Enabled: false,
		MachineID: "server", SessionID: "source-1", LastRun: time.Now().Add(-time.Minute)})
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: "fu_own", SessionID: "run-1", Status: schedule.RunOK})
	sc.Mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"prompt": "看看邮箱", "title": "新邮件", "at": "30m", "launcher": "cheap"})
	if _, err := h.runTool(ctx, "server", "run-1", "schedule_followup", raw); err == nil {
		t.Fatal("a launcher override for a run into a source conversation was accepted")
	}
	if got, _ := taskByID(h, "fu_own"); got.Enabled {
		t.Fatalf("the refused call still rescheduled the task: %+v", got)
	}
	// A task with its own conversation: an invalid launcher is refused before the reschedule is saved.
	setTasks(h, schedule.Task{ID: "fu_own2", Title: "自己的", Prompt: "看看", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute), Enabled: false,
		MachineID: "server"})
	sc = h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: "fu_own2", SessionID: "run-2", Status: schedule.RunOK})
	sc.Mu.Unlock()
	raw, _ = json.Marshal(map[string]any{"prompt": "看看", "title": "自己的", "at": "30m", "launcher": "no-such-launcher"})
	if _, err := h.runTool(ctx, "server", "run-2", "schedule_followup", raw); err == nil {
		t.Fatal("an invalid launcher was accepted")
	}
	if got, _ := taskByID(h, "fu_own2"); got.Enabled {
		t.Fatalf("the refused call still rescheduled the task: %+v", got)
	}
}

// The channels' mirror leaves out a quiet task's own conversation when its turn ended normally on Claude Code or a
// headless Codex, like the hub's finished push; an error (a Codex turn the model service cut off too), a cut-off, a
// runtime's, another conversation or a task that pushes every run is mirrored as ever.
func TestQuietTaskTurn(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	ctx := context.Background()
	setTasks(h,
		schedule.Task{ID: "fu_q", Title: "新邮件", Prompt: "x", Repeat: schedule.RepeatInterval, EveryMinutes: 5, Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "own-q"},
		schedule.Task{ID: "fu_e", Title: "早报", Prompt: "y", Repeat: schedule.RepeatInterval, EveryMinutes: 5, Enabled: true, RunMachineID: "server", RunSessionID: "own-e"})
	for _, c := range []struct {
		name string
		s    proto.Session
		want bool
	}{
		{"normal finish", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "没有新邮件。"}, true},
		{"model error", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "没有新邮件。", TurnError: "overloaded"}, false},
		{"cut off", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "API Error: 529 overloaded"}, false},
		{"a task that pushes every run", proto.Session{SessionID: "own-e", Status: proto.StatusDone, LastText: "早报好了。"}, false},
		{"another conversation", proto.Session{SessionID: "main-1", Status: proto.StatusDone, LastText: "好的。"}, false},
		{"headless codex", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "没有新邮件。", Agent: "codex"}, true},
		{"headless codex, failed turn", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "我先查一下收件箱。", Agent: "codex",
			TurnError: "unexpected status 503 Service Unavailable", TurnErrorKind: proto.TurnErrorTransient}, false},
		{"agy normal finish", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "本轮无新增，保持静默结束。", Agent: "agy"}, true},
		{"agy failed turn", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "扫描中断。", Agent: "agy",
			TurnError: "quota exhausted", TurnErrorKind: proto.TurnErrorUsageLimit}, false},
		{"a runtime", proto.Session{SessionID: "own-q", Status: proto.StatusDone, LastText: "没有新邮件。", Agent: "dsh"}, false},
	} {
		n.setSessions("server", c.s)
		if got := h.quietTaskTurn(ctx, "server", c.s.SessionID); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// Another task does not run into a quiet task's conversation, where its finished turns would go unpushed: a follow-up
// asked from there runs in its own, and one that already pointed there is sent elsewhere (#2396).
func TestOtherTasksStayOutOfAQuietConversation(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	ctx := context.Background()
	setTasks(h,
		schedule.Task{ID: "fu_q", Title: "新邮件", Prompt: "看看邮箱", Repeat: schedule.RepeatInterval, EveryMinutes: 5, At: time.Now().Add(time.Hour), Enabled: true,
			MachineID: "server", Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "own-q", RunLauncher: "claude"},
		schedule.Task{ID: "fu_b", Title: "提醒喝水", Prompt: "提醒我喝水", Repeat: schedule.RepeatOnce, At: time.Now().Add(time.Hour), Enabled: true,
			MachineID: "server", SessionID: "own-q"})
	raw, _ := json.Marshal(map[string]any{"prompt": "一小时后提醒我开会", "title": "开会", "at": "1h"})
	if _, err := h.runTool(ctx, "server", "own-q", "schedule_followup", raw); err != nil {
		t.Fatal(err)
	}
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	var made schedule.Task
	for _, task := range sc.Tasks {
		if task.Title == "开会" {
			made = task
		}
	}
	sc.Mu.Unlock()
	if made.ID == "" || made.SessionID != "" || made.Push != schedule.PushEvery {
		t.Fatalf("a follow-up asked in a quiet task's conversation runs in its own: %+v", made)
	}
	n.setSessions("server", proto.Session{SessionID: "own-q", Status: proto.StatusDone, Assistant: true})
	if _, err := runNow(t, h, "fu_b"); err != nil {
		t.Fatal(err)
	}
	if got := n.lastSend(t)["session_id"]; got == "own-q" {
		t.Fatalf("a task that pushes every run was sent into the quiet conversation: %v", n.lastSend(t))
	}
}

// A quiet task whose conversation became the main one starts a new one: the main conversation is never quiet.
func TestQuietTaskLeavesTheMainConversation(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	ctx := context.Background()
	setTasks(h, schedule.Task{ID: "fu_q", Title: "新邮件", Prompt: "看看邮箱", Repeat: schedule.RepeatInterval, EveryMinutes: 5, At: time.Now().Add(time.Hour),
		Enabled: true, MachineID: "server", Push: schedule.PushAsked})
	if _, err := runNow(t, h, "fu_q"); err != nil { // the first run starts the task's own conversation
		t.Fatal(err)
	}
	own, _ := taskByID(h, "fu_q")
	if own.RunSessionID == "" {
		t.Fatalf("no conversation of its own: %+v", own)
	}
	n.setSessions("server", proto.Session{SessionID: own.RunSessionID, Status: proto.StatusDone, Assistant: true, LastText: "没有新邮件。"})
	if _, err := runNow(t, h, "fu_q"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] != own.RunSessionID {
		t.Fatalf("the next run goes on in its own conversation: %v", p)
	}
	if !h.quietTaskTurn(ctx, "server", own.RunSessionID) {
		t.Fatal("its own conversation's normal finish is not mirrored")
	}

	setSettings(t, h, func(v *Settings) { v.Main = own.RunSessionID }) // the user makes it the main conversation
	if h.quietTaskTurn(ctx, "server", own.RunSessionID) {
		t.Fatal("the main conversation's turns are mirrored as ever")
	}
	if _, err := runNow(t, h, "fu_q"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] == own.RunSessionID {
		t.Fatalf("the run went into the main conversation: %v", p)
	}
}

// A quiet task's run, renewing itself with the message it was sent (what the prompt tells a patrol to do), is
// rescheduled — the note about pushing does not stop it being recognised — and keeps its push; the saved prompt has
// none of the run's notes.
func TestRenewingAQuietTaskKeepsIt(t *testing.T) {
	h := newStorelessService(t, newFakeHub().withMachine())
	ctx := context.Background()
	task := schedule.Task{ID: "fu_own", Title: "新邮件", Prompt: "看看邮箱有没有新邮件，有就告诉我", Repeat: schedule.RepeatOnce, At: time.Now().Add(-time.Minute),
		Enabled: false, MachineID: "server", Push: schedule.PushAsked, LastRun: time.Now().Add(-time.Minute), RunMachineID: "server", RunSessionID: "run-1"}
	setTasks(h, task)
	sc := h.schedule().LoadSchedule(ctx)
	sc.Mu.Lock()
	sc.Runs = append(sc.Runs, schedule.ScheduleRun{RefID: "fu_own", SessionID: "run-1", Status: schedule.RunOK})
	sc.Mu.Unlock()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	for _, continued := range []bool{false, true} {
		sent := schedule.TaskPrompt(task, time.Now(), time.Now(), loc, false, false, continued)
		if !strings.Contains(sent, "notify_user") {
			t.Fatalf("the run's message says how it pushes: %s", sent)
		}
		raw, _ := json.Marshal(map[string]any{"prompt": sent, "at": "30m", "new_conversation": true})
		var err error
		if !continued {
			_, err = withConsentApproved(t, h, func() (string, error) {
				return h.runTool(ctx, "server", "run-1", "schedule_followup", raw)
			})
		} else {
			_, err = h.runTool(ctx, "server", "run-1", "schedule_followup", raw)
		}
		if err != nil {
			t.Fatal(err)
		}
		sc.Mu.Lock()
		n := len(sc.Tasks)
		sc.Mu.Unlock()
		got, _ := taskByID(h, "fu_own")
		if n != 1 || got.Push != schedule.PushAsked || !got.Enabled || got.Prompt != task.Prompt {
			t.Fatalf("continued %v: renewed as itself, asked, with its own prompt: %d tasks, %+v", continued, n, got)
		}
	}
}

// Settings that could not be read are not "no main conversation": the quiet task's conversation, which the user may
// have made the main one, is mirrored as ever, and the task does not go on in it.
func TestQuietTaskWhenTheMainConversationIsUnknown(t *testing.T) {
	ctx := context.Background()
	store := &flakyScheduleStore{data: map[string][]byte{}}
	n := newFakeHub().withMachine()
	h := newServiceOn(t, n, store)
	setTasks(h, schedule.Task{ID: "fu_q", Title: "新邮件", Prompt: "看看邮箱", Repeat: schedule.RepeatInterval, EveryMinutes: 5, At: time.Now().Add(time.Hour),
		Enabled: true, MachineID: "server", Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "own-q", RunLauncher: "claude"})
	n.setSessions("server", proto.Session{SessionID: "own-q", Status: proto.StatusDone, Assistant: true, LastText: "没有新邮件。"})
	if !h.quietTaskTurn(ctx, "server", "own-q") || h.schedule().MayBeMain(ctx, "own-q") {
		t.Fatal("with the settings read (no main conversation), the quiet task's normal finish is not mirrored")
	}
	store.mu.Lock()
	store.failRead = true
	store.mu.Unlock()
	h.prefs.profile.Replace(nil, time.Time{}) // what was read has gone stale
	if h.quietTaskTurn(ctx, "server", "own-q") {
		t.Fatal("the main conversation is not known: mirrored as ever")
	}
	if !h.schedule().MayBeMain(ctx, "own-q") {
		t.Fatal("the task's conversation may be the main one: it does not go on in it")
	}
}

// A quiet follow-up keeps its source conversation without holding all its pushes. Its actual input identifies a
// quiet completion; a later user turn has no such mode. The main conversation remains excluded.
func TestQuietFollowupUsesItsInputSource(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	ctx := context.Background()
	setSettings(t, h, func(v *Settings) { v.Main, v.MachineID = "main-1", "server" })
	setTasks(h,
		schedule.Task{ID: "fu_p", Title: "巡检", Prompt: "巡检一遍待办", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: time.Now().Add(time.Hour),
			Enabled: true, MachineID: "server", SessionID: "lead1", Push: schedule.PushAsked},
		schedule.Task{ID: "fu_e", Title: "日报", Prompt: "写日报", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: time.Now().Add(time.Hour),
			Enabled: true, MachineID: "server", SessionID: "lead2"})
	idle := proto.Session{SessionID: "lead1", Status: proto.StatusDone, Assistant: true, LastText: "没有新情况。"}
	n.setSessions("server", idle, proto.Session{SessionID: "lead2", Status: proto.StatusDone, Assistant: true, LastText: "日报好了。"})
	n.known["lead1"], n.known["lead2"] = true, true // both listed sources have transcripts that resume_only may continue

	if _, err := runNow(t, h, "fu_p"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] != "lead1" || p[holdPushesParam] == true {
		t.Fatalf("the run goes on in its conversation without a conversation-wide hold: %v", p)
	}
	n.mu.Lock()
	n.items = []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "巡检一遍待办", Source: schedule.TaskMessageSource(schedule.Task{SessionID: "lead1", Push: schedule.PushAsked})},
		{Role: "assistant", Kind: proto.KindText, Text: "没有新情况。"},
	}
	n.mu.Unlock()
	if h.supervising("lead1") || !h.quietTaskTurn(ctx, "server", "lead1") {
		t.Fatal("the actual scheduled input, not the conversation, makes this answer quiet")
	}
	failed := idle
	failed.TurnError = "overloaded"
	n.setSessions("server", failed)
	if h.quietTaskTurn(ctx, "server", "lead1") {
		t.Fatal("a failed run is mirrored as ever")
	}
	n.setSessions("server", idle)
	h.UserSpoke(ctx, SessionRef{MachineID: "server", SessionID: "lead1"})
	if !h.quietTaskTurn(ctx, "server", "lead1") {
		t.Fatal("receiving another input cannot change the patrol reply's origin")
	}
	n.mu.Lock()
	n.items = []proto.Item{
		{Role: "user", Kind: proto.KindText, Text: "Show me the details"},
		{Role: "assistant", Kind: proto.KindText, Text: "Here are the details"},
	}
	n.mu.Unlock()
	if h.quietTaskTurn(ctx, "server", "lead1") {
		t.Fatal("the user's own subsequent turn is mirrored as ever")
	}

	busy := idle
	busy.Status = proto.StatusWorking
	n.setSessions("server", busy)
	if _, err := runNow(t, h, "fu_p"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] != "lead1" || p[holdPushesParam] == true || h.supervising("lead1") {
		t.Fatalf("a run that comes while another turn is on holds nothing: %v", p)
	}

	if _, err := runNow(t, h, "fu_e"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] != "lead2" || p[holdPushesParam] == true || h.supervising("lead2") {
		t.Fatalf("a task that pushes every run holds nothing: %v", p)
	}

	setSettings(t, h, func(v *Settings) { v.Main = "lead1" })
	n.setSessions("server", idle)
	if _, err := runNow(t, h, "fu_p"); err != nil {
		t.Fatal(err)
	}
	if p := n.lastSend(t); p["session_id"] == "lead1" || h.supervising("lead1") {
		t.Fatalf("the main conversation is never quiet: %v", p)
	}
}

// End-to-end verification of the native Routine push: "asked" zero-noise contract on agy:
//   - Normal completion without notify_user keeps closing prose in conversation history only (0 Feishu mirrors, 0 NotifyDone pushes).
//   - Calling notify_user delivers the explicit Feishu card and phone push once without mirroring the closing prose.
//   - A TurnError failure is NOT suppressed and still reaches Feishu.
//   - A push: "" (every-run) agy routine still mirrors to Feishu as before.
//   - In a shared leader conversation with an agy push: "asked" patrol, the patrol's normal finish is quiet while a user-initiated turn is not.
func TestAgyRoutinePushAskedZeroNoiseContract(t *testing.T) {
	needsLarkLayer(t)
	newAgyMirrorService := func(t *testing.T, task schedule.Task, sess proto.Session, items ...proto.Item) (*Service, *fakeHub) {
		t.Helper()
		f := newFakeHub().withMachine()
		f.ownModels = true
		f.settings = &Settings{MachineID: "server", Main: "main-1"}
		f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
			return FeishuStatus{
				Ready: true, Enabled: true, Owner: "ou_owner", PairedAt: time.Unix(100, 0),
				Features: FeishuFeatures{Main: true, Cards: true, Pushes: true, Sync: true},
			}, nil
		})
		f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) {
			return map[string]any{"message_id": "om_mirror"}, nil
		})
		f.answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
			return map[string]any{"channels": []any{}}, nil
		})
		f.setSessions("server", sess)
		f.setItems(items...)
		s := newTestService(t, f)
		setTasks(s, task)
		return s, f
	}

	t.Run("normal finish without notify_user produces zero Feishu mirrors", func(t *testing.T) {
		task := schedule.Task{
			ID: "rt_scan", Title: "Hourly scan", Prompt: "Scan sources", Repeat: schedule.RepeatInterval,
			EveryMinutes: 60, Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "agy-own-q",
		}
		sess := proto.Session{
			SessionID: "agy-own-q", Agent: "agy", Assistant: true, Status: proto.StatusDone,
			LastText: "Scan finished; nothing new to report, staying quiet.",
		}
		s, f := newAgyMirrorService(t, task, sess,
			proto.Item{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Scan sources"},
			proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: sess.LastText},
		)

		s.channelTurnEnded(context.Background(), "server", "agy-own-q")
		s.feishuMirror(context.Background(), "server", "agy-own-q")
		if posts := f.appParams(AppFeishu, FeishuPost); len(posts) != 0 {
			t.Fatalf("normal agy push:asked routine mirrored %d Feishu cards, want 0: %+v", len(posts), posts)
		}
		if !s.schedule().QuietTaskOwnFinish(context.Background(), sess) {
			t.Fatal("quietTaskOwnFinish = false for normal agy push:asked routine, want true")
		}
	})

	t.Run("explicit notify_user delivers once and turn-end prose is not mirrored", func(t *testing.T) {
		task := schedule.Task{
			ID: "rt_scan", Title: "Hourly scan", Prompt: "Scan sources", Repeat: schedule.RepeatInterval,
			EveryMinutes: 60, Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "agy-own-q",
		}
		sess := proto.Session{
			SessionID: "agy-own-q", Agent: "agy", Assistant: true, Status: proto.StatusDone,
			LastText: "Notified user about the new item.",
		}
		s, f := newAgyMirrorService(t, task, sess,
			proto.Item{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Scan sources"},
			proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: sess.LastText},
		)

		out, err := runToolOn(s, "server", "agy-own-q", "notify_user", map[string]any{
			"title": "New action item", "body": "One item requires attention.",
		})
		if err != nil {
			t.Fatalf("notify_user failed: %v (out=%q)", err, out)
		}
		waitFor(t, "notify_user Feishu copy", func() bool { return len(f.appParams(AppFeishu, FeishuPost)) == 1 })

		s.channelTurnEnded(context.Background(), "server", "agy-own-q")
		s.feishuMirror(context.Background(), "server", "agy-own-q")
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 {
			t.Fatalf("expected only the 1 explicit notify_user Feishu card, got %d: %+v", len(posts), posts)
		}
		if card, _ := posts[0]["card"].(string); !strings.Contains(card, "New action item") {
			t.Fatalf("Feishu card missing notify_user title: %s", card)
		}
	})

	t.Run("TurnError on agy push:asked routine is still mirrored", func(t *testing.T) {
		task := schedule.Task{
			ID: "rt_scan", Title: "Hourly scan", Prompt: "Scan sources", Repeat: schedule.RepeatInterval,
			EveryMinutes: 60, Enabled: true, Push: schedule.PushAsked, RunMachineID: "server", RunSessionID: "agy-own-q",
		}
		sess := proto.Session{
			SessionID: "agy-own-q", Agent: "agy", Assistant: true, Status: proto.StatusDone,
			LastText: "Partial scan output", TurnError: "authentication failed", TurnErrorKind: proto.TurnErrorUser,
		}
		s, f := newAgyMirrorService(t, task, sess,
			proto.Item{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Scan sources"},
			proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Partial scan output"},
		)
		if s.quietTaskTurn(context.Background(), "server", "agy-own-q") {
			t.Fatal("failed agy push:asked turn must not be marked quiet")
		}

		s.channelTurnEnded(context.Background(), "server", "agy-own-q")
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 {
			t.Fatalf("failed agy push:asked routine posted %d cards, want 1", len(posts))
		}
	})

	t.Run("every-run agy routine still mirrors to Feishu", func(t *testing.T) {
		task := schedule.Task{
			ID: "rt_daily", Title: "Daily briefing", Prompt: "Summarize day", Repeat: schedule.RepeatDaily,
			Time: "09:00", Enabled: true, Push: schedule.PushEvery, RunMachineID: "server", RunSessionID: "agy-daily",
		}
		sess := proto.Session{
			SessionID: "agy-daily", Agent: "agy", Assistant: true, Status: proto.StatusDone,
			LastText: "Morning summary ready.",
		}
		s, f := newAgyMirrorService(t, task, sess,
			proto.Item{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Summarize day"},
			proto.Item{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Morning summary ready."},
		)

		s.channelTurnEnded(context.Background(), "server", "agy-daily")
		posts := f.appParams(AppFeishu, FeishuPost)
		if len(posts) != 1 {
			t.Fatalf("push:every agy routine posted %d cards, want 1", len(posts))
		}
	})

	t.Run("agy leader patrol stays quiet while interactive user turn in same session is not quiet", func(t *testing.T) {
		task := schedule.Task{
			ID: "fu_patrol", Title: "Leader patrol", Prompt: "Check backlog", Repeat: schedule.RepeatInterval,
			EveryMinutes: 30, Enabled: true, MachineID: "server", SessionID: "agy-lead1", Push: schedule.PushAsked,
		}
		sess := proto.Session{
			SessionID: "agy-lead1", Agent: "agy", Assistant: true, Status: proto.StatusDone,
			LastText: "No updates in backlog.", Rev: 3, UpdatedAt: time.Now(),
		}
		s, f := newAgyMirrorService(t, task, sess,
			proto.Item{Role: "user", Kind: proto.KindText, Text: "Check backlog", Source: schedule.TaskMessageSource(task)},
			proto.Item{Role: "assistant", Kind: proto.KindText, Text: "No updates in backlog."},
		)
		if !s.quietTaskTurn(context.Background(), "server", "agy-lead1") {
			t.Fatal("agy patrol turn in leader session should be quiet")
		}
		f.setItems(
			proto.Item{Role: "user", Kind: proto.KindText, Text: "What is the release status?"},
			proto.Item{Role: "assistant", Kind: proto.KindText, Text: "Release is ready."},
		)
		if s.quietTaskTurn(context.Background(), "server", "agy-lead1") {
			t.Fatal("interactive user turn in leader session must not be suppressed")
		}
	})
}
