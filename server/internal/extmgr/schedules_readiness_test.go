package extmgr

// Readiness tri-state and no-catch-up regressions for the extension schedule loop (#13402, PR #23098).
//
// The setup-readiness answer (Registry.MissingWithReadError, which may read secrets) is tri-state:
// ready, definitively not ready (a concrete missing answer) and unknown (a transient store/read error).
// The definitive schedule identity — the manifest's declared contribution keys with their trigger and
// installed_at, after the extension-level enabled/problem/protocol gates and the effective manifest's
// contribution switches — is derived independently of that readiness read. These tests pin:
//
//   - TestScheduleReadinessUnknownKeepsDurableRetry: a one-shot secret-store error during the post-call
//     readiness read used to look like a non-empty Registry.Missing (not runnable), so planFinish dropped the
//     durable retry and Finish cleared run_id/attempt. Readiness is now tri-state; unknown keeps the durable
//     occurrence open and the next due claim re-dispatches the same run id at attempt 2.
//   - TestScheduleReadinessUnknownBlocksPreCallClaim: an unknown readiness answer at the runDue fence skips the
//     claim entirely (no call, no row mutation, no pause/close) and dispatch proceeds once readiness recovers.
//   - TestScheduleReconcileUnknownReadinessLeavesRowsUntouched: reconcile must not pause or re-arm rows of an
//     extension whose readiness read failed transiently; the next healthy reconcile rebinds.
//   - TestScheduleOffOnDuringReadinessOutageRearmsFromNow: an off→on contribution pair that completes while the
//     readiness store is failing still leaves durable pause/generation evidence derived from the manifest
//     identity, so recovery re-arms from the recovery instant instead of reusing a stale overdue next_due and
//     immediately catching the old occurrence up (the round-2 blocking data-correctness finding).

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// scheduleFlakySecretStore wraps the in-memory extension store and injects transient ExtensionSecrets failures.
// failN fails the next failN reads (one-shot regression); failAll fails every read while armed (unknown fence and
// reconcile tests). The underlying store keeps the fixture's healthy answer once the failures are consumed.
type scheduleFlakySecretStore struct {
	*extensionStore
	mu      sync.Mutex
	failN   int
	failAll bool
	failMsg string
}

func (s *scheduleFlakySecretStore) ExtensionSecrets(ctx context.Context, id string) (map[string]string, error) {
	s.mu.Lock()
	switch {
	case s.failAll:
		msg := s.failMsg
		s.mu.Unlock()
		if msg == "" {
			msg = "temporary readiness read failure"
		}
		return nil, errors.New(msg)
	case s.failN > 0:
		s.failN--
		msg := s.failMsg
		s.mu.Unlock()
		if msg == "" {
			msg = "temporary readiness read failure"
		}
		return nil, errors.New(msg)
	}
	s.mu.Unlock()
	return s.extensionStore.ExtensionSecrets(ctx, id)
}

func (s *scheduleFlakySecretStore) armOne() {
	s.mu.Lock()
	s.failN = 1
	s.mu.Unlock()
}

func (s *scheduleFlakySecretStore) armAll() {
	s.mu.Lock()
	s.failAll = true
	s.mu.Unlock()
}

func (s *scheduleFlakySecretStore) disarm() {
	s.mu.Lock()
	s.failAll = false
	s.failN = 0
	s.mu.Unlock()
}

// newReadinessScheduler builds a Manager whose registry secret store is the flaky wrapper, starts the extensions
// registry and installs/binds a durable every-5 schedule fixture. The flaky store starts healthy.
func newReadinessScheduler(t *testing.T, id, schedulesJSON string) (*Manager, *scheduler, *memScheduleStore, *scheduleTestClock, *scheduleFlakySecretStore, db.ExtensionScheduleKey) {
	t.Helper()
	h := newTestManager(t)
	flaky := &scheduleFlakySecretStore{extensionStore: newExtensionStore()}
	h.store = flaky
	h.opts.Lang = func() i18n.Lang { return i18n.En }
	h.opts.Timezone = func() string { return "UTC" }
	startTestExtensions(t, h)
	s, mem, clk := newTestScheduleScheduler(t, h)
	key := bindScheduleFixture(t, h, s, id, schedulesJSON, scheduleRunFixtureOpts{})
	return h, s, mem, clk, flaky, key
}

