package extmgr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Regression tests for the fenced schedule-run dispatch described in docs/extensions/extensions.md
// ("Scheduled jobs"):
//
//   - Lease liveness: Start authorizes schedule.run only for a live, unpaused token measured on the store/DB
//     clock; an expired-but-unreclaimed lease refuses Start, and an expired lease reclaimed by a second scheduler
//     never overlaps two calls for one run id. The call deadline ends before the lease and a remaining lease at or
//     below the margin makes the attempt uncalled.
//   - Binding generations: an off→on pair (whole-extension enable or a contribution switch) completing between
//     reconcile and runDue pauses the row synchronously in the change hook and forces a re-arm from now, so the
//     stale due occurrence is discarded.
//   - Shutdown fencing: the final token-CAS Finish always runs on a cancellation-detached, budgeted context and
//     Manager.Run joins the in-flight dispatch, so cancellation inside a blocked Finish still releases the lease.
//
// Every test binds jobs through the real schedule fixture + install + reconcile (bindScheduleFixture); no
// hand-seeded map jobs and no fixed sleeps.

// scheduleRemainingStore makes Start return a crafted remaining lease without touching the wrapped store's Start
// (the claim/finish/list paths still use the real mem store).
type scheduleRemainingStore struct {
	scheduleStore
	remaining time.Duration
	startWall time.Time
}

func (s *scheduleRemainingStore) StartExtensionScheduleRun(_ context.Context, _ db.ExtensionScheduleKey,
	_ string, _ time.Time) (time.Duration, bool, error) {
	s.startWall = time.Now()
	return s.remaining, true, nil
}

// TestScheduleRunLeaseExpiredBeforeStartMakesNoCall pins B1's core ordering on the mem mirror: A claims the durable
// occurrence under token A; the clock advances past the lease BEFORE A's Start (the lease is expired but not yet
// reclaimed). Start must refuse on the lease liveness predicate, A never calls, and A's token-fenced finish writes
// attempt 1 interrupted with a +30 s retry. After the retry delay a second runDue dispatches the SAME run id at
// attempt 2 exactly once. Reverting the mem Start liveness check (or the dispatch remaining guard) breaks the
// no-call/attempt-2 assertions.
func TestScheduleRunLeaseExpiredBeforeStartMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	var logMu sync.Mutex
	var logs []string
	h.opts.Logf = func(format string, args ...any) {
		logMu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		logMu.Unlock()
	}
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-b1-expired-start"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	var advanceOnce sync.Once
	hook := &scheduleStartHookStore{
		scheduleStore: mem,
		beforeStart: func(_ db.ExtensionScheduleKey, _ string) {
			// The lease expires on the injected clock before A's Start; advance only for the first attempt so the
			// retry's own Start sees a live lease.
			advanceOnce.Do(func() { clk.advance(scheduleLease + time.Second) })
		},
	}
	s.setStore(hook)

	s.runDue(context.Background())
	waitScheduleDispatchIdle(t, s, hook)

	if calls.Load() != 0 {
		t.Fatalf("an expired-but-unreclaimed lease authorized %d schedule.run calls", calls.Load())
	}
	row := memScheduleRow(t, mem, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("the uncalled expired-start attempt must be recorded interrupted a1: %s", row.Runs)
	}
	// Finding 3: the program never ran, so the stored owner-facing record must carry no execution timing even
	// though the injected clock jumped ~181 s inside the Start hook (the old code logged "ran 181000 ms").
	if !recs[0].Started.IsZero() || !recs[0].Finished.IsZero() ||
		recs[0].StartDelayMs != nil || recs[0].DurationMs != nil {
		t.Fatalf("the uncalled attempt must omit started/finished/start_delay_ms/duration_ms: %+v", recs[0])
	}
	rawFirst := mustRawRecords(t, row.Runs)[0]
	for _, key := range []string{`"started"`, `"finished"`, `"start_delay_ms"`, `"duration_ms"`} {
		if bytes.Contains(rawFirst, []byte(key)) {
			t.Fatalf("the uncalled record JSON must omit %s: %s", key, rawFirst)
		}
	}
	logMu.Lock()
	verdict := strings.Join(logs, "\n")
	logMu.Unlock()
	if !strings.Contains(verdict, "attempt 1 (not called)") {
		t.Fatalf("the uncalled verdict log must say (not called) without a fabricated span:\n%s", verdict)
	}
	if strings.Contains(verdict, "ran ") {
		t.Fatalf("the uncalled verdict log must not print a run duration:\n%s", verdict)
	}
	runID := string(recs[0].Run)
	wantRetry := base.Add(scheduleLease + time.Second + scheduleRetryAfter)
	if !row.NextDue.Equal(wantRetry) {
		t.Fatalf("retry next_due = %v, want %v (expiry finish + %s)", row.NextDue, wantRetry, scheduleRetryAfter)
	}
	if row.LeaseToken != "" {
		t.Fatalf("A's fenced finish must release the token: %+v", row)
	}

	// After the durable retry delay the same occurrence is claimed again as attempt 2.
	clk.advance(scheduleRetryAfter + time.Second)
	s.runDue(context.Background())
	row = waitScheduleRowRecords(t, s, mem, key, 2)
	if calls.Load() != 1 {
		t.Fatalf("the re-armed occurrence produced %d calls, want exactly 1 (attempt 2)", calls.Load())
	}
	recs = scheduleDecodeRecords(t, row.Runs)
	if recs[0].Run != extwire.ExtensionScheduleRunID(runID) || recs[0].Attempt != 2 ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("attempt-2 record = %+v, want ok attempt 2 of %s", recs[0], runID)
	}
}

