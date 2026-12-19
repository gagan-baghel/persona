//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Not-ready skips are neutral even between genuine failures, and the distinction survives storage in any locale.
// With no main conversation configured, the streak still reaches the owner as a push.
func TestNotReadySkipsNeitherCountNorEndAStreak(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			st := scheduleStore(t)
			f := newFakeHub()
			f.hello.Locale = string(lang)
			s := newServiceOn(t, f, st)
			setTasks(s, schedule.Task{ID: "p", Title: "Patrol", Repeat: schedule.RepeatDaily, Time: "02:00", Enabled: true})
			outcome(s, "p", schedule.RunFailed, "API Error: 503")
			outcome(s, "p", schedule.RunSkipped, "missed")
			for _, why := range []error{errNotReady, fmt.Errorf("readiness: %w", errNotReady), errNotReady, errNotReady} {
				if err := s.schedule().SkipRun(schedule.ScheduleRun{Kind: "routine", RefID: "p"}, why); !errors.Is(err, errNotReady) {
					t.Fatal(err)
				}
				if p := f.pushed(); len(p) != 0 {
					t.Fatalf("not-ready skips must not turn two failures into a streak notification: %+v", p)
				}
			}
			s = newServiceOn(t, f, st)
			sc := s.schedule().LoadSchedule(context.Background())
			sc.Mu.Lock()
			n, _, told, in := schedule.RunStreak(sc.Runs, "p", sc.Runs[len(sc.Runs)-1].ID)
			sc.Mu.Unlock()
			if n != 2 || told || in {
				t.Fatalf("after restart only two real failures count: n=%d told=%v in=%v", n, told, in)
			}
			_ = s.schedule().SkipRun(schedule.ScheduleRun{Kind: "routine", RefID: "p"}, schedule.ErrTaskBusy)
			if r := lastRunOf(t, s, "p"); r.NotReady || !r.StreakTold {
				t.Fatalf("an ordinary skip still completes the streak: %+v", r)
			}
			if p := f.pushed(); len(p) != 1 || p[0].Title != i18n.T(lang, "assistant-schedule.streak", i18n.Args{"name": "Patrol", "count": 3}) {
				t.Fatalf("three genuine failures are still told once: %+v", p)
			}
		})
	}
}

// scheduleStore hands each test a database without the settings an earlier test in the process saved: a main
// conversation left behind sent TestNotReadySkipsNeitherCountNorEndAStreak's streak to the relay instead of the push
// it checks, whenever schedule_ready_test.go ran first (#15278).
func TestScheduleStoreForgetsEarlierSettings(t *testing.T) {
	first := scheduleStore(t)
	f := newFakeHub()
	f.settings = &Settings{Timezone: "UTC", Main: "main-left-behind"}
	newServiceOn(t, f, first)
	s := newServiceOn(t, newFakeHub(), scheduleStore(t))
	if got := s.settings(context.Background()).Main; got != "" {
		t.Fatalf("a fresh schedule store kept an earlier test's main conversation %q", got)
	}
}

// outcome records one run of task ref as it ends (recordRun is where the history and the streak are kept).
func outcome(h *Service, ref, status, why string) {
	h.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: ref, Title: ref, Status: status, Error: why})
}

