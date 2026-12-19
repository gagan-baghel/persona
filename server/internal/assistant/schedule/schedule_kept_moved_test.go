package schedule

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// A run rescheduling its one-off task more than 7 days out keeps it a one-off: promoted into an interval it would be
// one the app refuses to save again.
func TestScheduleOwnKeepsLongRelativeAOneOff(t *testing.T) {
	f := newFakeHubST()
	f.settings = &settingsL4{Timezone: "Asia/Shanghai"}
	h := newStorelessSK(t, f)
	prompt := "Check the renewal, then use schedule_followup (at=30d, the same prompt) to schedule the next one."
	setTasks(h, Task{ID: "fu_1", Title: "Renewal", Prompt: prompt, Repeat: RepeatOnce, At: time.Now().Add(-time.Minute),
		LastRun: time.Now(), MachineID: "server"})
	h.RecordRun(ScheduleRun{Kind: "followup", RefID: "fu_1", Status: RunOK, MachineID: "server", SessionID: "run-1"})

	args, _ := json.Marshal(map[string]any{"at": "30d", "prompt": prompt, "title": "Renewal"})
	out, err := h.ToolScheduleFollowup(context.Background(), "server", "run-1", args)
	if err != nil || !strings.Contains(out, "Rescheduled fu_1") {
		t.Fatalf("rescheduled: %q, %v", out, err)
	}
	tasks := h.TasksView(context.Background(), nil)
	if len(tasks) != 1 || tasks[0].ID != "fu_1" || tasks[0].Repeat != RepeatOnce || tasks[0].EveryMinutes != 0 || !tasks[0].Enabled ||
		time.Until(tasks[0].At) < 29*24*time.Hour {
		t.Fatalf("the same one-off, 30 days out: %+v", tasks)
	}
	if err := CheckTask(&tasks[0], time.Now()); err != nil {
		t.Fatalf("the app can save it again: %v", err)
	}
}