// TestScheduleRunLeaseExpiredBeforeStartReclaimedNoOverlap is the two-scheduler B1 interleaving on the mem store:
// scheduler A is gated inside Start after its claim; the lease expires on the clock; scheduler B reclaims the expired
// durable row (crash attempt 1, dispatch attempt 2) and completes its call; only then is A's Start released. A's
// Start is refused (liveness/token) and A's Finish is fenced out. The overlap detector never sees two concurrent
// calls for one run and the history is exactly [attempt 2 ok, attempt 1 interrupted].
func TestScheduleRunLeaseExpiredBeforeStartReclaimedNoOverlap(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	clk := &scheduleTestClock{t: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)}
	mem := newMemScheduleStore(clk.now)
	const id = "sched-b1-reclaim-mem"
	key := scheduleKey(id, "job")

	s1 := newScheduler(h)
	s1.setStore(mem)
	s1.now = clk.now
	h.schedules = s1
	dir := scheduleRunPackageDir(t, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	installForTest(t, h, dir)
	s1.reconcile(context.Background())
	s2 := newScheduler(h)
	s2.setStore(mem)
	s2.now = clk.now
	s2.reconcile(context.Background())
	forceMemScheduleNextDue(mem, key, clk.now())

	detector := newScheduleOverlapDetector()
	var histMu sync.Mutex
	var history []string
	mkCall := func() scheduleCallFunc {
		return func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
			leave := detector.enter(p.Run)
			defer leave()
			histMu.Lock()
			history = append(history, fmt.Sprintf("attempt:%d", p.Attempt))
			histMu.Unlock()
			return nil
		}
	}
	s1.call = mkCall()
	s2.call = mkCall()

	startEntered := make(chan struct{}, 1)
	releaseStart := make(chan struct{})
	startGate := &scheduleStartHookStore{
		scheduleStore: mem,
		beforeStart: func(_ db.ExtensionScheduleKey, _ string) {
			select {
			case startEntered <- struct{}{}:
			default:
			}
			<-releaseStart
		},
	}
	s1.setStore(startGate)

	ctx := context.Background()
	go s1.runDue(ctx)
	select {
	case <-startEntered:
	case <-time.After(10 * time.Second):
		t.Fatal("scheduler A's gated Start never entered")
	}

	// Expire A's lease on the injected clock; B reclaims the expired row and runs attempt 2 to completion.
	clk.advance(scheduleLease + time.Second)
	s2.runDue(ctx)
	waitLong(t, "scheduler B's reclaim dispatch to finish", func() bool { return s2.scheduleInflight() == 0 })

	// Release A's delayed Start: the fence is gone; A must make no call and its Finish writes nothing.
	close(releaseStart)
	waitScheduleDispatchIdle(t, s1, startGate)

	if max := detector.maxOverlap(); max > 1 {
		t.Fatalf("overlap detector saw %d concurrent calls for one run, want at most 1", max)
	}
	histMu.Lock()
	gotHistory := append([]string(nil), history...)
	histMu.Unlock()
	if len(gotHistory) != 1 || gotHistory[0] != "attempt:2" {
		t.Fatalf("call history = %v, want exactly [attempt:2]", gotHistory)
	}
	row := memScheduleRow(t, mem, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("reclaim history = %s, want 2 records", row.Runs)
	}
	if recs[0].Attempt != 2 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("newest record = %+v, want ok attempt 2", recs[0])
	}
	if recs[1].Attempt != 1 || recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("older record = %+v, want interrupted attempt 1", recs[1])
	}
}