// Ordinary streak notices follow the scheduled failure route: the originating supervisor, leader, or main
// conversation hears them without an owner push or card-ledger entry. The run history still tells one streak once,
// ends it on success, and lets a later streak report again.
func TestScheduleStreakRoutesToSupervisorLeaderOrMain(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	tasks := []struct {
		task schedule.Task
		to   string
	}{
		{schedule.Task{ID: "rt_supervised", Title: "Supervised patrol", Repeat: schedule.RepeatDaily, Enabled: true, MachineID: "mac", SessionID: "worker-1"}, "lead1"},
		{schedule.Task{ID: "rt_leader", Title: "Leader patrol", Repeat: schedule.RepeatDaily, Enabled: true, MachineID: "server", SessionID: "lead1"}, "lead1"},
		{schedule.Task{ID: "rt_main", Title: "Main patrol", Repeat: schedule.RepeatDaily, Enabled: true}, "conv1"},
	}
	all := make([]schedule.Task, 0, len(tasks))
	for _, tc := range tasks {
		all = append(all, tc.task)
	}
	setTasks(e.s, all...)
	for _, tc := range tasks {
		for range schedule.StreakLimit {
			outcome(e.s, tc.task.ID, schedule.RunFailed, "dispatch timeout")
		}
		if !hasRelayFrom(e.s, tc.to, cardScheduleStreak, "task="+tc.task.ID+" ") {
			t.Fatalf("%s did not reach %s: %+v", tc.task.ID, tc.to, laterFor(e.s, tc.to))
		}
		if r := lastRunOf(t, e.s, tc.task.ID); !r.StreakTold {
			t.Fatalf("%s did not retain StreakTold in its run history: %+v", tc.task.ID, r)
		}
	}

	// A fourth failure in the same streak adds no notice. After a success, a new streak reports once more.
	outcome(e.s, "rt_supervised", schedule.RunFailed, "still failing")
	count := func() int {
		n := 0
		for _, m := range laterFor(e.s, "lead1") {
			if m.From == cardScheduleStreak && strings.Contains(m.Text, "task=rt_supervised ") {
				n++
			}
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("one consecutive-failure streak produced %d notices, want 1", n)
	}
	outcome(e.s, "rt_supervised", schedule.RunOK, "")
	for range schedule.StreakLimit {
		outcome(e.s, "rt_supervised", schedule.RunFailed, "renewed failure")
	}
	if n := count(); n != 2 {
		t.Fatalf("a new streak after recovery produced %d total notices, want 2", n)
	}
	if r := lastRunOf(t, e.s, "rt_supervised"); !r.StreakTold {
		t.Fatalf("the new streak did not retain StreakTold: %+v", r)
	}
	if p := e.f.pushed(); len(p) != 0 {
		t.Fatalf("ordinary schedule streaks still pushed to the owner: %+v", p)
	}
	if c := cardsToday(t, e.s)[cardScheduleStreak]; c.N != 0 {
		t.Fatalf("schedule_streak ledger = %+v, want 0", c)
	}
}

// An owner-subscribed briefing retains its existing owner-push fallback even when a main conversation exists.
func TestScheduleStreakOwnerBriefingFallbackStillPushes(t *testing.T) {
	for _, briefing := range []struct {
		name   string
		facts  bool
		report bool
	}{{"facts", true, false}, {"report", false, true}} {
		t.Run(briefing.name, func(t *testing.T) {
			s, f := newQuietService(t)
			setTasks(s, schedule.Task{ID: "rt_brief", Title: "Morning briefing", Repeat: schedule.RepeatDaily, Enabled: true,
				Facts: briefing.facts, Report: briefing.report})
			for range schedule.StreakLimit {
				outcome(s, "rt_brief", schedule.RunFailed, "machine offline")
			}
			if p := f.pushed(); len(p) != 1 || !strings.Contains(p[0].Body, "machine offline") {
				t.Fatalf("owner-subscribed briefing streak did not retain its fallback push: %+v", p)
			}
			if hasRelayFrom(s, "conv1", cardScheduleStreak, "task=rt_brief ") {
				t.Fatal("owner-subscribed briefing streak was rerouted to main")
			}
		})
	}
}

// In a muted conversation the streak notice stays quiet like the conversation's other pushes, but the run's own
// "Scheduled task failed" still goes out, as it did before the streak notice (#4785): it is not left out for a notice that
// was never sent.
func TestAFailureInAMutedConversationIsStillPushed(t *testing.T) {
	n := newFakeHub().withMachine()
	h := newStorelessService(t, n)
	h.runRetry = time.Hour // the retry: not within this test (nothing here would end its turn; its watcher would poll on)
	h.schedule().SetTurnPoll(20 * time.Millisecond)
	h.fleet.mutes = &Pins{Spaces: []string{}, Sessions: []string{"server/s1"}}
	n.items = []proto.Item{{Role: "assistant", Kind: "text", Text: "API Error: 503 upstream attempt budget is exhausted"}}
	setTasks(h, schedule.Task{ID: "p", Title: "值守", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30, At: time.Now().Add(-time.Minute),
		Enabled: true, MachineID: "server", CreatedBy: "assistant"})
	for i := 0; i < schedule.StreakLimit-1; i++ {
		h.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: "p", Title: "值守", Status: schedule.RunFailed, Error: "API Error: 503",
			MachineID: "server", SessionID: "s1"})
	}

	n.setSessions("server", proto.Session{SessionID: "s1", Status: proto.StatusWorking, State: proto.StateWorking, Assistant: true,
		Cwd: "/home/me/.persona/assistant"})
	from := n.callCount()
	if _, err := runNow(t, h, "p"); err != nil {
		t.Fatal(err)
	}
	// The turn ends after the first poll saw it working.
	waitFor(t, "the watcher to read the turn working", func() bool { return n.watcherReadAfter(from, "s1") != "" })
	n.mu.Lock()
	for i := range n.sessions["server"] {
		n.sessions["server"][i].Status, n.sessions["server"][i].State = proto.StatusOffline, proto.StateIdle
	}
	n.mu.Unlock()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if slices.ContainsFunc(n.pushed(), func(p Notification) bool { return p.Title == "定时任务失败：值守" }) {
			if p := n.pushed(); slices.ContainsFunc(p, func(p Notification) bool { return strings.Contains(p.Title, "没跑成") }) {
				t.Fatalf("the streak notice stays quiet in a muted conversation: %+v", p)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the third failure in a row was not pushed at all: %+v", n.pushed())
}
