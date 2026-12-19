package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/i18n"
)

func newFailureNoticeService(t *testing.T) (*Component, *hubL4) {
	t.Helper()
	f := newFakeHubL4().withMachine()
	f.setLocale(string(i18n.En))
	s := newStorelessL4(t, f)
	setTasks(s, failureNoticeTask())
	return s, f
}

func TestFailureNoticesCoalesceTheSameNormalizedError(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	first := "API Error: 503 request_id=abc123 at 2026-11-27T16:39:16Z after 1.2s"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now, first), first, false)
	if p := f.pushed(); len(p) != 1 || p[0].Body != first {
		t.Fatalf("the first failure is told with its raw error: %+v", p)
	}
	for i, text := range []string{
		"API Error: 503 request_id=def456 at 2026-11-28T01:02:03.456+08:00 after 350ms",
		"api error: 503 request_id=ghi789 at 2026-11-29T04:05:06Z after 2m",
	} {
		run := failureNoticeRun(now.Add(time.Duration(i+2)*time.Minute), text)
		s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), run, text, false)
	}
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("the same normalized error was pushed again: %+v", p)
	}
	sc := s.LoadSchedule(ctx)
	sc.Mu.Lock()
	seq := sc.FailureNotices.Sequences[FailureNoticeKey(failureNoticeTask())]
	sc.Mu.Unlock()
	if seq == nil || seq.Count != 3 || seq.Total != 3 || !seq.Alerted {
		t.Fatalf("the sequence counted every run without another push: %+v", seq)
	}
}

// The book is saved as jsonb, which refuses \u0000 anywhere in a document (22P05): a key joined with NUL kept every
// save failing on Postgres while an in-memory store took it (#18174).
func TestFailureNoticeBookIsJSONBSafe(t *testing.T) {
	s, _ := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	todoTask := failureNoticeTask()
	todoTask.ID, todoTask.TodoID = "q", "todo_q"
	setTasks(s, failureNoticeTask(), todoTask)
	for _, task := range []Task{failureNoticeTask(), todoTask} {
		s.SettleFailureNoticeFailure(ctx, task, failureNoticeRun(now, "API Error: 503"), "API Error: 503", false)
	}
	sc := s.LoadSchedule(ctx)
	sc.Mu.Lock()
	raw, err := json.Marshal(sc.FailureNotices)
	keys := len(sc.FailureNotices.Sequences)
	sc.Mu.Unlock()
	if err != nil || keys != 2 || strings.Contains(string(raw), `\u0000`) {
		t.Fatalf("the saved book must be jsonb-safe with one sequence per task (%d): %s, %v", keys, raw, err)
	}
}

func TestFailureNoticeHeldOutcomeSurvivesRestart(t *testing.T) {
	f := newFakeHubL4().withMachine()
	f.setLocale(string(i18n.En))
	st := &platformtest.MemStore{}
	s := newServiceOnL4(t, f, st)
	ctx := context.Background()
	now := time.Now().UTC()
	task := failureNoticeTask()
	task.MachineID, task.SessionID = "source-box", "origin-session"

	earlier := failureNoticeRun(now.Add(-time.Minute), "API Error: 503 earlier")
	earlier.MachineID, earlier.SessionID = "run-box", "run-session"
	s.RegisterFailureNoticeRun(task, earlier)

	ready := failureNoticeRun(now, "API Error: 529 ready")
	ready.MachineID, ready.SessionID = "run-box", "run-session"
	s.SettleFailureNoticeFailure(ctx, task, ready, ready.Error, false)

	restarted := newServiceOnL4(t, f, st)
	sc := restarted.LoadSchedule(ctx)
	var got FailureNoticeOutcome
	found := false
	sc.Mu.Lock()
	for _, o := range sc.FailureNotices.Outcomes[FailureNoticeKey(task)] {
		if o.Run.ID == ready.ID {
			got, found = o, true
			break
		}
	}
	sc.Mu.Unlock()
	if !found || !got.Ready || got.Status != RunFailed || got.Error != ready.Error ||
		got.OriginMachineID != "source-box" || got.OriginSessionID != "origin-session" {
		t.Fatalf("a held ready outcome was not persisted across restart: found=%v outcome=%+v", found, got)
	}
}