// TestScheduleRunCallDeadlineEndsBeforeLease pins F4's call deadline: when Start reports only scheduleLeaseMargin+
// 300 ms of remaining lease, the call context deadline must be about 300 ms after the Start instant (i.e. the call
// window ends scheduleLeaseMargin before the lease). The gated fake observes the deadline and returns when it fires;
// the attempt is recorded interrupted and the lease released. Dropping WithDeadline would let the call run unbounded.
func TestScheduleRunCallDeadlineEndsBeforeLease(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-b1-deadline"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	// The scheduler and mem store share the frozen clock from newTestScheduleScheduler; the due
	// instant must be set on that clock, not the real wall clock, or the row is never due once
	// real time passes the frozen instant and runDue claims nothing.
	forceMemScheduleNextDue(mem, key, clk.now().Add(-time.Second))

	rem := &scheduleRemainingStore{scheduleStore: mem, remaining: scheduleLeaseMargin + 300*time.Millisecond}
	s.setStore(rem)

	entered := make(chan struct{}, 1)
	var deadline time.Time
	var hasDeadline bool
	s.call = func(ctx context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		if dl, ok := ctx.Deadline(); ok {
			deadline, hasDeadline = dl, true
		}
		<-ctx.Done()
		return ctx.Err()
	}

	s.runDue(context.Background())
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the deadline-gated call never entered")
	}
	row := waitScheduleRowRecords(t, s, mem, key, 1)

	if !hasDeadline {
		t.Fatal("the schedule.run call context must carry a deadline")
	}
	offset := deadline.Sub(rem.startWall)
	if offset < 200*time.Millisecond || offset > 500*time.Millisecond {
		t.Fatalf("call deadline offset from Start = %v, want about 300 ms (remaining %s minus margin %s)",
			offset, scheduleLeaseMargin+300*time.Millisecond, scheduleLeaseMargin)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("deadline-expired call record = %+v", recs[0])
	}
	if row.LeaseToken != "" || row.RunID != "" {
		t.Fatalf("the deadline attempt must close and release the lease: %+v", row)
	}
}

// TestScheduleRunStartRemainingBelowMarginMakesNoCall pins the second F4 guard: a Start that reports remaining at or
// below scheduleLeaseMargin is too close to the lease end to issue a bounded call, so the dispatcher finalizes
// interrupted without calling.
func TestScheduleRunStartRemainingBelowMarginMakesNoCall(t *testing.T) {
	h, _ := extensionTestHub(t)
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-b1-margin"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	// Use the scheduler's frozen clock (shared with the mem store), as in the deadline test.
	forceMemScheduleNextDue(mem, key, clk.now().Add(-time.Second))

	rem := &scheduleRemainingStore{scheduleStore: mem, remaining: scheduleLeaseMargin - time.Millisecond}
	s.setStore(rem)
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	s.runDue(context.Background())
	waitLong(t, "the below-margin dispatch to finish", func() bool { return s.scheduleInflight() == 0 })
	if calls.Load() != 0 {
		t.Fatalf("a remaining lease below the margin authorized %d calls", calls.Load())
	}
	row := memScheduleRow(t, mem, key)
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("below-margin attempt record = %s", row.Runs)
	}
	if row.LeaseToken != "" {
		t.Fatalf("the uncalled attempt must release the lease: %+v", row)
	}
}

// TestScheduleLeaseCoversStartAndCall pins the budget invariant behind F4: the lease minus the call margin must
// still cover program start-up (host.ReadyWithin) plus the host's bounded call window with room to spare.
func TestScheduleLeaseCoversStartAndCall(t *testing.T) {
	need := host.ReadyWithin + 2*time.Minute
	if have := scheduleLease - scheduleLeaseMargin; have < need {
		t.Fatalf("lease %s minus margin %s = %s does not cover ReadyWithin %s + 2m (%s)",
			scheduleLease, scheduleLeaseMargin, have, host.ReadyWithin, need)
	}
}