func TestTaskRoutes(t *testing.T) {
	f := newFakeHubST().withMachine()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude-fast"}}}
	h := newTestServiceSK(t, f)
	setTasks(h, Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true},
		Task{ID: "fu_1", Title: "巡检", Prompt: "y", Repeat: RepeatInterval, EveryMinutes: 30, At: time.Now().Add(time.Minute), Enabled: true,
			MachineID: "server"})
	mux := serveST(h) // the routes the hub relays
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	rec := do("GET", "/api/v1/assistant/tasks", "")
	if !strings.Contains(rec.Body.String(), `"repeat":"interval"`) || !strings.Contains(rec.Body.String(), `"next_run"`) {
		t.Fatalf("list: %s", rec.Body)
	}
	rec = do("PUT", "/api/v1/assistant/tasks/fu_1", `{"title":"巡检","prompt":"y","repeat":"interval","every_minutes":30,"enabled":true,"permission_mode":"acceptEdits","effort":"low","launcher":"claude-fast"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"permission_mode":"acceptEdits"`) {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	if rec = do("PUT", "/api/v1/assistant/tasks/fu_1", `{"title":"巡检","prompt":"y","repeat":"interval","every_minutes":30,"permission_mode":"yolo"}`); rec.Code != 400 {
		t.Fatalf("an unknown mode is refused: %d", rec.Code)
	}
	rec = do("POST", "/api/v1/assistant/tasks", `{"title":"喝水","prompt":"提醒我喝水","repeat":"once","at":"2099-01-01T09:00:00Z","enabled":true,"session_id":"s9"}`)
	var created struct{ Task Task }
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if rec.Code != 200 || created.Task.ID == "" || created.Task.SessionID != "" || created.Task.MachineID == "" && h.host.Hello(context.Background()).Assistant.MachineID != "" {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	// Builds from before keep working: routines are the daily tasks, follow-ups the rest.
	rec = do("GET", "/api/v1/assistant/routines", "")
	if strings.Contains(rec.Body.String(), "fu_1") || !strings.Contains(rec.Body.String(), "morning") {
		t.Fatalf("routines: %s", rec.Body)
	}
	rec = do("GET", "/api/v1/assistant/followups", "")
	if !strings.Contains(rec.Body.String(), "fu_1") || !strings.Contains(rec.Body.String(), created.Task.ID) || strings.Contains(rec.Body.String(), "morning") {
		t.Fatalf("follow-ups: %s", rec.Body)
	}
	rec = do("PUT", "/api/v1/assistant/routines", `{"routines":[{"id":"morning","title":"早报","prompt":"x2","time":"08:30","enabled":true}]}`)
	if rec.Code != 200 {
		t.Fatalf("put routines: %d %s", rec.Code, rec.Body)
	}
	if n := len(h.TasksView(context.Background(), nil)); n != 3 {
		t.Fatalf("saving the routines leaves the other tasks alone, have %d", n)
	}
	if p, _ := taskByID(h, "fu_1"); p.PermissionMode != "acceptEdits" {
		t.Fatal("and their settings")
	}
	if rec = do("DELETE", "/api/v1/assistant/followups/fu_1", ""); rec.Code != 200 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec = do("DELETE", "/api/v1/assistant/tasks/fu_1", ""); rec.Code != 404 {
		t.Fatalf("delete twice: %d", rec.Code)
	}
}

// The first hub with one task list moves the routines and follow-ups over: ids, times and last runs kept, the
// follow-up still runs once, the old list is emptied, and a second boot doesn't move anything again.
func TestTasksMovedFromTheOldLists(t *testing.T) {
	store := scheduleStore(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	due := time.Now().Add(-time.Minute).Truncate(time.Second)
	// The morning briefing twelve hours from now, never a fixed 09:00: with no last run a daily routine catches up the last couple of
	// minutes, so a run just after 09:00 Shanghai time ran it too and saw two runs (#664).
	morning := time.Now().In(loc).Add(12 * time.Hour).Format("15:04")
	if err := store.PutSetting(ctx, RoutinesKey, []Routine{{ID: "morning", Title: "早报", Prompt: "x", Time: morning, Enabled: true,
		LastStatus: RunOK}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, FollowupsKey, []Followup{{ID: "fu_p", At: due, Title: "30 分钟巡检",
		Prompt: "⏰ 30 分钟巡检（你之前安排的跟进）\n\n巡检", MachineID: "server"}}); err != nil {
		t.Fatal(err)
	}
	boot := func() *Component {
		f := newFakeHubST()
		f.settings = &settingsL4{Timezone: loc.String()}
		return newServiceOnSK(t, f, store)
	}
	h1 := boot()
	tasks := h1.TasksView(ctx, nil)
	if len(tasks) != 2 || tasks[0].ID != "morning" || tasks[0].Repeat != RepeatDaily || tasks[0].LastStatus != RunOK ||
		tasks[1].ID != "fu_p" || tasks[1].Repeat != RepeatOnce || !tasks[1].At.Equal(due) || tasks[1].Prompt != "巡检" || !tasks[1].Enabled {
		t.Fatalf("moved: %+v", tasks)
	}
	var old []Followup
	if _, err := store.Setting(ctx, FollowupsKey, &old); err != nil || len(old) != 0 {
		t.Fatalf("the old follow-ups are emptied: %+v, %v", old, err)
	}
	h1.RunDue(ctx, time.Now())
	waitRuns(t, h1, 1)

	h2 := boot()
	h2.RunDue(ctx, time.Now())
	if runs := h2.LoadSchedule(ctx).Runs; len(runs) != 1 || runs[0].RefID != "fu_p" {
		t.Fatalf("after a restart the patrol doesn't run again: %+v", runs)
	}
	if n := len(h2.TasksView(ctx, nil)); n != 1 {
		t.Fatalf("nothing moved twice, the one-off that ran is hidden: %d", n)
	}
}

// With nothing stored yet (a new hub), the defaults are the schedule and saving them is fine.
func TestScheduleDefaultsWhenNothingStored(t *testing.T) {
	ctx := context.Background()
	h := newServiceOnSK(t, newFakeHubST(), &flakyScheduleStore{data: map[string][]byte{}})
	if err := h.ScheduleReadable(ctx); err != nil {
		t.Fatal(err)
	}
	if tasks := h.TasksView(ctx, nil); len(tasks) != len(DefaultRoutines("")) {
		t.Fatalf("defaults: %+v", tasks)
	}
}

func TestUntilDoesNotStopAOneOff(t *testing.T) {
	h, _ := untilServiceSK(t)
	h.host.(*hostST).f.runRetry = time.Hour // the failed start's retry is not this test
	now := time.Now()
	at := now.Add(-time.Minute)
	setTasks(h, Task{ID: "f", Title: "提醒", Prompt: "y", Repeat: RepeatOnce, At: at,
		Until: now.Add(-time.Hour).UTC(), Enabled: true})

	h.RunDue(context.Background(), now)
	h.SchedState().Inflight.Wait()

	got, _ := taskByID(h, "f")
	reason := i18n.T(i18n.Default, "assistant-schedule.until")
	if got.Enabled || got.LastError == reason || got.LastStatus == RunSkipped || !got.At.Equal(at) {
		t.Fatalf("a one-off with an end time still runs, and is turned off because it ran: %+v", got)
	}
	runs := scheduleRuns(h)
	if len(runs) == 0 {
		t.Fatal("the one-off was not started")
	}
	for _, r := range runs {
		if r.Error == reason {
			t.Fatalf("expiry reason on a one-off: %+v", r)
		}
	}
}