// TestScheduleReadinessUnknownKeepsDurableRetry is the one-shot readiness-error regression: the attempt-1 call
// returns an unknown interruption while the post-call readiness read hits a transient secret-store error. The
// durable occurrence must stay open with its same run id and attempt 1 and a scheduled retry; after the error is
// consumed and the retry delay passes, runDue dispatches the same run id at attempt 2 and it succeeds.
func TestScheduleReadinessUnknownKeepsDurableRetry(t *testing.T) {
	_, s, mem, clk, flaky, key := newReadinessScheduler(t, "sched-ready-retry",
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`)
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	var calls atomic.Int32
	s.call = func(_ context.Context, _ *hubExtension, p wire.ScheduleRunParams) error {
		n := calls.Add(1)
		if n == 1 {
			// Arm the one-shot readiness failure so the post-call finalize read observes unknown.
			flaky.armOne()
			if p.Attempt != 1 || p.Run == "" {
				t.Fatalf("attempt-1 params = %+v", p)
			}
			return errors.New("interrupted transport")
		}
		if p.Attempt != 2 {
			t.Fatalf("retry params attempt = %d, want 2 (run %s)", p.Attempt, p.Run)
		}
		return nil
	}

	s.runDue(context.Background())
	row := waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("attempt-1 calls = %d, want 1", calls.Load())
	}
	if row.RunID == "" || row.Attempt != 1 {
		t.Fatalf("unknown readiness must retain the durable occurrence (run id/attempt 1): %+v", row)
	}
	runID := row.RunID
	if want := base.Add(scheduleRetryAfter); !row.NextDue.Equal(want) {
		t.Fatalf("retry next_due = %v, want %v", row.NextDue, want)
	}
	if row.LeaseToken != "" {
		t.Fatalf("the fenced finish must release the lease: %+v", row)
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusInterrupted || recs[0].Attempt != 1 {
		t.Fatalf("attempt-1 record = %s", row.Runs)
	}

	// Readiness recovered (the one-shot error was consumed); the retry delay has passed.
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

// TestScheduleReadinessUnknownBlocksPreCallClaim proves unknown readiness at the runDue fence blocks the claim:
// no schedule.run call, no lease, no occurrence and the forced due pointer is untouched. Once the store recovers
// the same due occurrence is claimed and runs.
func TestScheduleReadinessUnknownBlocksPreCallClaim(t *testing.T) {
	_, s, mem, clk, flaky, key := newReadinessScheduler(t, "sched-ready-block",
		`[{"id":"job","title":"Job","every_minutes":5,"durable":true}]`)
	base := clk.now()
	forceMemScheduleNextDue(mem, key, base)

	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}

	flaky.armAll()
	s.runDue(context.Background())
	if calls.Load() != 0 {
		t.Fatalf("unknown readiness authorized %d pre-call dispatch(es)", calls.Load())
	}
	if got := s.scheduleInflight(); got != 0 {
		t.Fatalf("unknown readiness left %d run slot(s) reserved", got)
	}
	row := memScheduleRow(t, mem, key)
	if row.RunID != "" || row.LeaseToken != "" || memScheduleRecordCount(t, row) != 0 {
		t.Fatalf("the blocked claim must leave the row untouched: %+v", row)
	}
	if !row.NextDue.Equal(base) {
		t.Fatalf("the due pointer moved while readiness unknown: next_due=%v want %v", row.NextDue, base)
	}

	flaky.disarm()
	s.runDue(context.Background())
	row = waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("after recovery calls = %d, want 1", calls.Load())
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
		t.Fatalf("the recovered occurrence record = %s", row.Runs)
	}
}

// TestScheduleReconcileUnknownReadinessLeavesRowsUntouched pins the reconcile half of tri-state readiness: while
// the readiness store fails, reconcile must neither arm nor pause the extension's rows (the healthy row stays
// unpaused with its armed next_due); after recovery the next reconcile rebinds the job.
func TestScheduleReconcileUnknownReadinessLeavesRowsUntouched(t *testing.T) {
	_, s, mem, clk, flaky, key := newReadinessScheduler(t, "sched-ready-reconcile",
		`[{"id":"job","title":"Job","every_minutes":5}]`)
	armedDue := clk.now().Add(5 * time.Minute)
	if row := memScheduleRow(t, mem, key); !row.NextDue.Equal(armedDue) || !row.PausedAt.IsZero() {
		t.Fatalf("precondition: the fixture reconcile armed the row from now+5m: %+v", row)
	}

	flaky.armAll()
	s.reconcile(context.Background())
	row := memScheduleRow(t, mem, key)
	if !row.PausedAt.IsZero() {
		t.Fatalf("unknown readiness must not pause the healthy row: %+v", row)
	}
	if !row.NextDue.Equal(armedDue) {
		t.Fatalf("unknown readiness must not rewrite next_due: %v want %v", row.NextDue, armedDue)
	}

	flaky.disarm()
	s.reconcile(context.Background())
	if epoch := scheduleBoundEpoch(t, s, key); epoch == 0 {
		t.Fatal("the healthy reconcile after recovery must rebind the job at a non-zero epoch")
	}
	row = memScheduleRow(t, mem, key)
	if !row.PausedAt.IsZero() || !row.NextDue.Equal(clk.now().Add(5*time.Minute)) {
		t.Fatalf("the recovered reconcile must keep the armed row: %+v", row)
	}
}

// TestScheduleOffOnDuringReadinessOutageRearmsFromNow reproduces the round-2 blocking data-correctness regression
// on PR #23098. The readiness store fails (unknown) while the row carries a forced stale overdue pointer
// (10:04:59 against a 10:05 clock); the owner switches the job's contribution off and back on inside that outage.
// The off transition is proven from the effective manifest identity (the switched-off item is removed by
// Manifest.Without) and must still write the durable pause and bump the off generation even though setup
// readiness is unknown. The on transition leaves the row paused; after readiness recovers the reconcile re-arms
// from the recovery instant (10:05 + 5m = 10:10:00), so the stale overdue occurrence is never caught up.
//
// Reverting the manifest-identity derivation (so an unknown readiness walk contributes no identities and settleOff
// skips the extension's rows) makes the off assertion fail: the row stays unpaused at the stale pointer with no
// generation evidence, and the recovered reconcile reuses it for an immediate catch-up call.
func TestScheduleOffOnDuringReadinessOutageRearmsFromNow(t *testing.T) {
	h, s, mem, clk, flaky, key := newReadinessScheduler(t, "sched-ready-offon",
		`[{"id":"job","title":"Job","every_minutes":5}]`)
	ctx := context.Background()
	const extID = "sched-ready-offon"
	const contrib = "job"

	// The fixture reconcile armed at the frozen 10:00 clock with next_due 10:05. Advance to 10:05 and force the
	// stale overdue second the verifier's regression used (10:04:59).
	clk.advance(5 * time.Minute)
	staleDue := clk.now().Add(-time.Second)
	forceMemScheduleNextDue(mem, key, staleDue)

	// The setup-readiness store is down for every read.
	flaky.armAll()

	// A reconcile during the outage leaves the still-declared, unchanged row at its stale pointer (no guessed
	// pause and no re-arm).
	s.reconcile(ctx)
	if row := memScheduleRow(t, mem, key); !row.PausedAt.IsZero() || !row.NextDue.Equal(staleDue) {
		t.Fatalf("unknown readiness must leave the unchanged row at its stale pointer: %+v", row)
	}

	// Switch the contribution OFF during the outage. The effective manifest no longer declares the job, so the
	// synchronous Change hook's settle pass must pause the row durably and record the off generation.
	if err := h.extensions.reg.SetContribution(ctx, extID, "schedules", contrib, false, "test"); err != nil {
		t.Fatal(err)
	}
	row := memScheduleRow(t, mem, key)
	if row.PausedAt.IsZero() {
		t.Fatalf("off during a readiness outage must durably pause the proven-absent row: %+v", row)
	}
	if !row.NextDue.IsZero() {
		t.Fatalf("the durable pause must clear next_due: %+v", row)
	}
	if gen := s.offGenOf(key); gen == 0 {
		t.Fatal("the off transition during the outage must bump the off generation")
	}
	if !s.settled(key) {
		t.Fatal("the pause write must settle the off generation")
	}

	// Switch the contribution back ON while readiness is still unknown. The restored manifest identity matches
	// the paused row, so the hook must leave the durable pause in place (it never arms); no catch-up is possible.
	if err := h.extensions.reg.SetContribution(ctx, extID, "schedules", contrib, true, "test"); err != nil {
		t.Fatal(err)
	}
	row = memScheduleRow(t, mem, key)
	if row.PausedAt.IsZero() {
		t.Fatalf("the on transition during the outage must not clear the durable pause: %+v", row)
	}

	// Readiness recovers; the next reconcile sees the paused, wanted job and re-arms from the current instant.
	flaky.disarm()
	s.reconcile(ctx)
	row = memScheduleRow(t, mem, key)
	if !row.PausedAt.IsZero() {
		t.Fatalf("the recovery reconcile must arm the re-enabled job (clear pause): %+v", row)
	}
	wantDue := clk.now().Add(5 * time.Minute)
	if !row.NextDue.Equal(wantDue) {
		t.Fatalf("off→on during outage must re-arm from now: next_due=%v want=%v (stale pointer %v)",
			row.NextDue, wantDue, staleDue)
	}

	// The re-armed occurrence is five minutes in the future at the frozen clock: runDue must not claim it, and
	// the stale overdue occurrence must not be caught up. A counting transport replaces the real fixture call.
	var calls atomic.Int32
	s.call = func(context.Context, *hubExtension, wire.ScheduleRunParams) error {
		calls.Add(1)
		return nil
	}
	s.runDue(ctx)
	if calls.Load() != 0 {
		t.Fatalf("the re-armed future occurrence produced %d call(s) at the recovery instant (catch-up)", calls.Load())
	}
	if row := memScheduleRow(t, mem, key); row.LeaseToken != "" || row.RunID != "" || memScheduleRecordCount(t, row) != 0 {
		t.Fatalf("the future re-armed row must not be claimed: %+v", row)
	}

	// At the re-armed due instant (10:10:00) the job runs exactly once at attempt 1 with an ok record.
	clk.advance(5 * time.Minute)
	s.runDue(ctx)
	row = waitScheduleRowRecords(t, s, mem, key, 1)
	if calls.Load() != 1 {
		t.Fatalf("at the re-armed due time calls = %d, want 1", calls.Load())
	}
	recs := scheduleDecodeRecords(t, row.Runs)
	if len(recs) != 1 || recs[0].Status != extwire.ExtensionScheduleRunStatusOk || recs[0].Attempt != 1 {
		t.Fatalf("the re-armed occurrence record = %s", row.Runs)
	}
}