// TestScheduleRunDisableEnableInReconcileWindowRearmsFromNow pins B2's whole-extension ABA hole: reconcile binds at
// epoch E and forces the occurrence due; SetEnabled(false) then SetEnabled(true) both complete between reconcile and
// runDue with no reconcile in between. The off hook pauses the row synchronously and moves the epoch; the on hook
// does not un-pause. The window runDue must make no call; the following reconcile re-arms from the current instant
// (next_due = now + 5m, never the stale due), and only the re-armed occurrence is dispatched after the cadence.
func TestScheduleRunDisableEnableInReconcileWindowRearmsFromNow(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-aba-disable"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	ctx := context.Background()

	clk.advance(5 * time.Minute)
	staleDue := clk.now().Add(-time.Second)
	forceMemScheduleNextDue(mem, key, staleDue)
	epoch := scheduleBoundEpoch(t, s, key)

	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	// ABA transition pair inside the reconcile→runDue window.
	if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
		t.Fatal(err)
	}
	if paused := memScheduleRow(t, mem, key); paused.PausedAt.IsZero() {
		t.Fatalf("the disable hook must pause the row synchronously: %+v", paused)
	}
	if err := h.extensions.reg.SetEnabled(ctx, id, true, "test"); err != nil {
		t.Fatal(err)
	}
	if !h.extensions.reg.SettingsMoved(id, epoch) {
		t.Fatalf("the disable/enable pair must move the bound epoch %d", epoch)
	}
	if row := memScheduleRow(t, mem, key); row.PausedAt.IsZero() || !row.NextDue.IsZero() {
		t.Fatalf("the re-enabled row must stay paused until reconcile re-arms from now: %+v", row)
	}

	// This tick's runDue (no reconcile between the transitions and it) must discard the stale occurrence.
	s.runDue(ctx)
	if calls.Load() != 0 {
		t.Fatalf("the ABA stale occurrence was dispatched %d times in the window", calls.Load())
	}
	if row := memScheduleRow(t, mem, key); row.LeaseToken != "" || row.RunID != "" || memScheduleRecordCount(t, row) != 0 {
		t.Fatalf("the stale ABA row must not be claimed: %+v", row)
	}

	// The queued reconcile re-arms from now with no catch-up.
	s.reconcile(ctx)
	rearmed := memScheduleRow(t, mem, key)
	if !rearmed.PausedAt.IsZero() {
		t.Fatalf("the reconcile must clear the pause on re-arm: %+v", rearmed)
	}
	wantDue := clk.now().Add(5 * time.Minute)
	if !rearmed.NextDue.Equal(wantDue) {
		t.Fatalf("re-arm next_due = %v, want %v (now + 5m); stale due was %v", rearmed.NextDue, wantDue, staleDue)
	}

	// The re-armed occurrence becomes due only after the cadence and then runs exactly once.
	clk.advance(5 * time.Minute)
	s.runDue(ctx)
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("the re-armed occurrence produced %d calls, want 1", calls.Load())
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
		t.Fatalf("re-armed run record = %+v", recs[0])
	}
}

// TestScheduleRunContributionOffOnInReconcileWindowRearmsFromNow is the contribution-switch ABA half of B2: the
// schedule contribution is switched off and back on (restoring the same effective manifest pointer) between
// reconcile and runDue. The epoch fence and the synchronous pause must still discard the stale due occurrence and
// re-arm from now.
func TestScheduleRunContributionOffOnInReconcileWindowRearmsFromNow(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-aba-contrib"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"water","title":"Water","every_minutes":5}]`, scheduleRunFixtureOpts{})
	ctx := context.Background()

	clk.advance(5 * time.Minute)
	staleDue := clk.now().Add(-time.Second)
	forceMemScheduleNextDue(mem, key, staleDue)
	epoch := scheduleBoundEpoch(t, s, key)

	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "water", false, "test"); err != nil {
		t.Fatal(err)
	}
	if paused := memScheduleRow(t, mem, key); paused.PausedAt.IsZero() {
		t.Fatalf("the contribution-off hook must pause the row synchronously: %+v", paused)
	}
	if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "water", true, "test"); err != nil {
		t.Fatal(err)
	}
	if !h.extensions.reg.SettingsMoved(id, epoch) {
		t.Fatalf("the off/on pair must move the bound epoch %d even though the manifest pointer is restored", epoch)
	}
	if row := memScheduleRow(t, mem, key); row.PausedAt.IsZero() || !row.NextDue.IsZero() {
		t.Fatalf("the contribution-back-on row must stay paused until reconcile: %+v", row)
	}

	s.runDue(ctx)
	if calls.Load() != 0 {
		t.Fatalf("the contribution ABA stale occurrence was dispatched %d times", calls.Load())
	}

	s.reconcile(ctx)
	rearmed := memScheduleRow(t, mem, key)
	if !rearmed.PausedAt.IsZero() || !rearmed.NextDue.Equal(clk.now().Add(5*time.Minute)) {
		t.Fatalf("contribution re-arm must clear pause and start from now+5m: %+v", rearmed)
	}
	clk.advance(5 * time.Minute)
	s.runDue(ctx)
	waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("the re-armed contribution job produced %d calls, want 1", calls.Load())
	}
}