func TestFailureNoticePendingBackoffHeldOutcomeSurvivesRestart(t *testing.T) {
	f := newFakeHubL4().withMachine()
	f.setLocale(string(i18n.En))
	st := &platformtest.MemStore{}
	s := newServiceOnL4(t, f, st)
	ctx := context.Background()
	now := time.Now().UTC()
	s.SetFailureNoticeNow(func() time.Time { return now })
	task := failureNoticeTask()
	task.MachineID, task.SessionID = "source-box", "origin-session"

	first := failureNoticeRun(now, "API Error: 503 first")
	first.MachineID, first.SessionID = "run-box", "run-session"
	f.failNotify = 1
	s.SettleFailureNoticeFailure(ctx, task, first, first.Error, false)
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("the first delivery unexpectedly succeeded: %+v", p)
	}

	ready := failureNoticeRun(now.Add(time.Minute), "API Error: 529 changed")
	ready.MachineID, ready.SessionID = "run-box", "run-session"
	s.SettleFailureNoticeFailure(ctx, task, ready, ready.Error, false)

	restarted := newServiceOnL4(t, f, st)
	sc := restarted.LoadSchedule(ctx)
	var got FailureNoticeOutcome
	found := false
	sc.Mu.Lock()
	for _, o := range sc.FailureNotices.Outcomes[FailureNoticeKey(task)] {
		if o.Run.ID == ready.ID {
			got, found = o, true
			break
		}
	}
	sc.Mu.Unlock()
	if !found || !got.Ready || got.Status != RunFailed || got.Error != ready.Error ||
		got.OriginMachineID != "source-box" || got.OriginSessionID != "origin-session" {
		t.Fatalf("a changed outcome held behind notice backoff was not persisted: found=%v outcome=%+v", found, got)
	}
}

func TestFailureNoticesReportAChangedErrorWithCounts(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i, text := range []string{"API Error: 503 model m-20250929", "API Error: 503 model m-20250929"} {
		s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now.Add(time.Duration(i)*time.Minute), text), text, false)
	}
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("two same-error failures pushed %d times: %+v", len(p), p)
	}
	changed := "API Error: 529 overflow after 12s"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now.Add(3*time.Minute), changed), changed, false)
	p := f.pushed()
	if len(p) != 2 {
		t.Fatalf("a changed error did not alert: %+v", p)
	}
	wantPrefix := i18n.T(i18n.En, "assistant-schedule.run_failed_changed", i18n.Args{"previous": 2, "total": 3})
	if !strings.HasPrefix(p[1].Body, wantPrefix) || !strings.Contains(p[1].Body, changed) {
		t.Fatalf("changed notice counts/total or raw error: %q, want prefix %q", p[1].Body, wantPrefix)
	}
}

func TestFailureNoticesSendOneRecoveryAfterAnAlertedSequence(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for i, text := range []string{
		"API Error: 503 request_id=a at 2026-11-27T16:39:16Z",
		"API Error: 503 request_id=b at 2026-11-27T16:40:16Z",
		"API Error: 529 overloaded",
	} {
		s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now.Add(time.Duration(i)*time.Minute), text), text, false)
	}
	if p := f.pushed(); len(p) != 2 {
		t.Fatalf("two fingerprints should be two failure alerts: %+v", p)
	}
	s.SettleFailureNoticeSuccess(ctx, failureNoticeTask(), successNoticeRun(now.Add(4*time.Minute)))
	p := f.pushed()
	if len(p) != 3 || p[2].Title != i18n.T(i18n.En, "assistant-schedule.run_recovered", i18n.Args{"name": "Patrol"}) ||
		p[2].Body != i18n.T(i18n.En, "assistant-schedule.run_recovered_body", i18n.Args{"count": 3}) {
		t.Fatalf("recovery notice: %+v", p)
	}
	s.SettleFailureNoticeSuccess(ctx, failureNoticeTask(), successNoticeRun(now.Add(5*time.Minute)))
	if p := f.pushed(); len(p) != 3 {
		t.Fatalf("a second success repeated the recovery: %+v", p)
	}
	// A new failure after recovery starts a new sequence.
	again := "API Error: 500 again"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now.Add(6*time.Minute), again), again, false)
	if p := f.pushed(); len(p) != 4 {
		t.Fatalf("a failure after recovery was not told: %+v", p)
	}
}

