//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/i18n"
)

func failureNoticeTask() schedule.Task {
	return schedule.Task{ID: "p", Title: "Patrol", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true, MachineID: "server"}
}

func failureNoticeRun(at time.Time, text string) schedule.ScheduleRun {
	return schedule.ScheduleRun{ID: "run_" + randomHex(6), RefID: "p", Title: "Patrol", Status: schedule.RunFailed, Error: text, At: at, Of: at}
}

func successNoticeRun(at time.Time) schedule.ScheduleRun {
	return schedule.ScheduleRun{ID: "run_" + randomHex(6), RefID: "p", Title: "Patrol", Status: schedule.RunOK, At: at, Of: at}
}

func TestFailureAndRecoveryNoticesUseTheTaskOriginSession(t *testing.T) {
	s, _ := newQuietService(t)
	setSettings(t, s, func(v *Settings) { v.Leaders = []string{"lead-origin"} })
	ctx := context.Background()
	now := time.Now().UTC()
	task := failureNoticeTask()
	task.SessionID = "lead-origin"
	run := failureNoticeRun(now, "API Error: 503")
	run.SessionID = "task-own"
	s.schedule().SettleFailureNoticeFailure(ctx, task, run, run.Error, false)
	if !hasRelayFrom(s, "lead-origin", cardScheduleFailed, "Patrol") {
		t.Fatalf("the failure did not return to the task origin: lead=%+v main=%+v",
			laterFor(s, "lead-origin"), laterFor(s, "conv1"))
	}
	if hasRelayFrom(s, "conv1", cardScheduleFailed, "Patrol") {
		t.Fatalf("the failure was routed by the run's own conversation: %+v", laterFor(s, "conv1"))
	}

	success := successNoticeRun(now.Add(time.Minute))
	success.SessionID = "task-own"
	s.schedule().SettleFailureNoticeSuccess(ctx, task, success)
	if !hasRelayFrom(s, "lead-origin", cardScheduleRecovered, "Patrol") {
		t.Fatalf("the recovery did not return to the task origin: lead=%+v main=%+v",
			laterFor(s, "lead-origin"), laterFor(s, "conv1"))
	}
	if hasRelayFrom(s, "conv1", cardScheduleRecovered, "Patrol") {
		t.Fatalf("the recovery was routed by the run's own conversation: %+v", laterFor(s, "conv1"))
	}
}

func TestFailureAndRecoveryNoticesUseTheTaskOriginMachine(t *testing.T) {
	s, _ := newQuietService(t)
	putTodo(s, Todo{
		ID: "todo-origin", Title: "Patrol", Origin: "origin-session",
		Agents:      []TodoAgent{{MachineID: "source-box", SessionID: "origin-session"}},
		Supervision: &Supervision{Supervisor: "supervisor"},
	})
	ctx := context.Background()
	now := time.Now().UTC()
	task := failureNoticeTask()
	task.MachineID, task.SessionID = "source-box", "origin-session"
	run := failureNoticeRun(now, "API Error: 503")
	run.MachineID, run.SessionID = "run-box", "run-session"
	s.schedule().SettleFailureNoticeFailure(ctx, task, run, run.Error, false)
	if !hasRelayFrom(s, "supervisor", cardScheduleFailed, "Patrol") {
		t.Fatalf("the failure used the run machine instead of the origin machine: supervisor=%+v main=%+v",
			laterFor(s, "supervisor"), laterFor(s, "conv1"))
	}
	if hasRelayFrom(s, "conv1", cardScheduleFailed, "Patrol") {
		t.Fatalf("the failure fell back to main: %+v", laterFor(s, "conv1"))
	}

	success := successNoticeRun(now.Add(time.Minute))
	success.MachineID, success.SessionID = "run-box", "run-session"
	s.schedule().SettleFailureNoticeSuccess(ctx, task, success)
	if !hasRelayFrom(s, "supervisor", cardScheduleRecovered, "Patrol") {
		t.Fatalf("the recovery used the run machine instead of the origin machine: supervisor=%+v main=%+v",
			laterFor(s, "supervisor"), laterFor(s, "conv1"))
	}
	if hasRelayFrom(s, "conv1", cardScheduleRecovered, "Patrol") {
		t.Fatalf("the recovery fell back to main: %+v", laterFor(s, "conv1"))
	}
}