// TestScheduleRunManagerShutdownJoinsDetachedFinish pins B3/I6 with the cancellation landing INSIDE a blocked Finish
// write: the dispatch reaches the finish gate and blocks; Manager.Run's context is canceled; Run must not return
// while the gate is closed and the row still carries the lease (the old conditional-detach path passed the
// cancelable run context to the blocked write, which the gate models as an aborted SQL write). Releasing the gate
// lets the ALWAYS-detached finish clear the lease and write the record; only then does Run return.
func TestScheduleRunManagerShutdownJoinsDetachedFinish(t *testing.T) {
	h := newRunOrderTestManager(t)
	h.store = newExtensionStore()
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }

	mem := newMemScheduleStore(time.Now)
	gate := &scheduleFinishGateStore{
		scheduleStore: mem,
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	s := h.schedules
	s.setStore(gate)

	const id = "sched-b3-finish"
	key := scheduleKey(id, "job")
	dir := scheduleRunPackageDir(t, id, `[{"id":"job","title":"Job","every_minutes":5}]`, scheduleRunFixtureOpts{})
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- h.Run(ctx) }()
	select {
	case <-h.Started():
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not reach Started within 30s")
	}

	installForTest(t, h, dir)
	waitLong(t, "the loop arms the B3 schedule job", func() bool {
		rows, err := mem.ExtensionSchedules(context.Background(), id)
		if err != nil {
			return false
		}
		for _, r := range rows {
			if r.Contribution == "job" {
				return true
			}
		}
		return false
	})
	waitLong(t, "the scheduler job map knows the B3 key", func() bool {
		s.mu.Lock()
		_, ok := s.jobs[key]
		s.mu.Unlock()
		return ok
	})
	forceMemScheduleNextDue(mem, key, time.Now().Add(-time.Second))
	h.schedulesChanged()

	select {
	case <-gate.entered:
	case <-time.After(15 * time.Second):
		t.Fatal("the dispatch never entered the gated Finish")
	}
	waitLong(t, "the claimed row holds its lease at Finish entry", func() bool {
		return memScheduleRow(t, mem, key).LeaseToken != ""
	})
	if calls.Load() != 1 {
		t.Fatalf("the B3 call count = %d, want 1", calls.Load())
	}

	cancel()
	// Run's shutdown drain must block on the detached Finish while the gate is closed.
	select {
	case err := <-runErr:
		t.Fatalf("Manager.Run returned while the Finish write was still blocked and the lease stored: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if row := memScheduleRow(t, mem, key); row.LeaseToken == "" {
		t.Fatal("the lease was cleared before the gated Finish completed")
	}

	close(gate.release)
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Manager.Run returned error after the detached finish: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not return within 30s after releasing the Finish gate")
	}

	row := memScheduleRow(t, mem, key)
	if row.LeaseToken != "" || row.RunID != "" || row.Attempt != 0 {
		t.Fatalf("after Run joined the detached finish the occurrence must be closed with no lease: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 {
		t.Fatalf("the detached finish must write exactly one record, got %s", row.Runs)
	}
	if gate.finishCalls.Load() != 1 {
		t.Fatalf("Finish gate calls = %d, want 1", gate.finishCalls.Load())
	}
}

// cancelAwareScheduleSecretStore wraps the test extension store so ExtensionSecrets honors the caller's context:
// a canceled context makes the read fail with context.Canceled, modeling a production secret/Postgres read that
// honors cancellation during a planned shutdown.
type cancelAwareScheduleSecretStore struct {
	*extensionStore
}

func (s *cancelAwareScheduleSecretStore) ExtensionSecrets(ctx context.Context, id string) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return s.extensionStore.ExtensionSecrets(ctx, id)
}

