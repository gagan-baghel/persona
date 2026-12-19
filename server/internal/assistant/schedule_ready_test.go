//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/readiness"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// readyStore is scheduleStore with the readiness record emptied too.
func readyStore(t *testing.T) Store {
	t.Helper()
	st := scheduleStore(t)
	if err := st.PutSetting(context.Background(), readiness.RecordKey, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.PutSetting(context.Background(), readiness.RecordKey, nil) })
	return st
}

// storedWaiting is the readiness record's RoutinesWaiting as Postgres has it.
func storedWaiting(t *testing.T, st Store) *time.Time {
	t.Helper()
	var rec readiness.Record
	if _, err := st.Setting(context.Background(), readiness.RecordKey, &rec); err != nil {
		t.Fatal(err)
	}
	return rec.RoutinesWaiting
}

func notices(t *testing.T, s *Service, conversation string) []string {
	t.Helper()
	items, _, err := s.feed(context.Background(), conversation, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range items {
		if it.Kind == feedNotice {
			var b noticeBody
			if err := json.Unmarshal(it.Body, &b); err != nil {
				t.Fatal(err)
			}
			out = append(out, b.Text)
		}
	}
	return out
}

func lastRunOf(t *testing.T, s *Service, id string) schedule.ScheduleRun {
	t.Helper()
	sc := s.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	defer sc.Mu.Unlock()
	for i := len(sc.Runs) - 1; i >= 0; i-- {
		if sc.Runs[i].RefID == id {
			return sc.Runs[i]
		}
	}
	t.Fatalf("no run of %s in %+v", id, sc.Runs)
	return schedule.ScheduleRun{}
}

// A new hub with no computer yet: the morning briefing that comes due is skipped and recorded in plain words, nothing is pushed or
// sent. Once a computer is set up (here after a restart, the mark kept in Postgres) the next run goes as usual and the
// main conversation gets one line saying so; the runs after that add nothing.
func TestRoutineWaitsUntilTheMainConversationIsReady(t *testing.T) {
	st := readyStore(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	day := func(n int) time.Time { return time.Date(2026, 11, 2+n, 9, 1, 0, 0, loc) } // Monday 09:01, then on
	main := "main-" + randomHex(6)

	f := newFakeHub()
	f.settings = &Settings{Timezone: loc.String(), Main: main}
	s := newServiceOn(t, f, st)
	setTasks(s, schedule.Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Weekdays: []int{1, 2, 3, 4, 5},
		Enabled: true, LastRun: day(0).Add(-72 * time.Hour)})
	for d := range 4 {
		s.schedule().RunDue(ctx, day(d))
		s.schedule().SchedState().Inflight.Wait()
		if p := f.pushed(); len(p) != 0 {
			t.Fatalf("not-ready skip %d pushes nothing: %+v", d+1, p)
		}
		if r := lastRunOf(t, s, "morning"); !r.NotReady || r.StreakTold {
			t.Fatalf("not-ready skip %d is marked without telling a streak: %+v", d+1, r)
		}
	}
	if r := lastRunOf(t, s, "morning"); r.Status != schedule.RunSkipped || r.Error != "还没接好电脑或模型，这次跳过" {
		t.Fatalf("with no computer the run is skipped: %+v", r)
	}
	if tk, _ := taskByID(s, "morning"); tk.LastStatus != schedule.RunSkipped || !tk.Enabled {
		t.Fatalf("the task stays on, its last run skipped: %+v", tk)
	}
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("a skip pushes nothing: %+v", p)
	}
	if len(f.sends) != 0 || storedWaiting(t, st) == nil {
		t.Fatalf("nothing sent (%v), the wait is marked in Postgres", f.sends)
	}
	if n := notices(t, s, main); len(n) != 0 {
		t.Fatalf("no notice while waiting: %v", n)
	}

	// The computer is set up; the hub restarts.
	f2 := readyHub()
	f2.settings = f.settings
	s2 := newServiceOn(t, f2, st)
	if r := lastRunOf(t, s2, "morning"); !r.NotReady {
		t.Fatalf("the not-ready marker survives a restart: %+v", r)
	}
	s2.schedule().RunDue(ctx, day(4))
	s2.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s2, "morning"); r.Status != schedule.RunOK || r.SessionID == "" || r.NotReady {
		t.Fatalf("ready, the run goes: %+v", r)
	}
	if len(f2.sends) != 1 {
		t.Fatalf("sent %v", f2.sends)
	}
	if n := notices(t, s2, main); len(n) != 1 || n[0] != "电脑和模型接好了，定时任务恢复运行，这次是「早报」" {
		t.Fatalf("one line in the main conversation: %v", n)
	}
	if storedWaiting(t, st) != nil {
		t.Fatal("the mark is cleared")
	}
	s2.schedule().RunDue(ctx, day(7))
	s2.schedule().SchedState().Inflight.Wait()
	if n := notices(t, s2, main); len(n) != 1 || len(f2.sends) != 2 {
		t.Fatalf("the next run says nothing again: %v, sent %d", n, len(f2.sends))
	}
	if p := f2.pushed(); slices.ContainsFunc(p, func(n Notification) bool { return n.Title == "定时任务失败：早报" }) {
		t.Fatalf("pushed %+v", p)
	}
}