func TestScheduleFailurePushRedactsTaskName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		facts bool
		src   string
	}{
		{name: "owner failure", src: cardScheduleFailed},
		{name: "default push", facts: true, src: cardBriefFallback},
		{name: "recovery", src: cardScheduleRecovered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.setLocale(string(i18n.En))
			s := newStorelessService(t, f)
			setSettings(t, s, func(v *Settings) { v.Main = "" })
			task := schedule.Task{ID: "p", Title: "private diagnosis", Prompt: "go", Repeat: schedule.RepeatInterval,
				EveryMinutes: 30, Enabled: true, Facts: tc.facts, Space: "unknown-sensitive"}
			run := schedule.ScheduleRun{ID: "run", RefID: "p", Title: task.Title, Status: schedule.RunFailed,
				SessionID: "run-session", MachineID: "server"}
			if tc.src == cardScheduleRecovered {
				s.schedule().DeliverScheduleFailure(t.Context(), task, run, nil, "raw title", "body", tc.src)
			} else {
				s.schedule().NotifyScheduleFailed(t.Context(), task, run, nil, "body")
			}
			p := f.pushed()
			if len(p) != 1 {
				t.Fatalf("push count = %d: %+v", len(p), p)
			}
			if strings.Contains(p[0].Title, task.Title) {
				t.Fatalf("the push title leaked the task name: %q", p[0].Title)
			}
			safeName := i18n.T(i18n.En, "assistant-health.sensitive_notice_title")
			want := i18n.T(i18n.En, "assistant-schedule.run_failed", i18n.Args{"name": safeName})
			if tc.src == cardScheduleRecovered {
				want = i18n.T(i18n.En, "assistant-schedule.run_recovered", i18n.Args{"name": safeName})
			}
			if p[0].Title != want {
				t.Fatalf("push title = %q, want %q", p[0].Title, want)
			}
		})
	}
}

func TestRunTaskFailureNoticeKeepsOriginAcrossDispatchMutations(t *testing.T) {
	for _, tc := range []struct {
		name  string
		task  schedule.Task
		extra []schedule.Task
		cfg   func(*Settings)
	}{
		{
			name: "fresh run",
			task: schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
				Enabled: true, MachineID: "source-box", SessionID: "origin-session", FreshEachRun: true, Space: "missing-space"},
		},
		{
			name: "quiet conversation",
			task: schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
				Enabled: true, MachineID: "source-box", SessionID: "origin-session", Space: "missing-space"},
			extra: []schedule.Task{{ID: "quiet", Title: "Quiet", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
				Enabled: true, Push: schedule.PushAsked, RunSessionID: "origin-session"}},
		},
		{
			name: "pre-dispatch with an unmutated source",
			task: schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
				Enabled: true, MachineID: "source-box", SessionID: "origin-session", Space: "missing-space"},
		},
		{
			name: "former main handover",
			task: schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
				Enabled: true, MachineID: "source-box", SessionID: "origin-session", Space: "missing-space"},
			cfg: func(v *Settings) {
				v.Former = []FormerMain{{SessionID: "origin-session"}}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newQuietService(t)
			setSettings(t, s, func(v *Settings) {
				v.Main = "wrong-main"
				if tc.cfg != nil {
					tc.cfg(v)
				}
			})
			putTodo(s, Todo{
				ID: "todo-origin", Title: "Patrol", Origin: "origin-session",
				Agents:      []TodoAgent{{MachineID: "source-box", SessionID: "origin-session"}},
				Supervision: &Supervision{Supervisor: "supervisor"},
			})
			tasks := append([]schedule.Task{tc.task}, tc.extra...)
			setTasks(s, tasks...)
			task, _ := taskByID(s, "p")
			now := time.Now()
			if _, err := s.schedule().RunTask(task, now, now, false, false); err == nil {
				t.Fatal("the configured failure reported success")
			}
			if !hasRelayFrom(s, "supervisor", cardScheduleFailed, "Patrol") {
				t.Fatalf("the failure lost the origin after %s: supervisor=%+v wrong-main=%+v",
					tc.name, laterFor(s, "supervisor"), laterFor(s, "wrong-main"))
			}
			if hasRelayFrom(s, "wrong-main", cardScheduleFailed, "Patrol") {
				t.Fatalf("the failure fell back to main after %s: %+v", tc.name, laterFor(s, "wrong-main"))
			}
		})
	}
}