// TestScheduleRunCanceledFinalizeKeepsDurableRetry pins blocking finding 2: when a durable occurrence's call is
// interrupted by canceling the dispatch context (a planned shutdown), the finalize's semantic runnable read must run
// on a cancellation-detached bounded context. Otherwise Registry.Missing's secret read fails with the canceled
// context and the healthy job looks non-runnable, so planFinish drops the durable retry and Finish closes the
// occurrence (run_id="", attempt=0) instead of retaining the same run id for attempt 2. With the detached readiness
// read the retry is scheduled and a later runDue dispatches the same run id at attempt 2. Reverting the
// scheduleReadinessContext detachment in runnableNow makes the retained-retry assertions fail.
func TestScheduleRunCanceledFinalizeKeepsDurableRetry(t *testing.T) {
	h := newTestManager(t)
	baseStore := newExtensionStore()
	h.store = &cancelAwareScheduleSecretStore{extensionStore: baseStore}
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	startTestExtensions(t, h)

	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-b2-cancel-retry"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	// Precondition: the registry's secret read really fails on a canceled context through the wrapped store, so the
	// test exercises the canceled-ctx Missing path rather than a no-op secret backend.
	canceledCtx, cancelPre := context.WithCancel(context.Background())
	cancelPre()
	if _, err := h.extensions.reg.Secrets(canceledCtx, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("precondition: cancel-aware secret store must return context.Canceled, got %v", err)
	}

	entered := make(chan struct{}, 1)
	var calls atomic.Int32
	s.call = func(callCtx context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		n := calls.Add(1)
		if n == 1 {
			select {
			case entered <- struct{}{}:
			default:
			}
			// Attempt 1 is interrupted by the shutdown cancellation.
			<-callCtx.Done()
			return callCtx.Err()
		}
		// Attempt 2 runs after the retry delay with a live context and succeeds.
		return nil
	}

	runCtx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	s.runDue(runCtx)
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the attempt-1 schedule.run never entered")
	}
	cancelRun()

	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("attempt-1 calls = %d, want 1", calls.Load())
	}
	// The canceled durable attempt must be RETAINED as an open retry, not closed with run_id/attempt cleared.
	if row.RunID == "" || row.Attempt != 1 {
		t.Fatalf("the canceled durable attempt must retain run id and attempt 1 for retry: %+v", row)
	}
	runID := row.RunID
	wantRetry := base.Add(scheduleRetryAfter)
	if !row.NextDue.Equal(wantRetry) {
		t.Fatalf("retry next_due = %v, want %v (interrupted finish + %s)", row.NextDue, wantRetry, scheduleRetryAfter)
	}
	if row.LeaseToken != "" {
		t.Fatalf("the fenced finish must release the lease: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("canceled attempt-1 record = %s", row.Runs)
	}

	// After the retry delay the same run id is dispatched as attempt 2 exactly once and succeeds.
	clk.advance(scheduleRetryAfter + time.Second)
	s.runDue(context.Background())
	row = waitScheduleRowRecords(t, s, mem, key, 2)
	if calls.Load() != 2 {
		t.Fatalf("total calls = %d, want 2 (attempt 1 interrupted + attempt 2 ok)", calls.Load())
	}
	recs = scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("history = %s", row.Runs)
	}
	if recs[0].Run != extwire.ExtensionScheduleRunID(runID) || recs[0].Attempt != 2 ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("attempt-2 record = %+v, want ok attempt 2 of retained run %s", recs[0], runID)
	}
	if recs[1].Run != extwire.ExtensionScheduleRunID(runID) || recs[1].Attempt != 1 ||
		recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("attempt-1 record = %+v, want interrupted attempt 1 of %s", recs[1], runID)
	}
}

