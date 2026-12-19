package jobrunner_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/jobrunner"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start.UTC()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

type fakeOnCallProcess struct {
	mu         sync.Mutex
	eligible   bool
	running    bool
	starts     int
	dispatched []jobrunner.ClaimedJob
	handler    func(ctx context.Context, claimed jobrunner.ClaimedJob) (jobrunner.Outcome, error)
}

func newIdleHubOnCall() *fakeOnCallProcess {
	return &fakeOnCallProcess{
		eligible: true,
		running:  false,
	}
}

func (p *fakeOnCallProcess) IsHubOnCall(_ contract.ModuleExtensionID, _ string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.eligible
}

func (p *fakeOnCallProcess) DispatchJob(ctx context.Context, claimed jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
	p.mu.Lock()
	if !p.eligible {
		p.mu.Unlock()
		return jobrunner.UnknownOutcome(), jobrunner.ErrTargetUnavailable
	}
	if !p.running {
		p.running = true
		p.starts++
	}
	p.dispatched = append(p.dispatched, claimed)
	fn := p.handler
	p.mu.Unlock()

	defer func() {
		// Simulate on_call process returning to idle once the call finishes.
		p.mu.Lock()
		p.running = false
		p.mu.Unlock()
	}()

	if fn != nil {
		return fn(ctx, claimed)
	}
	return jobrunner.AckOutcome(), nil
}

func (p *fakeOnCallProcess) stats() (starts int, running bool, dispatched []jobrunner.ClaimedJob) {
	p.mu.Lock()
	defer p.mu.Unlock()
	copied := make([]jobrunner.ClaimedJob, len(p.dispatched))
	copy(copied, p.dispatched)
	return p.starts, p.running, copied
}

type interceptStore struct {
	inner      jobrunner.Store
	afterClaim func(claimed jobrunner.ClaimedJob)
}

func (s *interceptStore) NextPendingDue(ctx context.Context, ext contract.ModuleExtensionID, key string) (time.Time, bool, error) {
	return s.inner.NextPendingDue(ctx, ext, key)
}

func (s *interceptStore) ClaimDue(ctx context.Context, ext contract.ModuleExtensionID, key, ownerRun string, leaseSeconds int, now time.Time) (jobrunner.ClaimedJob, bool, error) {
	claimed, ok, err := s.inner.ClaimDue(ctx, ext, key, ownerRun, leaseSeconds, now)
	if err == nil && ok && s.afterClaim != nil {
		s.afterClaim(claimed)
	}
	return claimed, ok, err
}

func (s *interceptStore) Settle(ctx context.Context, claimed jobrunner.ClaimedJob, outcome jobrunner.Outcome, now time.Time) error {
	return s.inner.Settle(ctx, claimed, outcome, now)
}

func (s *interceptStore) ReleaseUnstarted(ctx context.Context, claimed jobrunner.ClaimedJob, now time.Time) error {
	return s.inner.ReleaseUnstarted(ctx, claimed, now)
}

func (s *interceptStore) FenceRun(ctx context.Context, ext contract.ModuleExtensionID, activeRun string) error {
	return s.inner.FenceRun(ctx, ext, activeRun)
}

func mustDeclareQueue(t *testing.T, r *jobrunner.Runner, ext contract.ModuleExtensionID, key string, dispatch bool, leaseSeconds int) {
	t.Helper()
	decl, err := jobrunner.NewQueueDeclaration(ext, key, dispatch, leaseSeconds, 1, jobrunner.TargetHubOnCall)
	if err != nil {
		t.Fatalf("NewQueueDeclaration(%q, %q) error = %v", ext, key, err)
	}
	if err := r.DeclareQueue(decl); err != nil {
		t.Fatalf("DeclareQueue(%q, %q) error = %v", ext, key, err)
	}
}