// A hub that works sees no change: the run goes, no notice, the readiness record is not marked; and nothing spent
// tokens to find out (no launcher check).
func TestRoutineOnAWorkingSetupRunsAsBefore(t *testing.T) {
	st := readyStore(t)
	ctx := context.Background()
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := time.Date(2026, 11, 2, 9, 1, 0, 0, loc)
	main := "main-" + randomHex(6)
	f := readyHub()
	f.settings = &Settings{Timezone: loc.String(), Main: main}
	s := newServiceOn(t, f, st)
	setTasks(s, schedule.Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: at.Add(-24 * time.Hour)})
	s.schedule().RunDue(ctx, at)
	s.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s, "morning"); r.Status != schedule.RunOK || len(f.sends) != 1 {
		t.Fatalf("run %+v, sent %v", r, f.sends)
	}
	if n := notices(t, s, main); len(n) != 0 || storedWaiting(t, st) != nil {
		t.Fatalf("notices %v", n)
	}
	if len(f.checked) != 0 {
		t.Fatalf("spent tokens: %v", f.checked)
	}
}

// Setup problems and temporary offline states stay quiet across repeated skips and a hub restart.
func TestRoutineNotReadySkipsNeverPush(t *testing.T) {
	for _, scenario := range []string{"signed_out", "invalid_key", "offline"} {
		t.Run(scenario, func(t *testing.T) {
			st := readyStore(t)
			ctx := context.Background()
			f := readyHub()
			f.settings = &Settings{Timezone: "UTC", Main: "main-" + randomHex(6)}
			if scenario == "signed_out" {
				f.auth = map[string]proto.ClaudeAuthStatus{"server/claude": {State: proto.ClaudeNotLoggedIn, AuthMethod: "none"}}
			}
			if scenario == "offline" {
				f.devices = []Device{{ID: "server", Name: "Computer"}}
			}
			s := newServiceOn(t, f, st)
			if scenario == "invalid_key" {
				f.checks = map[string]proto.LauncherCheck{"server/claude": {Error: "Invalid API key"}}
				if r := getReadiness(t, s, "probe=1", "en"); readinessStep(t, r, readiness.StepModel).Code != proto.TurnErrorAuthFailed {
					t.Fatalf("expected a cached authentication failure: %+v", r)
				}
			}
			checks := len(f.checked)
			at := time.Date(2026, 11, 2, 9, 1, 0, 0, time.UTC)
			setTasks(s, schedule.Task{ID: "morning", Title: "Morning brief", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true,
				LastRun: at.Add(-24 * time.Hour)})
			for d := range 4 {
				s.schedule().RunDue(ctx, at.AddDate(0, 0, d))
				s.schedule().SchedState().Inflight.Wait()
				if r := lastRunOf(t, s, "morning"); r.Status != schedule.RunSkipped || !r.NotReady || r.StreakTold ||
					r.Error != i18n.T(s.lang(ctx), "assistant-schedule.not_ready_skipped") {
					t.Fatalf("not-ready skip %d: %+v", d+1, r)
				}
				if len(f.sends) != 0 || len(f.pushed()) != 0 || len(f.checked) != checks {
					t.Fatalf("skip %d sent, pushed or probed: sends %v, pushes %v, checks %v", d+1, f.sends, f.pushed(), f.checked)
				}
				if d == 1 {
					s = newServiceOn(t, f, st)
					if r := lastRunOf(t, s, "morning"); !r.NotReady {
						t.Fatalf("not-ready marker lost after restart: %+v", r)
					}
				}
			}
			if waiting := storedWaiting(t, st) != nil; waiting != (scenario != "offline") {
				t.Fatalf("setup problems mark a wait, temporary offline does not: waiting %v", waiting)
			}
			if n := notices(t, s, f.settings.Main); len(n) != 0 {
				t.Fatalf("no ready notice while blocked: %v", n)
			}
		})
	}
}