// TestScheduleRunTimedOutCallRetryFencedThroughLease pins the Round-1 overlap finding's tail: the host's 30 s call
// bound returns a timeout to the scheduler while the program's handler may keep running (the RPC timeout does not
// cancel the in-process handler). A durable retry planned 30 s after that early return would dispatch attempt 2 at
// ~60 s, inside the original 3-minute lease, overlapping the still-running attempt-1 work (the GPT fixture reproduced
// two concurrent attempts of one run id). The dispatcher must clamp that timeout-uncertain retry to the original
// claim's lease end, so advancing only the ordinary 30 s retry delay produces no attempt 2; after the lease fence the
// same run id is dispatched as attempt 2. Reverting the clamp in dispatch makes the NextDue assertion (and the early
// second call) fail. A dropped transport or explicit cancellation keeps the ordinary 30 s retry (covered by the
// three-attempt and shutdown tests).
func TestScheduleRunTimedOutCallRetryFencedThroughLease(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-b1-timeout-fence"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	var calls atomic.Int32
	var orphanActive atomic.Bool
	s.call = func(_ context.Context, _ *hubExtension, _ wire.ScheduleRunParams) error {
		n := calls.Add(1)
		if n == 1 {
			// The host wait timed out; model the program handler that is still executing in the extension process.
			orphanActive.Store(true)
			return host.ErrCallTimeout
		}
		orphanActive.Store(false)
		return nil
	}

	s.runDue(context.Background())
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("attempt-1 calls = %d, want 1", calls.Load())
	}
	if !orphanActive.Load() {
		t.Fatal("precondition: attempt 1 models an orphaned handler still running after the call timeout")
	}
	runID := row.RunID
	if runID == "" || row.Attempt != 1 {
		t.Fatalf("the timed-out durable attempt must stay an open retry: %+v", row)
	}
	wantFence := base.Add(scheduleLease)
	if !row.NextDue.Equal(wantFence) {
		t.Fatalf("the timeout retry next_due = %v, want the original lease fence %v (finished+%s would be %v)",
			row.NextDue, wantFence, scheduleRetryAfter, base.Add(scheduleRetryAfter))
	}
	if row.LeaseToken != "" {
		t.Fatalf("the fenced finish must release the token: %+v", row)
	}

	// Only the ordinary 30 s retry delay has elapsed; the lease fence is still ~150 s away. The orphan is still
	// modeled active, so an early attempt 2 would be the overlap the finding describes.
	clk.advance(scheduleRetryAfter + time.Second)
	s.runDue(context.Background())
	if got := calls.Load(); got != 1 {
		t.Fatalf("attempt 2 dispatched at clock %v (only %s past base) before the lease fence; calls=%d orphan=%v",
			clk.now(), scheduleRetryAfter+time.Second, got, orphanActive.Load())
	}
	if row = memScheduleRow(t, mem, key); !row.NextDue.Equal(wantFence) {
		t.Fatalf("next_due moved to %v, want the lease fence %v", row.NextDue, wantFence)
	}

	// Past the original lease end the same run id is claimed as attempt 2 and succeeds.
	clk.advance(scheduleLease)
	s.runDue(context.Background())
	row = waitScheduleRowRecords(t, s, mem, key, 2)
	if calls.Load() != 2 {
		t.Fatalf("total calls = %d, want 2 after the lease fence", calls.Load())
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("history = %s", row.Runs)
	}
	if recs[0].Run != extwire.ExtensionScheduleRunID(runID) || recs[0].Attempt != 2 ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("attempt-2 record = %+v, want ok attempt 2 of fenced run %s", recs[0], runID)
	}
	if recs[1].Run != extwire.ExtensionScheduleRunID(runID) || recs[1].Attempt != 1 ||
		recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("attempt-1 record = %+v, want interrupted attempt 1 of %s", recs[1], runID)
	}
}