func TestFailureNoticePendingKeepsOriginAcrossCoalescingAndRestart(t *testing.T) {
	f := newFakeHub().withMachine()
	f.setLocale(string(i18n.En))
	st := &memStore{}
	s := newServiceOn(t, f, st)
	setSettings(t, s, func(v *Settings) { v.Main = "" })
	now := time.Now().UTC()
	s.schedule().SetFailureNoticeNow(func() time.Time { return now })
	task := failureNoticeTask()
	task.MachineID, task.SessionID = "source-box", "origin-session"
	run := failureNoticeRun(now, "API Error: 503")
	run.MachineID, run.SessionID = "run-box", "run-session"
	f.failNotify = 1
	s.schedule().SettleFailureNoticeFailure(t.Context(), task, run, run.Error, false)
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("the first delivery unexpectedly succeeded: %+v", p)
	}

	second := failureNoticeRun(now.Add(time.Minute), "API Error: 503 request_id=second")
	second.MachineID, second.SessionID = "run-box", "run-session"
	s.schedule().SettleFailureNoticeFailure(t.Context(), task, second, second.Error, false)
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("the coalesced retry delivered before its backoff: %+v", p)
	}

	restarted := newServiceOn(t, f, st)
	putTodo(restarted, Todo{
		ID: "todo-origin", Title: "Patrol", Origin: "origin-session",
		Agents:      []TodoAgent{{MachineID: "source-box", SessionID: "origin-session"}},
		Supervision: &Supervision{Supervisor: "supervisor"},
	})
	setSettings(t, restarted, func(v *Settings) { v.Main = "wrong-main" })
	restarted.schedule().SweepFailureNotices(t.Context(), now.Add(schedule.FailureNoticeMaxDelay))
	if !hasRelayFrom(restarted, "supervisor", cardScheduleFailed, "Patrol") {
		t.Fatalf("the restarted pending notice lost the origin machine: supervisor=%+v wrong-main=%+v",
			laterFor(restarted, "supervisor"), laterFor(restarted, "wrong-main"))
	}
	if hasRelayFrom(restarted, "wrong-main", cardScheduleFailed, "Patrol") {
		t.Fatalf("the restarted pending notice fell back to main: %+v", laterFor(restarted, "wrong-main"))
	}
}

func TestFailureNoticeConfirmsPreDispatchFailureOnce(t *testing.T) {
	f := newFakeHub().withMachine()
	f.setLocale(string(i18n.En))
	s := newStorelessService(t, f)
	s.runRetry = 10 * time.Millisecond
	f.failAssistant = errors.New("machine is offline")
	setTasks(s, schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: time.Now().Add(-time.Minute), Enabled: true, MachineID: "server"})
	for i := 0; i < 2; i++ {
		if _, err := runNow(t, s, "p"); err == nil {
			t.Fatal("the pre-dispatch failure reported success")
		}
	}
	want := i18n.T(i18n.En, "assistant-schedule.run_failed", i18n.Args{"name": "Patrol"})
	n := 0
	for _, p := range f.pushed() {
		if p.Title == want {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("confirmed pre-dispatch failures were told %d times, want 1: %+v", n, f.pushed())
	}
}

func TestPreDispatchFailureCoveredByTheStreakDoesNotDuplicate(t *testing.T) {
	f := newFakeHub().withMachine()
	f.setLocale(string(i18n.En))
	s := newStorelessService(t, f)
	s.runRetry = time.Millisecond
	f.failAssistant = errors.New("machine is offline")
	task := schedule.Task{ID: "p", Title: "Patrol", Prompt: "go", Repeat: schedule.RepeatInterval, EveryMinutes: 30,
		At: time.Now().Add(-time.Minute), Enabled: true, MachineID: "server"}
	setTasks(s, task)
	for i := 0; i < schedule.StreakLimit-1; i++ {
		s.schedule().RecordRun(schedule.ScheduleRun{Kind: "routine", RefID: "p", Title: "Patrol", Status: schedule.RunFailed, Error: "machine is offline",
			At: time.Now().Add(-time.Duration(i+1) * time.Minute)})
	}
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("the first two failures are the history's business: %+v", p)
	}
	if _, err := runNow(t, s, "p"); err == nil {
		t.Fatal("the pre-dispatch failure reported success")
	}
	p := f.pushed()
	streakTitle := i18n.T(i18n.En, "assistant-schedule.streak", i18n.Args{"name": "Patrol", "count": schedule.StreakLimit})
	if len(p) != 1 || p[0].Title != streakTitle {
		t.Fatalf("the third failure got both a streak and a generic failure notice: %+v", p)
	}
}