// Only what the run needs counts: with the assistant's computer asleep, a follow-up into a conversation on another
// computer still goes, while a task that starts its own conversation waits. "Run now" is never held back.
func TestRoutineWaitsOnlyForWhatItNeeds(t *testing.T) {
	f := newFakeHub().withMachine()
	f.sessions["laptop"] = []proto.Session{{SessionID: "c1"}}
	f.known["c1"] = true // the listed source conversation has a resumable transcript
	f.devices = []Device{{ID: "server", Name: "server"}, {ID: "laptop", Name: "laptop", Online: true, Reachable: true}}
	f.settings = &Settings{Timezone: "UTC"}
	s := newStorelessService(t, f)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 1, 0, 0, time.UTC)
	setTasks(s,
		schedule.Task{ID: "fu", Title: "跟进", Prompt: "y", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: at.Add(-30 * time.Second), Enabled: true, MachineID: "laptop", SessionID: "c1"},
		schedule.Task{ID: "own", Title: "巡检", Prompt: "w", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: at.Add(-30 * time.Second), Enabled: true})
	s.schedule().RunDue(ctx, at)
	s.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s, "fu"); r.Status != schedule.RunOK || r.SessionID != "c1" {
		t.Fatalf("the follow-up on the other computer goes: %+v", r)
	}
	if r := lastRunOf(t, s, "own"); r.Status != schedule.RunSkipped || r.Error != "还没接好电脑或模型，这次跳过" {
		t.Fatalf("the task's own conversation waits for the assistant's computer: %+v", r)
	}
	if s.readiness().RecordNow(ctx).RoutinesWaiting != nil {
		t.Fatal("a computer that is only asleep marks no wait: its waking is not news")
	}
	own, _ := taskByID(s, "own")
	if _, err := s.schedule().RunTask(own, at, at, true, false); err == nil || lastRunOf(t, s, "own").Status != schedule.RunFailed || len(f.sends) != 1 {
		t.Fatalf("Run now reports the offline computer without sending: %v %+v", err, lastRunOf(t, s, "own"))
	}
}

// A one-off (a reminder, a follow-up the assistant set for itself) is turned off once due: skipped it would be lost.
// It goes as before even while Claude Code is signed out, and its failure is pushed; no wait is marked.
func TestOneOffIsNotHeldBack(t *testing.T) {
	st := readyStore(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 15, 0, 30, 0, time.UTC)
	f := readyHub()
	f.settings = &Settings{Timezone: "UTC", Main: "main-" + randomHex(6)}
	f.auth = map[string]proto.ClaudeAuthStatus{"server/claude": {State: proto.ClaudeNotLoggedIn, AuthMethod: "none"}}
	s := newServiceOn(t, f, st)
	if r := s.readiness().Assess(ctx, false, readiness.WaitGet); r.Mode == readiness.ReadinessFull {
		t.Fatalf("signed out is not ready: %+v", r)
	}
	setTasks(s, schedule.Task{ID: "fu_meet", Title: "提醒开会", Prompt: "提醒我开会", Repeat: schedule.RepeatOnce, At: at.Add(-30 * time.Second), Enabled: true})
	s.schedule().RunDue(ctx, at)
	s.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s, "fu_meet"); r.Status == schedule.RunSkipped || len(f.sends) != 1 {
		t.Fatalf("the one-off is sent: %+v, sent %v", r, f.sends)
	}
	if storedWaiting(t, st) != nil {
		t.Fatal("a one-off marks no wait")
	}
}