func TestFailureNoticesDoNotRecoverAnUnalertedFailure(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	f.failNotify = 100
	text := "API Error: 503 upstream is away"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now, text), text, false)
	for i := 0; i < FailureNoticeMaxAttempts; i++ {
		now = now.Add(FailureNoticeMaxDelay)
		s.SweepFailureNotices(ctx, now)
	}
	s.SettleFailureNoticeSuccess(ctx, failureNoticeTask(), successNoticeRun(now.Add(time.Minute)))
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("an unalerted failure produced a recovery: %+v", p)
	}
}

func TestFailureNoticeDeliveryRetriesWithBackoff(t *testing.T) {
	s, f := newFailureNoticeService(t)
	now := time.Now().UTC()
	s.SetFailureNoticeNow(func() time.Time { return now })
	ctx := context.Background()
	f.failNotify = 2
	text := "API Error: 503"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now, text), text, false)
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("the first failed delivery pushed: %+v", p)
	}
	sc := s.LoadSchedule(ctx)
	sc.Mu.Lock()
	pending := sc.FailureNotices.Sequences[FailureNoticeKey(failureNoticeTask())].Pending[0]
	sc.Mu.Unlock()
	if pending.Attempts != 1 || pending.NextAt.Sub(now) != FailureNoticeSweepInterval {
		t.Fatalf("first failure backoff: %+v", pending)
	}
	s.SweepFailureNotices(ctx, now.Add(FailureNoticeSweepInterval-time.Second))
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("a retry went before its backoff: %+v", p)
	}
	now = now.Add(FailureNoticeSweepInterval)
	s.SweepFailureNotices(ctx, now)
	sc = s.LoadSchedule(ctx)
	sc.Mu.Lock()
	pending = sc.FailureNotices.Sequences[FailureNoticeKey(failureNoticeTask())].Pending[0]
	sc.Mu.Unlock()
	if pending.Attempts != 2 || pending.NextAt.Sub(now) != 2*FailureNoticeSweepInterval {
		t.Fatalf("second failure backoff: %+v", pending)
	}
	now = pending.NextAt
	s.SweepFailureNotices(ctx, now)
	if p := f.pushed(); len(p) != 1 || p[0].Body != text {
		t.Fatalf("the third attempt delivered: %+v", p)
	}
}

func TestFailureNoticeOutOfOrderWatchersSettleInStartOrder(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	asOf := now
	s.SetFailureNoticeNow(func() time.Time { return asOf })
	task := failureNoticeTask()
	first := failureNoticeRun(now, "API Error: 503 first")
	second := failureNoticeRun(now.Add(time.Minute), "API Error: 529 second")
	s.RegisterFailureNoticeRun(task, first)
	s.RegisterFailureNoticeRun(task, second)
	// The later run ends first; it must not alert ahead of the earlier one.
	s.SettleFailureNoticeFailure(ctx, task, second, second.Error, false)
	asOf = now.Add(40 * time.Minute)
	s.SweepFailureNotices(ctx, asOf)
	if p := f.pushed(); len(p) != 0 {
		t.Fatalf("a later run alerted before an earlier run settled: %+v", p)
	}
	// The earlier run ends: its alert goes first, and the later changed error waits for the next sweep.
	s.SettleFailureNoticeFailure(ctx, task, first, first.Error, false)
	p := f.pushed()
	if len(p) != 1 || p[0].Body != first.Error {
		t.Fatalf("first settled run did not alert first: %+v", p)
	}
	asOf = asOf.Add(FailureNoticeSweepInterval)
	s.SweepFailureNotices(ctx, asOf)
	p = f.pushed()
	if len(p) != 2 || !strings.Contains(p[1].Body, second.Error) ||
		!strings.HasPrefix(p[1].Body, i18n.T(i18n.En, "assistant-schedule.run_failed_changed", i18n.Args{"previous": 1, "total": 2})) {
		t.Fatalf("the changed later error: %+v", p)
	}
}