func TestDueJobStartsIdleOnCallProcess(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	store := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()
	ext := contract.ModuleExtensionID("worker-ext")

	runner := jobrunner.NewRunner(store, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-1"))
	// Runner starts disabled by default even if a queue is declared.
	mustDeclareQueue(t, runner, ext, "queue/work", true, 30)

	dueAt := t0.Add(15 * time.Second)
	jobKey, err := store.Enqueue(t.Context(), ext, "queue/work", "order-1", []byte("payload-1"), dueAt.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}

	// Disabled runner dispatches nothing even after the due instant.
	clock.Advance(20 * time.Second)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("disabled RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, _ := proc.stats(); starts != 0 {
		t.Fatalf("disabled runner started idle process %d times, want 0", starts)
	}

	// Rewind to t0, enable runner + extension, verify no early start before dueAt.
	clock = newFakeClock(t0)
	runner = jobrunner.NewRunner(store, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-1"))
	runner.SetEnabled(true)
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("EnableExtension() error = %v", err)
	}
	mustDeclareQueue(t, runner, ext, "queue/work", true, 30)

	nextWake, hasWake, err := runner.NextWake(t.Context())
	if err != nil || !hasWake || !nextWake.Equal(dueAt) {
		t.Fatalf("NextWake() = (%v, %v, %v), want (%v, true, nil)", nextWake, hasWake, err, dueAt)
	}
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("pre-due RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, running, _ := proc.stats(); starts != 0 || running {
		t.Fatalf("pre-due process stats = (starts=%d, running=%v), want idle", starts, running)
	}

	// Advance injected clock to dueAt: idle on_call process starts and completes the job.
	clock.Advance(15 * time.Second)
	n, err := runner.RunOnce(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("due RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	starts, running, dispatched := proc.stats()
	if starts != 1 || running || len(dispatched) != 1 {
		t.Fatalf("post-dispatch stats = (starts=%d, running=%v, count=%d), want (1, false, 1)", starts, running, len(dispatched))
	}
	gotPayload, err := base64.StdEncoding.DecodeString(dispatched[0].Job().Data)
	if err != nil || string(gotPayload) != "payload-1" || dispatched[0].Job().ID != jobKey || dispatched[0].Job().Dedup != "order-1" {
		t.Fatalf("dispatched job = %+v (payload=%q, err=%v), want id=%q dedup=order-1 payload=payload-1", dispatched[0].Job(), gotPayload, err, jobKey)
	}
	view, ok := store.InspectJob(ext, "queue/work", jobKey, clock.Now())
	if !ok || view.State != "completed" || view.Attempts != 1 || view.Lease != "" || view.LeaseUntil != 0 {
		t.Fatalf("stored job after ack = (%+v, %v), want completed with cleared lease", view, ok)
	}

	// Subsequent pass does not wake the idle process again.
	clock.Advance(30 * time.Second)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("second RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, _ := proc.stats(); starts != 1 {
		t.Fatalf("idle process restarted unexpectedly: starts=%d, want 1", starts)
	}

	// Non-hub / machine-only targets are never dispatched in V1.
	if _, err := jobrunner.NewQueueDeclaration(ext, "queue/node", true, 30, 1, "node"); !errors.Is(err, jobrunner.ErrUnsupportedTarget) {
		t.Fatalf("NewQueueDeclaration(node) error = %v, want ErrUnsupportedTarget", err)
	}
}

func TestUndeclaredQueueRemainsPullOnly(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	store := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()
	ext := contract.ModuleExtensionID("pull-ext")

	runner := jobrunner.NewRunner(store, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-pull"))
	runner.SetEnabled(true)
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("EnableExtension() error = %v", err)
	}
	// Explicitly declare queue/explicit-off with dispatch=false; leave queue/undeclared undeclared.
	mustDeclareQueue(t, runner, ext, "queue/explicit-off", false, 30)

	idUndeclared, err := store.Enqueue(t.Context(), ext, "queue/undeclared", "pull-1", []byte("a"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(undeclared) error = %v", err)
	}
	idExplicitOff, err := store.Enqueue(t.Context(), ext, "queue/explicit-off", "pull-2", []byte("b"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(explicit-off) error = %v", err)
	}

	clock.Advance(5 * time.Second)
	if _, hasWake, err := runner.NextWake(t.Context()); err != nil || hasWake {
		t.Fatalf("NextWake() = (hasWake=%v, err=%v), want (false, nil)", hasWake, err)
	}
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, dispatched := proc.stats(); starts != 0 || len(dispatched) != 0 {
		t.Fatalf("pull-only queues woke process: starts=%d dispatched=%d", starts, len(dispatched))
	}

	// Both jobs stay pending and remain claimable through standard pull-only storage.queue.claim.
	for _, tc := range []struct {
		key string
		id  string
	}{
		{key: "queue/undeclared", id: idUndeclared},
		{key: "queue/explicit-off", id: idExplicitOff},
	} {
		view, ok := store.InspectJob(ext, tc.key, tc.id, clock.Now())
		if !ok || view.State != "pending" || view.Attempts != 0 {
			t.Fatalf("%s job before pull = (%+v, %v), want pending with 0 attempts", tc.key, view, ok)
		}
		claimed, ok, err := store.PullClaim(t.Context(), ext, tc.key, "guest-pull-run", 30, clock.Now())
		if err != nil || !ok || claimed.ID != tc.id || claimed.State != "leased" {
			t.Fatalf("PullClaim(%s) = (%+v, %v, %v), want leased %s", tc.key, claimed, ok, err, tc.id)
		}
	}
}

func TestDedupAcrossManagerRestart(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	ext := contract.ModuleExtensionID("restart-ext")

	store1 := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()

	// Manager 1 dispatches due job J1 (dedup "msg-1") while J2 ("msg-2") is scheduled later.
	mgr1 := jobrunner.NewRunner(store1, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-1"))
	mgr1.SetEnabled(true)
	if _, err := mgr1.EnableExtension(ext); err != nil {
		t.Fatalf("mgr1 EnableExtension() error = %v", err)
	}
	mustDeclareQueue(t, mgr1, ext, "queue/outbox", true, 30)

	j1, err := store1.Enqueue(t.Context(), ext, "queue/outbox", "msg-1", []byte("hello-1"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(J1) error = %v", err)
	}
	j2Due := t0.Add(30 * time.Second)
	j2, err := store1.Enqueue(t.Context(), ext, "queue/outbox", "msg-2", []byte("hello-2"), j2Due.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(J2) error = %v", err)
	}

	if n, err := mgr1.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("mgr1 RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	mgr1.SetEnabled(false)

	// Persist and restore storage state into a brand-new manager process (Manager 2).
	snap, err := store1.Snapshot(ext)
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	store2 := jobrunner.NewStateStore()
	if err := store2.Restore(ext, snap); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}

	clock.Advance(5 * time.Second)
	mgr2 := jobrunner.NewRunner(store2, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-2"))
	mgr2.SetEnabled(true)
	if _, err := mgr2.EnableExtension(ext); err != nil {
		t.Fatalf("mgr2 EnableExtension() error = %v", err)
	}
	if err := mgr2.FencePreviousRuns(t.Context(), ext); err != nil {
		t.Fatalf("FencePreviousRuns() error = %v", err)
	}
	mustDeclareQueue(t, mgr2, ext, "queue/outbox", true, 30)

	// Re-enqueue the same dedup key after restart: must deduplicate to J1 and never re-dispatch.
	j1Again, err := store2.Enqueue(t.Context(), ext, "queue/outbox", "msg-1", []byte("hello-1"), t0.UnixMilli(), clock.Now())
	if err != nil || j1Again != j1 {
		t.Fatalf("post-restart Enqueue(msg-1) = (%q, %v), want deduped %q", j1Again, err, j1)
	}
	if n, err := mgr2.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("mgr2 RunOnce(before J2 due) = (%d, %v), want (0, nil)", n, err)
	}

	// Advance to J2 due time: Manager 2 dispatches J2 once.
	clock.Advance(25 * time.Second)
	if n, err := mgr2.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("mgr2 RunOnce(at J2 due) = (%d, %v), want (1, nil)", n, err)
	}

	// Simulate crash mid-lease for J3: Manager 2 claims J3 without settling, then restarts as Manager 3.
	j3, err := store2.Enqueue(t.Context(), ext, "queue/outbox", "msg-3", []byte("hello-3"), clock.Now().UnixMilli(), clock.Now())
	if err != nil {
		t.Fatalf("Enqueue(J3) error = %v", err)
	}
	if _, ok, err := store2.ClaimDue(t.Context(), ext, "queue/outbox", mgr2.Owner(), 30, clock.Now()); err != nil || !ok {
		t.Fatalf("simulate mid-flight ClaimDue(J3) = (%v, %v), want claimed", ok, err)
	}
	mgr2.SetEnabled(false)

	snap2, err := store2.Snapshot(ext)
	if err != nil {
		t.Fatalf("Snapshot(2) error = %v", err)
	}
	store3 := jobrunner.NewStateStore()
	if err := store3.Restore(ext, snap2); err != nil {
		t.Fatalf("Restore(3) error = %v", err)
	}

	mgr3 := jobrunner.NewRunner(store3, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-3"))
	mgr3.SetEnabled(true)
	if _, err := mgr3.EnableExtension(ext); err != nil {
		t.Fatalf("mgr3 EnableExtension() error = %v", err)
	}
	if err := mgr3.FencePreviousRuns(t.Context(), ext); err != nil {
		t.Fatalf("mgr3 FencePreviousRuns() error = %v", err)
	}
	mustDeclareQueue(t, mgr3, ext, "queue/outbox", true, 30)

	clock.Advance(60 * time.Second)
	if n, err := mgr3.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("mgr3 RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	j3State, ok := store3.StoredJobState(ext, "queue/outbox", j3)
	if !ok || j3State != "unknown" {
		t.Fatalf("J3 state after restart fence = (%q, %v), want unknown", j3State, ok)
	}

	_, _, dispatched := proc.stats()
	counts := map[string]int{}
	for _, item := range dispatched {
		counts[item.Job().ID]++
	}
	if len(dispatched) != 2 || counts[j1] != 1 || counts[j2] != 1 || counts[j3] != 0 {
		t.Fatalf("dispatch counts across restarts = %v (total=%d), want J1=1 J2=1 J3=0", counts, len(dispatched))
	}
}

func TestTwoManagersDispatchOneJobOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	store := jobrunner.NewStateStore()
	ext := contract.ModuleExtensionID("shared-ext")

	var totalCalls atomic.Int64
	var seenMu sync.Mutex
	seen := map[string]int{}
	newTarget := func() *fakeOnCallProcess {
		p := newIdleHubOnCall()
		p.handler = func(_ context.Context, claimed jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
			totalCalls.Add(1)
			seenMu.Lock()
			seen[claimed.Job().ID]++
			seenMu.Unlock()
			return jobrunner.AckOutcome(), nil
		}
		return p
	}

	mgrA := jobrunner.NewRunner(store, newTarget(), jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-a"))
	mgrB := jobrunner.NewRunner(store, newTarget(), jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-b"))
	for _, mgr := range []*jobrunner.Runner{mgrA, mgrB} {
		mgr.SetEnabled(true)
		if _, err := mgr.EnableExtension(ext); err != nil {
			t.Fatalf("EnableExtension() error = %v", err)
		}
		mustDeclareQueue(t, mgr, ext, "queue/jobs", true, 30)
	}

	const rounds = 12
	for i := 0; i < rounds; i++ {
		now := clock.Advance(time.Second)
		dedup := fmt.Sprintf("single-job-%02d", i)
		jobKey, err := store.Enqueue(t.Context(), ext, "queue/jobs", dedup, []byte(dedup), now.UnixMilli(), now)
		if err != nil {
			t.Fatalf("round %d Enqueue() error = %v", i, err)
		}

		start := make(chan struct{})
		type result struct {
			n   int
			err error
		}
		resCh := make(chan result, 2)
		var wg sync.WaitGroup
		for _, mgr := range []*jobrunner.Runner{mgrA, mgrB} {
			wg.Add(1)
			go func(r *jobrunner.Runner) {
				defer wg.Done()
				<-start
				n, runErr := r.RunOnce(t.Context())
				resCh <- result{n: n, err: runErr}
			}(mgr)
		}
		close(start)
		wg.Wait()
		close(resCh)

		sum := 0
		for r := range resCh {
			if r.err != nil {
				t.Fatalf("round %d RunOnce() error = %v", i, r.err)
			}
			sum += r.n
		}
		if sum != 1 {
			t.Fatalf("round %d total dispatches across two managers = %d, want 1", i, sum)
		}
		view, ok := store.InspectJob(ext, "queue/jobs", jobKey, clock.Now())
		if !ok || view.State != "completed" || view.Attempts != 1 {
			t.Fatalf("round %d final job = (%+v, %v), want completed with 1 attempt", i, view, ok)
		}
	}

	if got := totalCalls.Load(); got != rounds {
		t.Fatalf("total target calls = %d, want %d", got, rounds)
	}
	seenMu.Lock()
	defer seenMu.Unlock()
	if len(seen) != rounds {
		t.Fatalf("distinct jobs seen = %d, want %d", len(seen), rounds)
	}
	for id, count := range seen {
		if count != 1 {
			t.Fatalf("job %q dispatched %d times, want 1", id, count)
		}
	}
}

func TestUnknownLeaseNeverAutoReplays(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	store := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()
	ext := contract.ModuleExtensionID("safe-ext")

	runner := jobrunner.NewRunner(store, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-safe"))
	runner.SetEnabled(true)
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("EnableExtension() error = %v", err)
	}
	mustDeclareQueue(t, runner, ext, "queue/writes", true, 30)

	// Case 1: An expired lease transitions durably to unknown and never auto-replays.
	jExpired, err := store.Enqueue(t.Context(), ext, "queue/writes", "write-expired", []byte("w1"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(expired) error = %v", err)
	}
	if _, ok, err := store.PullClaim(t.Context(), ext, "queue/writes", "prior-worker", 10, t0); err != nil || !ok {
		t.Fatalf("PullClaim(expired) = (%v, %v), want true", ok, err)
	}
	clock.Advance(11 * time.Second)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce(expired lease) = (%d, %v), want (0, nil)", n, err)
	}
	if state, ok := store.StoredJobState(ext, "queue/writes", jExpired); !ok || state != "unknown" {
		t.Fatalf("expired lease stored state = (%q, %v), want unknown", state, ok)
	}
	clock.Advance(time.Hour)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce(+1h after expiry) = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, _ := proc.stats(); starts != 0 {
		t.Fatalf("expired lease woke process %d times, want 0", starts)
	}

	// Case 2: A pre-existing unknown job is never picked up.
	jUnknown, err := store.Enqueue(t.Context(), ext, "queue/writes", "write-unknown", []byte("w2"), clock.Now().UnixMilli(), clock.Now())
	if err != nil {
		t.Fatalf("Enqueue(unknown) error = %v", err)
	}
	if _, ok, err := store.PullClaim(t.Context(), ext, "queue/writes", "dead-worker", 30, clock.Now()); err != nil || !ok {
		t.Fatalf("PullClaim(unknown) = (%v, %v), want true", ok, err)
	}
	if err := store.FenceRun(t.Context(), ext, "replacement-worker"); err != nil {
		t.Fatalf("FenceRun() error = %v", err)
	}
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce(unknown job) = (%d, %v), want (0, nil)", n, err)
	}
	if state, ok := store.StoredJobState(ext, "queue/writes", jUnknown); !ok || state != "unknown" {
		t.Fatalf("unknown job stored state = (%q, %v), want unknown", state, ok)
	}

	// Case 3: Uncertain RPC failure freezes the job as unknown and never replays.
	jFail, err := store.Enqueue(t.Context(), ext, "queue/writes", "write-uncertain", []byte("w3"), clock.Now().UnixMilli(), clock.Now())
	if err != nil {
		t.Fatalf("Enqueue(fail) error = %v", err)
	}
	proc.mu.Lock()
	proc.handler = func(_ context.Context, _ jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
		return jobrunner.UnknownOutcome(), errors.New("connection dropped after request sent")
	}
	proc.mu.Unlock()
	if n, err := runner.RunOnce(t.Context()); err == nil || n != 1 {
		t.Fatalf("RunOnce(uncertain failure) = (%d, %v), want (1, non-nil error)", n, err)
	}
	if state, ok := store.StoredJobState(ext, "queue/writes", jFail); !ok || state != "unknown" {
		t.Fatalf("failed job stored state = (%q, %v), want unknown", state, ok)
	}
	clock.Advance(10 * time.Minute)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce(after uncertain failure) = (%d, %v), want (0, nil)", n, err)
	}

	// Case 4: Lease expiring during a slow handler returning ack freezes unknown and never replays.
	jSlow, err := store.Enqueue(t.Context(), ext, "queue/writes", "write-slow", []byte("w4"), clock.Now().UnixMilli(), clock.Now())
	if err != nil {
		t.Fatalf("Enqueue(slow) error = %v", err)
	}
	proc.mu.Lock()
	proc.handler = func(_ context.Context, _ jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
		clock.Advance(31 * time.Second) // exceeds the 30s lease
		return jobrunner.AckOutcome(), nil
	}
	proc.mu.Unlock()
	if n, err := runner.RunOnce(t.Context()); !errors.Is(err, storage.ErrStale) || n != 1 {
		t.Fatalf("RunOnce(slow expired ack) = (%d, %v), want (1, ErrStale)", n, err)
	}
	if state, ok := store.StoredJobState(ext, "queue/writes", jSlow); !ok || state != "unknown" {
		t.Fatalf("slow expired job stored state = (%q, %v), want unknown", state, ok)
	}
	clock.Advance(time.Hour)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("RunOnce(after slow expiry) = (%d, %v), want (0, nil)", n, err)
	}

	_, _, dispatched := proc.stats()
	if len(dispatched) != 2 {
		t.Fatalf("total dispatches across all unknown/expired cases = %d, want 2 (only jFail and jSlow once each)", len(dispatched))
	}
}

func TestDisableFencesPendingDispatch(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	baseStore := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()
	ext := contract.ModuleExtensionID("fence-ext")

	var runner *jobrunner.Runner
	var disableAfterClaim atomic.Bool
	wrapped := &interceptStore{
		inner: baseStore,
		afterClaim: func(claimed jobrunner.ClaimedJob) {
			if disableAfterClaim.Swap(false) {
				runner.DisableExtension(claimed.Extension())
			}
		},
	}

	runner = jobrunner.NewRunner(wrapped, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-fence"))
	runner.SetEnabled(true)
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("EnableExtension() error = %v", err)
	}
	mustDeclareQueue(t, runner, ext, "queue/jobs", true, 30)

	j1, err := baseStore.Enqueue(t.Context(), ext, "queue/jobs", "fence-1", []byte("work-1"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(J1) error = %v", err)
	}

	// Sub-case A: Disable before tick prevents claim and keeps job pending.
	runner.DisableExtension(ext)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("disabled RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, _ := proc.stats(); starts != 0 {
		t.Fatalf("disabled extension woke process %d times, want 0", starts)
	}
	if view, ok := baseStore.InspectJob(ext, "queue/jobs", j1, clock.Now()); !ok || view.State != "pending" || view.Attempts != 0 {
		t.Fatalf("J1 after pre-tick disable = (%+v, %v), want pending attempts=0", view, ok)
	}

	// Sub-case B: Disable racing right after ClaimDue and before target invocation fences dispatch
	// and cleanly returns the unstarted lease to pending with 0 target calls.
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("re-EnableExtension() error = %v", err)
	}
	disableAfterClaim.Store(true)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("pre-call fenced RunOnce() = (%d, %v), want (0, nil)", n, err)
	}
	if starts, _, dispatched := proc.stats(); starts != 0 || len(dispatched) != 0 {
		t.Fatalf("pre-call disable still invoked target: starts=%d dispatched=%d", starts, len(dispatched))
	}
	if view, ok := baseStore.InspectJob(ext, "queue/jobs", j1, clock.Now()); !ok || view.State != "pending" || view.Attempts != 0 {
		t.Fatalf("J1 after pre-call disable fence = (%+v, %v), want pending attempts=0", view, ok)
	}

	// Sub-case C: Disable while a dispatch is in-flight cancels its context immediately,
	// freezes the started job as unknown (never auto-replayed on re-enable), and stops pending siblings.
	j2, err := baseStore.Enqueue(t.Context(), ext, "queue/jobs", "fence-2", []byte("work-2"), t0.Add(time.Second).UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue(J2) error = %v", err)
	}
	clock.Advance(2 * time.Second)

	started := make(chan struct{})
	canceled := make(chan struct{})
	proc.mu.Lock()
	proc.handler = func(ctx context.Context, _ jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return jobrunner.AckOutcome(), nil
	}
	proc.mu.Unlock()

	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("re-EnableExtension(in-flight) error = %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, runErr := runner.RunOnce(context.Background())
		done <- runErr
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight dispatch to start")
	}
	runner.DisableExtension(ext)
	select {
	case <-canceled:
	case <-time.After(5 * time.Second):
		t.Fatal("DisableExtension did not cancel in-flight dispatch context")
	}
	select {
	case runErr := <-done:
		if runErr != nil {
			t.Fatalf("in-flight fenced RunOnce() error = %v, want nil", runErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for fenced RunOnce to exit")
	}

	// J1 was invoked before disable -> must be frozen unknown; J2 was never claimed -> stays pending.
	if state, ok := baseStore.StoredJobState(ext, "queue/jobs", j1); !ok || state != "unknown" {
		t.Fatalf("in-flight J1 state after disable = (%q, %v), want unknown", state, ok)
	}
	if view, ok := baseStore.InspectJob(ext, "queue/jobs", j2, clock.Now()); !ok || view.State != "pending" || view.Attempts != 0 {
		t.Fatalf("sibling J2 after disable = (%+v, %v), want pending attempts=0", view, ok)
	}

	// Re-enable under a fresh generation: J1 (unknown) is never replayed, while pending J2 runs once.
	proc.mu.Lock()
	proc.handler = nil
	proc.mu.Unlock()
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("final re-EnableExtension() error = %v", err)
	}
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("post-reenable RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	if state, ok := baseStore.StoredJobState(ext, "queue/jobs", j1); !ok || state != "unknown" {
		t.Fatalf("J1 changed after re-enable: (%q, %v), want unknown", state, ok)
	}
	if view, ok := baseStore.InspectJob(ext, "queue/jobs", j2, clock.Now()); !ok || view.State != "completed" || view.Attempts != 1 {
		t.Fatalf("J2 after re-enable = (%+v, %v), want completed attempts=1", view, ok)
	}
}

func TestExplicitBoundedRetryPreservesIdentityAndWaitsUntilNotBefore(t *testing.T) {
	t0 := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := newFakeClock(t0)
	store := jobrunner.NewStateStore()
	proc := newIdleHubOnCall()
	ext := contract.ModuleExtensionID("retry-ext")

	runner := jobrunner.NewRunner(store, proc, jobrunner.WithClock(clock.Now), jobrunner.WithOwner("mgr-retry"))
	runner.SetEnabled(true)
	if _, err := runner.EnableExtension(ext); err != nil {
		t.Fatalf("EnableExtension() error = %v", err)
	}
	mustDeclareQueue(t, runner, ext, "queue/retry", true, 30)

	jobKey, err := store.Enqueue(t.Context(), ext, "queue/retry", "retry-1", []byte("try"), t0.UnixMilli(), t0)
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	retryAt := t0.Add(2 * time.Minute)
	var attempt int
	proc.handler = func(_ context.Context, claimed jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
		attempt++
		if attempt == 1 {
			return jobrunner.RetryOutcome(retryAt.UnixMilli()), nil
		}
		return jobrunner.AckOutcome(), nil
	}

	if n, err := runner.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("first RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	view, ok := store.InspectJob(ext, "queue/retry", jobKey, clock.Now())
	if !ok || view.State != "pending" || view.Attempts != 1 || view.NotBefore != retryAt.UnixMilli() {
		t.Fatalf("after explicit retry = (%+v, %v), want pending attempts=1 not_before=%d", view, ok, retryAt.UnixMilli())
	}

	// Not due yet at +1m.
	clock.Advance(time.Minute)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("early RunOnce() = (%d, %v), want (0, nil)", n, err)
	}

	// Due at +2m: second attempt completes.
	clock.Advance(time.Minute)
	if n, err := runner.RunOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("due retry RunOnce() = (%d, %v), want (1, nil)", n, err)
	}
	view, ok = store.InspectJob(ext, "queue/retry", jobKey, clock.Now())
	if !ok || view.State != "completed" || view.Attempts != 2 {
		t.Fatalf("after second attempt = (%+v, %v), want completed attempts=2", view, ok)
	}
}