// A routine on the main launcher waits while the main conversation's last turn said not logged in; once the
// launcher's health check (newer) answers, the next run goes: a skip adds no evidence of its own, so it must not
// stay gated on the old error.
func TestRoutineGoesOnceANewerHealthCheckAnswers(t *testing.T) {
	f, s, _ := readyMachine(t, proto.Session{SessionID: "m1", State: proto.StateIdle, TurnError: "Not logged in · Please run /login",
		UpdatedAt: time.Now().Add(-time.Hour)})
	f.auth = map[string]proto.ClaudeAuthStatus{"server/claude": {State: proto.ClaudeLoggedIn, AuthMethod: "api_key"}}
	ctx := context.Background()
	at := time.Date(2026, 11, 2, 9, 1, 0, 0, s.location(ctx))
	setTasks(s, schedule.Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, LastRun: at.Add(-24 * time.Hour)})
	s.schedule().RunDue(ctx, at)
	s.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s, "morning"); r.Status != schedule.RunSkipped || r.Error != "还没接好电脑或模型，这次跳过" || len(f.sends) != 0 {
		t.Fatalf("the old not-logged-in turn holds it: %+v", r)
	}
	s.models().RecordHealth(ctx, "server", s.launcherNow(ctx), models.HealthResult{Ok: true, Model: "m", Source: "check"})
	s.schedule().RunDue(ctx, at.Add(24*time.Hour))
	s.schedule().SchedState().Inflight.Wait()
	if r := lastRunOf(t, s, "morning"); r.Status != schedule.RunOK || len(f.sends) != 1 {
		t.Fatalf("the newer health check lets it go: %+v, sent %v", r, f.sends)
	}
}

// The main conversation keeps a pick on another launcher than Main chat's, and its turn there failed: readiness judges
// that launcher, the one its next turn runs (readinessTurnLauncher), and the chat waits for another model. A routine
// on Main chat's launcher does not wait on that launcher's failure, as a task on a launcher of its own does not; one
// on the pick's launcher does.
func TestRoutineOnMainChatsLauncherDoesNotWaitOnThePicksFailure(t *testing.T) {
	_, s, _ := readyMachine(t, proto.Session{SessionID: "m1", Assistant: true, Launcher: "gw", Model: "vendor/m2", State: proto.StateIdle,
		LastText: routeText, UpdatedAt: time.Now().Add(-time.Minute)})
	ctx := context.Background()
	putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}})
	setModel(t, s, "assistant", ModelBinding{Provider: "launcher.claude", Model: "model-a"})
	morning := schedule.Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true}
	gwJob := schedule.Task{ID: "gwjob", Title: "巡检", Prompt: "y", Repeat: schedule.RepeatDaily, Time: "10:00", Enabled: true}
	setTasks(s, morning, gwJob)
	setModel(t, s, "task.gwjob", ModelBinding{Provider: "launcher.gw", Model: "vendor/m2"})
	if err := s.models().SetModelPick(ctx, "m1", &models.ModelPick{MachineID: "server", Launcher: "gw", Model: "vendor/m2", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r := s.readiness().Assess(ctx, false, readiness.WaitGet)
	if m := readinessStep(t, r, readiness.StepModel); r.Mode != readiness.ReadinessSetup || m.Code != proto.TurnErrorModelRoute || m.Launcher != "gw" || r.Launcher != "claude" {
		t.Fatalf("the pick's failed turn: %s %s %+v", r.Mode, r.Launcher, m)
	}
	if ok, st := s.readyFor(ctx, morning, r); !ok {
		t.Fatalf("a routine on Main chat's launcher waits on the pick's failure: %+v", st)
	}
	if ok, st := s.readyFor(ctx, gwJob, r); ok || st.ID != readiness.StepModel {
		t.Fatalf("a routine on the pick's launcher goes: %+v", st)
	}
}