func TestFailureNoticeNeedsYouAndBusySkipsDoNotRecover(t *testing.T) {
	s, f := newFailureNoticeService(t)
	ctx := context.Background()
	now := time.Now().UTC()
	text := "API Error: 503"
	s.SettleFailureNoticeFailure(ctx, failureNoticeTask(), failureNoticeRun(now, text), text, false)
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("failure alert: %+v", p)
	}
	s.SettleFailureNoticeNeutral(failureNoticeTask(), ScheduleRun{ID: "run_needs", RefID: "p", Status: RunOK, At: now.Add(time.Minute), Of: now.Add(time.Minute)})
	s.RecordRun(ScheduleRun{Kind: "routine", RefID: "p", Title: "Patrol", Status: RunSkipped, Error: "busy", At: now.Add(2 * time.Minute)})
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("NeedsYou or a busy skip fabricated a recovery: %+v", p)
	}
	s.SettleFailureNoticeSuccess(ctx, failureNoticeTask(), successNoticeRun(now.Add(3*time.Minute)))
	if p := f.pushed(); len(p) != 2 || !strings.Contains(p[1].Title, "running again") {
		t.Fatalf("the real success did not recover: %+v", p)
	}
}

func TestFailureNoticesSurviveARestart(t *testing.T) {
	f := newFakeHubL4().withMachine()
	f.setLocale(string(i18n.En))
	st := scheduleStore(t)
	s := newServiceOnL4(t, f, st)
	setTasks(s, failureNoticeTask())
	now := time.Now().UTC()
	text := "API Error: 503 request_id=a"
	s.SettleFailureNoticeFailure(context.Background(), failureNoticeTask(), failureNoticeRun(now, text), text, false)
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("first failure: %+v", p)
	}
	restarted := newServiceOnL4(t, f, st)
	same := "API Error: 503 request_id=b"
	restarted.SettleFailureNoticeFailure(context.Background(), failureNoticeTask(),
		failureNoticeRun(now.Add(time.Minute), same), same, false)
	if p := f.pushed(); len(p) != 1 {
		t.Fatalf("the same fingerprint alerted again after a restart: %+v", p)
	}
	restarted.SettleFailureNoticeSuccess(context.Background(), failureNoticeTask(), successNoticeRun(now.Add(2*time.Minute)))
	if p := f.pushed(); len(p) != 2 || !strings.Contains(p[1].Title, "running again") {
		t.Fatalf("recovery after restart: %+v", p)
	}
}

func TestFailureNoticeStoreReadFailureDoesNotHideTheSchedule(t *testing.T) {
	f := newFakeHubL4().withMachine()
	f.setLocale(string(i18n.En))
	st := &failureNoticeReadFailStore{MemStore: &platformtest.MemStore{}}
	s := newServiceOnL4(t, f, st)
	sc := s.LoadSchedule(context.Background())
	sc.Mu.Lock()
	loaded := sc.Loaded
	seqs, outcomes := sc.FailureNotices.Sequences, sc.FailureNotices.Outcomes
	sc.Mu.Unlock()
	if !loaded {
		t.Fatal("the schedule was not loaded")
	}
	if _, hasTask := taskByID(s, "morning"); !hasTask {
		t.Fatal("an unreadable failure-notice book hid the schedule")
	}
	if seqs == nil || outcomes == nil {
		t.Fatalf("the empty book was not initialized: %+v", sc.FailureNotices)
	}
}

// The root's helpers in schedule_failure_notices_test.go these tests use; the root keeps them for its tests that stay.

func failureNoticeTask() Task {
	return Task{ID: "p", Title: "Patrol", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true, MachineID: "server"}
}

func failureNoticeRun(at time.Time, text string) ScheduleRun {
	return ScheduleRun{ID: "run_" + randomHex(6), RefID: "p", Title: "Patrol", Status: RunFailed, Error: text, At: at, Of: at}
}

func successNoticeRun(at time.Time) ScheduleRun {
	return ScheduleRun{ID: "run_" + randomHex(6), RefID: "p", Title: "Patrol", Status: RunOK, At: at, Of: at}
}

type failureNoticeReadFailStore struct {
	*platformtest.MemStore
}

func (s *failureNoticeReadFailStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == FailureNoticesKey {
		return false, errors.New("failure notices are unreadable")
	}
	return s.MemStore.Setting(ctx, key, out)
}