// TestScheduleRunDurableRetryFencedAcrossOffOnBoundary is the round-2 blocking regression for the finish-window
// race on the in-memory store. The post-call F5 generation sample (finalReadiness) and the token-fenced Finish
// used to be separate steps: with the Finish write gated, a disable→enable pair plus the loop's re-arm reconcile
// could land between them. The change hook paused the row, the enable left it paused, reconcile's Arm cleared
// paused_at and re-armed from the advanced clock (keeping the live lease's run id/token), and the delayed Finish
// then overwrote next_due with the stale finished+30 s retry and kept the discarded run open at attempt 1; the
// next due pass dispatched attempt 2 of the discarded occurrence after the job came back, breaking the
// "back on: starts again from now, with no catch-up" invariant (design 7.2/12).
//
// The atomic opMu tail (finishWithOffFence) makes the final generation recheck and the Finish one critical
// section with settleOff's Pause and reconcile's Arm. While the gated Finish is in flight the tail holds opMu
// (pinned by the TryLock assertion), so the off→on sequence serializes behind it; after the gate releases the
// pause/re-arm runs and the re-arm pointer from now wins. The test then drives the re-armed pointer due and
// asserts the next dispatch is a FRESH run id at attempt 1, never attempt 2 of the discarded run.
func TestScheduleRunDurableRetryFencedAcrossOffOnBoundary(t *testing.T) {
	h, _ := extensionTestHub(t)
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	s, mem, clk := newTestScheduleScheduler(t, h)
	const id = "sched-or2-offon-fence"
	key := bindScheduleFixture(t, h, s, id,
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`, scheduleRunFixtureOpts{})
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	gate := &scheduleFinishGateStore{
		scheduleStore: mem,
		entered:       make(chan struct{}),
		release:       make(chan struct{}),
	}
	s.setStore(gate)

	var callMu sync.Mutex
	var calls []wire.ScheduleRunParams
	s.call = func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
		callMu.Lock()
		calls = append(calls, p)
		n := len(calls)
		callMu.Unlock()
		// The first (discarded) occurrence ends as a dropped transport, which the planner would retry after
		// +30 s; the re-armed fresh occurrence answers ok.
		if n == 1 {
			return rpc.ErrDropped
		}
		return nil
	}

	ctx := context.Background()
	s.runDue(ctx)
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the dispatch never entered the gated Finish")
	}
	// The atomic tail must own the operation lock across the generation recheck and the Finish write: the
	// change hook's Pause and reconcile's Arm take the same lock, so the off→on sequence cannot interleave.
	if s.opMu.TryLock() {
		s.opMu.Unlock()
		t.Fatal("the Finish tail must hold s.opMu across the off-generation recheck and the Finish write")
	}
	firstRunID := memScheduleRow(t, mem, key).RunID
	if firstRunID == "" {
		t.Fatal("the gated row must still carry the claimed run id")
	}

	// The exact verifier reproduction sequence (advance the clock one minute, disable, enable, reconcile) runs
	// in a driver goroutine because with the fence the disable hook blocks on opMu until the gated tail releases.
	// Release the gate immediately so the bounded Finish write lands and the serialized transition completes.
	toggleErr := make(chan error, 1)
	go func() {
		clk.advance(time.Minute)
		if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
			toggleErr <- err
			return
		}
		if err := h.extensions.reg.SetEnabled(ctx, id, true, "test"); err != nil {
			toggleErr <- err
			return
		}
		s.reconcile(ctx)
		toggleErr <- nil
	}()
	close(gate.release)
	select {
	case err := <-toggleErr:
		if err != nil {
			t.Fatalf("off/on/reconcile sequence: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the disable→enable→reconcile sequence did not complete after releasing the Finish gate")
	}
	waitLong(t, "the fenced first dispatch to release its slot", func() bool { return s.scheduleInflight() == 0 })

	// The re-arm from the advanced clock (10:01) plus the 5-minute cadence is 10:06 and must win over the stale
	// finished+30 s (10:00:30) retry pointer; the discarded occurrence is cleared by the re-arm.
	wantDue := base.Add(time.Minute).Add(5 * time.Minute)
	row := memScheduleRow(t, mem, key)
	if !row.PausedAt.IsZero() {
		t.Fatalf("the re-armed row must be unpaused: %+v", row)
	}
	if !row.NextDue.Equal(wantDue) {
		t.Fatalf("after the off→on boundary next_due=%v, want the re-arm from now %v; the stale finished+30s pointer must not win",
			row.NextDue, wantDue)
	}
	if row.RunID != "" || row.Attempt != 0 {
		t.Fatalf("the discarded run must not stay open after the re-arm: run=%q attempt=%d", row.RunID, row.Attempt)
	}

	// The re-armed pointer is due at 10:06; the next pass must dispatch a FRESH run id at attempt 1, never
	// attempt 2 of the discarded run.
	clk.advance(5 * time.Minute)
	s.runDue(ctx)
	row = waitScheduleRowRecords(t, s, mem, key, 2)
	callMu.Lock()
	gotCalls := append([]wire.ScheduleRunParams(nil), calls...)
	callMu.Unlock()
	if len(gotCalls) != 2 {
		t.Fatalf("schedule.run calls = %d, want 2 (the discarded attempt 1 and the fresh re-armed attempt 1)", len(gotCalls))
	}
	if string(gotCalls[0].Run) != firstRunID || gotCalls[0].Attempt != 1 {
		t.Fatalf("first call = run %q attempt %d, want the discarded run %s attempt 1",
			gotCalls[0].Run, gotCalls[0].Attempt, firstRunID)
	}
	if string(gotCalls[1].Run) == firstRunID || gotCalls[1].Attempt != 1 {
		t.Fatalf("the re-armed occurrence must be a fresh run at attempt 1, got run %q attempt %d (discarded run %s)",
			gotCalls[1].Run, gotCalls[1].Attempt, firstRunID)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 2 {
		t.Fatalf("history = %s, want the two attempt-1 records", row.Runs)
	}
	if string(recs[0].Run) != gotCalls[1].Run || recs[0].Attempt != 1 ||
		recs[0].Status != extwire.ExtensionScheduleRunStatusOk {
		t.Fatalf("newest record = %+v, want the fresh re-armed run ok attempt 1", recs[0])
	}
	if recs[1].Run != extwire.ExtensionScheduleRunID(firstRunID) || recs[1].Attempt != 1 ||
		recs[1].Status != extwire.ExtensionScheduleRunStatusInterrupted {
		t.Fatalf("older record = %+v, want the discarded run interrupted attempt 1", recs[1])
	}
}
