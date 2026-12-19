package resident_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/resident"
)

// newLedgerReq builds a ledger request for one session/process/req.
func newLedgerReq(sid string, pid int, reqID string) resident.PermRequest {
	return resident.NewPermRequest(sid, pid, reqID, "toolu-"+reqID, "Bash", "agent-1", "key-"+reqID)
}

// TestPermLedgerKeepsEntryAcrossGenerations proves the reconnect contract at
// the ledger level: the same (session, pid, req) resolves to the same entry
// and the same interaction identity input across Node generations, while the
// lost arm is reopened exactly once for the next generation.
func TestPermLedgerKeepsEntryAcrossGenerations(t *testing.T) {
	l := resident.NewPermLedger()
	now := time.Now()
	req := newLedgerReq("session-1", 4242, "req-1")

	entry, startAsk, alreadyDone := l.Acquire(req, now)
	if alreadyDone || !startAsk || entry == nil {
		t.Fatalf("first acquire = entry=%v start=%v done=%v", entry, startAsk, alreadyDone)
	}
	if got := entry.ID(); got != resident.NewPermID("session-1", 4242, "req-1") {
		t.Fatalf("id = %+v", got)
	}

	// Renewal poll while the first arm is live joins the same entry and must
	// not start a second ask goroutine.
	again, startAgain, _ := l.Acquire(req, now.Add(time.Millisecond))
	if again != entry || startAgain {
		t.Fatalf("live renewal: entry same=%v start=%v want same entry/no start", again == entry, startAgain)
	}

	// The first Connection dies without an answer: its arm ends in retry.
	entry.FinishRetry()
	if action, _, done := entry.Outcome(); done || action != "retry" {
		t.Fatalf("after retry outcome = %q done=%v want retry/open", action, done)
	}

	// The next generation's renewal re-arms exactly once.
	next, startNext, _ := l.Acquire(req, now.Add(2*time.Millisecond))
	if next != entry || !startNext {
		t.Fatalf("reconnect acquire: same=%v start=%v want same entry/start", next == entry, startNext)
	}
	// A racing duplicate renewal on the new live arm starts nothing.
	if _, startDup, _ := l.Acquire(req, now.Add(3*time.Millisecond)); startDup {
		t.Fatal("duplicate renewal while re-armed must not start another ask")
	}

	// Human answer on the new generation settles the shared entry once.
	entry.Finish("decide", map[string]any{"behavior": "allow"})
	action, decision, done := entry.Outcome()
	if !done || action != "decide" || decision["behavior"] != "allow" {
		t.Fatalf("settled outcome = %q %v done=%v", action, decision, done)
	}

	// A later renewal observes the settled outcome, never a fresh card.
	settled, startSettled, _ := l.Acquire(req, now.Add(4*time.Millisecond))
	if settled != entry || startSettled {
		t.Fatalf("settled reacquire: same=%v start=%v", settled == entry, startSettled)
	}
}

// TestPermLedgerNeverAutoAllows verifies the ledger itself only ever records
// an explicit decide/passthrough; a reconnect retry is not a decision.
func TestPermLedgerNeverAutoAllows(t *testing.T) {
	l := resident.NewPermLedger()
	entry, start, _ := l.Acquire(newLedgerReq("s", 1, "r"), time.Now())
	if !start {
		t.Fatal("first acquire must start")
	}
	entry.FinishRetry()
	if action, decision, done := entry.Outcome(); done || action == "decide" || decision != nil {
		t.Fatalf("retry must not auto-decide: action=%q decision=%v done=%v", action, decision, done)
	}
	// An idle abandonment is a passthrough (handed back to the terminal), never
	// an allow decision.
	entry.CancelAsPassthrough()
	action, decision, done := entry.Outcome()
	if !done || action != "passthrough" || decision != nil {
		t.Fatalf("idle cancel = %q %v done=%v want passthrough/nil", action, decision, done)
	}
}

// TestPermLedgerCompleteExactlyOnce proves a completion receipt matches the
// pending entry once and repeated receipts do not produce duplicate cancel
// deliveries.
func TestPermLedgerCompleteExactlyOnce(t *testing.T) {
	l := resident.NewPermLedger()
	entry, _, _ := l.Acquire(newLedgerReq("s", 7, "r1"), time.Now())
	if entry == nil {
		t.Fatal("missing entry")
	}
	req := resident.NewPermCompleteRequest("s", 7, "r1", nil, "", "", "", "", false)
	first := l.Complete(req, time.Now())
	if len(first) != 1 || first[0] != entry {
		t.Fatalf("first complete matched %d entries", len(first))
	}
	// Production cancels each matched entry after Complete returns. The cancel
	// handle must run exactly once even if a duplicate receipt matches the same
	// settled entry again.
	var cancels atomic.Int32
	entry.AttachCancel(func() { cancels.Add(1) })
	first[0].CancelWithReason(false)
	second := l.Complete(req, time.Now().Add(time.Millisecond))
	for _, p := range second {
		p.CancelWithReason(false)
	}
	if cancels.Load() != 1 {
		t.Fatalf("cancel delivery count = %d want exactly 1", cancels.Load())
	}
	if action, _, done := entry.Outcome(); !done || action != "passthrough" {
		t.Fatalf("outcome = %q done=%v want settled passthrough", action, done)
	}
}

// TestPermLedgerCompleteByToolUseIDAndKey covers the ambiguous matching paths
// the E6 scenario relies on after a reconnect.
func TestPermLedgerCompleteByToolUseIDAndKey(t *testing.T) {
	l := resident.NewPermLedger()
	entry, _, _ := l.Acquire(resident.NewPermRequest("s", 9, "r", "toolu-1", "Bash", "", "key"), time.Now())
	if entry == nil {
		t.Fatal("missing entry")
	}
	byTool := l.Complete(resident.NewPermCompleteRequest("s", 9, "", nil, "toolu-1", "", "", "", false), time.Now())
	if len(byTool) != 1 || byTool[0] != entry {
		t.Fatalf("tool-use match = %d", len(byTool))
	}

	l2 := resident.NewPermLedger()
	entry2, _, _ := l2.Acquire(resident.NewPermRequest("s2", 9, "r2", "", "Bash", "", "unique-key"), time.Now())
	if entry2 == nil {
		t.Fatal("missing entry2")
	}
	byKey := l2.Complete(resident.NewPermCompleteRequest("s2", 9, "", nil, "", "", "Bash", "unique-key", false), time.Now())
	if len(byKey) != 1 || byKey[0] != entry2 {
		t.Fatalf("unpaired key match = %d", len(byKey))
	}
}

// TestPermLedgerConcurrentReconnects hammers Acquire/Complete/Cancel from many
// goroutines under -race; the invariant is that each key has at most one entry
// and the ledger never corrupts its maps.
func TestPermLedgerConcurrentReconnects(t *testing.T) {
	l := resident.NewPermLedger()
	const goroutines = 16
	const iterations = 200
	var wg sync.WaitGroup
	var starts atomic.Int64
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				sid := fmt.Sprintf("session-%d", g%4)
				pid := 1000 + g%3
				rid := fmt.Sprintf("req-%d", i%17)
				entry, start, done := l.Acquire(newLedgerReq(sid, pid, rid), time.Now())
				if done {
					continue
				}
				if start {
					starts.Add(1)
					// Simulate one generation's ask arm ending and the next
					// generation re-arming.
					entry.FinishRetry()
					if _, restart, _ := l.Acquire(newLedgerReq(sid, pid, rid), time.Now()); restart {
						entry.Finish("decide", map[string]any{"behavior": "allow"})
					}
				}
				_ = l.HasActive(sid)
				_ = l.CoversAsk(sid, "")
				if i%2 == 0 {
					matches := l.Complete(resident.NewPermCompleteRequest(sid, pid, rid, nil, "", "", "", "", false), time.Now())
					for _, p := range matches {
						p.CancelWithReason(false)
					}
				}
			}
		}(g)
	}
	wg.Wait()
	// The count is only diagnostic; the race detector and map invariants are
	// the gate. Every recorded start corresponds to a real first/re-arm.
	if starts.Load() == 0 {
		t.Fatal("expected at least one arm start")
	}
}

// TestPermWaitSignalReplacedOnReArm proves a long-poll that observed retry on
// the old channel cannot block forever after ReopenForNextGeneration replaces
// the signal, and a new poll waits on the new channel.
func TestPermWaitSignalReplacedOnReArm(t *testing.T) {
	entry := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	oldReady := entry.Ready()
	entry.FinishRetry()
	select {
	case <-oldReady:
	case <-time.After(time.Second):
		t.Fatal("retry must close the old ready channel")
	}
	if !entry.ReopenForNextGeneration() {
		t.Fatal("reopen must succeed after retry")
	}
	newReady := entry.Ready()
	if newReady == oldReady {
		t.Fatal("re-arm must install a fresh ready channel")
	}
	// A terminal finish closes the new channel.
	entry.Finish("decide", map[string]any{"behavior": "deny"})
	select {
	case <-newReady:
	case <-time.After(time.Second):
		t.Fatal("finish must close the new ready channel")
	}
}

// TestPermIdleCancelIsFailClosed ensures an idle-abandoned entry resolves to
// passthrough (the plugin falls back to the terminal's own dialog), never allow.
func TestPermIdleCancelIsFailClosed(t *testing.T) {
	old := resident.PermIdleTTL
	resident.PermIdleTTL = 20 * time.Millisecond
	t.Cleanup(func() { resident.PermIdleTTL = old })

	entry := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	entry.EnterWait()
	entry.LeaveWait()
	select {
	case <-entry.Ready():
	case <-time.After(2 * time.Second):
		t.Fatal("idle timer did not settle the entry")
	}
	action, decision, done := entry.Outcome()
	if !done || action != "passthrough" || decision != nil {
		t.Fatalf("idle outcome = %q %v done=%v", action, decision, done)
	}
}

// TestPermLedgerCompletedRetentionPrunes checks the TTL pruning boundary.
func TestPermLedgerCompletedRetentionPrunes(t *testing.T) {
	l := resident.NewPermLedger()
	old := resident.PermDoneTTL
	resident.PermDoneTTL = 20 * time.Millisecond
	t.Cleanup(func() { resident.PermDoneTTL = old })

	l.Complete(resident.NewPermCompleteRequest("s", 1, "r-old", nil, "", "", "", "", false), time.Now())
	time.Sleep(40 * time.Millisecond) // sleep-ok: retention TTL boundary wait
	if _, _, done := l.Acquire(newLedgerReq("s", 1, "r-old"), time.Now()); done {
		t.Fatal("expired completion receipt must not suppress a new request")
	}
}

// TestResidentSharesLedgerAndAsks shows the kernel exposes one ledger and one
// ask table across nil-safe accessors.
func TestResidentSharesLedgerAndAsks(t *testing.T) {
	r := resident.New("")
	if r.Approvals() != r.Approvals() {
		t.Fatal("Approvals must return the process-long instance")
	}
	if r.ActiveAsks() != r.ActiveAsks() {
		t.Fatal("ActiveAsks must return the process-long table")
	}
	var nilR *resident.Resident
	if nilR.Approvals() == nil || nilR.ActiveAsks() == nil {
		t.Fatal("nil Resident accessors must be usable")
	}
}

// TestPermAttachCancelAfterFinish verifies a late ask goroutine cannot install
// a cancel after the entry settled.
func TestPermAttachCancelAfterFinish(t *testing.T) {
	entry := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	entry.Finish("decide", map[string]any{"behavior": "allow"})
	ctx, cancel := context.WithCancel(context.Background())
	if entry.AttachCancel(cancel) {
		t.Fatal("AttachCancel must fail after finish")
	}
	cancel()
	_ = ctx
}

// TestPermCancelInvokesAskCancelOnce verifies the cancellation handle runs at
// most once even when completion and persona-hook revocation race.
func TestPermCancelInvokesAskCancelOnce(t *testing.T) {
	entry := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	entry.AttachCancel(func() {
		calls.Add(1)
		cancel()
	})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			entry.CancelWithReason(false)
			entry.CancelAsPassthrough()
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("cancel handle calls = %d want 1", calls.Load())
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("ask context not cancelled: %v", ctx.Err())
	}
}

// waitPermSettled polls Outcome until the entry is terminal.
func waitPermSettled(t *testing.T, p *resident.Perm, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, _, done := p.Outcome(); done {
			return
		}
		time.Sleep(5 * time.Millisecond) // sleep-ok: bounded timer-settlement poll
	}
	_, action, done := p.Outcome()
	t.Fatalf("entry did not settle within %s: done=%v action=%q", timeout, done, action)
}

// TestPermCreatedAtStableAcrossSameProcessReArm proves the first-created
// timestamp stored on the Perm survives FinishRetry and the next generation's
// ReopenForNextGeneration, which is the same-process reconnect contract the
// node adapter replays into the interaction.
func TestPermCreatedAtStableAcrossSameProcessReArm(t *testing.T) {
	l := resident.NewPermLedger()
	created := time.Now().UTC()
	req := newLedgerReq("session-rearm", 4242, "req-rearm")

	entry, start, alreadyDone := l.Acquire(req, created)
	if !start || alreadyDone || entry == nil {
		t.Fatalf("first acquire = %v start=%v done=%v", entry, start, alreadyDone)
	}
	if got := entry.CreatedAt(); !got.Equal(created) || got.IsZero() {
		t.Fatalf("initial CreatedAt = %v want %v", got, created)
	}

	entry.FinishRetry()
	rearmed, startAgain, _ := l.Acquire(req, created.Add(time.Minute))
	if rearmed != entry || !startAgain {
		t.Fatalf("re-arm: same=%v start=%v want same entry/start", rearmed == entry, startAgain)
	}
	if got := entry.CreatedAt(); !got.Equal(created) || got.IsZero() {
		t.Fatalf("CreatedAt after re-arm = %v want original %v", got, created)
	}
}

// TestPermCreatedAtSurvivesCrossProcessExec simulates the hot-upgrade exec:
// the v1 ledger writes the occurrence hint, the process image is replaced, and
// a brand-new ledger backed by the same file must rebuild the same non-zero
// CreatedAt even though its Acquire clock is later.
func TestPermCreatedAtSurvivesCrossProcessExec(t *testing.T) {
	path := filepath.Join(t.TempDir(), "run", "perm-occurrences.json")
	req := newLedgerReq("session-exec", 77, "req-exec")
	created := time.Now().UTC()

	v1 := resident.New(path).Approvals()
	first, start, _ := v1.Acquire(req, created)
	if !start || first == nil {
		t.Fatalf("v1 acquire start=%v entry=%v", start, first)
	}
	if got := first.CreatedAt(); !got.Equal(created) {
		t.Fatalf("v1 CreatedAt = %v want %v", got, created)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("occurrence hint not persisted after acquire: %v", err)
	}

	// New process image: empty memory, same data dir/file, later wall clock.
	v2 := resident.New(path).Approvals()
	rebuilt, startRebuilt, alreadyDone := v2.Acquire(req, created.Add(10*time.Minute))
	if alreadyDone || !startRebuilt || rebuilt == nil {
		t.Fatalf("v2 acquire done=%v start=%v entry=%v", alreadyDone, startRebuilt, rebuilt)
	}
	if got := rebuilt.CreatedAt(); got.IsZero() || !got.Equal(created) {
		t.Fatalf("cross-exec CreatedAt = %v want original %v", got, created)
	}
}

// TestPermOccurrenceHintCorruptFailsClosed proves an unreadable/corrupt hint
// never fabricates an occurrence: the rebuilt ledger falls back to the acquire
// clock and still starts an arm (never an auto-allow).
func TestPermOccurrenceHintCorruptFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "perm-occurrences.json")
	if err := os.WriteFile(path, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	l := resident.New(path).Approvals()
	now := time.Now().UTC()
	entry, start, alreadyDone := l.Acquire(newLedgerReq("s", 1, "r"), now)
	if alreadyDone || !start || entry == nil {
		t.Fatalf("corrupt hint acquire: done=%v start=%v entry=%v", alreadyDone, start, entry)
	}
	if got := entry.CreatedAt(); got.IsZero() || !got.Equal(now) {
		t.Fatalf("corrupt hint CreatedAt = %v want fallback %v", got, now)
	}
}

// TestPermFinishRetryWithoutWaiterArmsIdleAbandonment covers the P2 ghost case:
// FinishRetry with waiters==0 (Connection died in the poll gap) must re-arm
// abandonment, and the timeout settles the entry as passthrough (never allow).
func TestPermFinishRetryWithoutWaiterArmsIdleAbandonment(t *testing.T) {
	old := resident.PermIdleTTL
	resident.PermIdleTTL = 20 * time.Millisecond
	t.Cleanup(func() { resident.PermIdleTTL = old })

	p := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	p.FinishRetry() // no EnterWait: waiters == 0
	if action, _, done := p.Outcome(); done || action != "retry" {
		t.Fatalf("FinishRetry = %q done=%v want open retry", action, done)
	}
	waitPermSettled(t, p, 2*time.Second)
	action, decision, done := p.Outcome()
	if !done || action != "passthrough" || decision != nil {
		t.Fatalf("unattended retry outcome = %q %v done=%v want passthrough/nil", action, decision, done)
	}
}

// TestPermFinishRetryWithWaiterArmsOnLeaveWait ensures a poll still attached
// when the arm retries keeps the normal renewal chain: FinishRetry does not
// abandon while a waiter exists, and the waiter's LeaveWait arms abandonment.
func TestPermFinishRetryWithWaiterArmsOnLeaveWait(t *testing.T) {
	old := resident.PermIdleTTL
	resident.PermIdleTTL = 20 * time.Millisecond
	t.Cleanup(func() { resident.PermIdleTTL = old })

	p := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	p.EnterWait()
	p.FinishRetry()
	if action, _, done := p.Outcome(); done || action != "retry" {
		t.Fatalf("retry with waiter = %q done=%v want open retry", action, done)
	}
	// The attached poll drains the retry and leaves; that is the arm point.
	p.LeaveWait()
	waitPermSettled(t, p, 2*time.Second)
	if action, _, done := p.Outcome(); !done || action != "passthrough" {
		t.Fatalf("after LeaveWait outcome = %q done=%v want passthrough", action, done)
	}
}

// TestPermIdleRetryEntryPrunedAfterRetention proves the timeout-settled retry
// entry is removed by the ledger prune once PermDoneTTL elapses, so no ghost
// survives and a later request starts a fresh occurrence.
func TestPermIdleRetryEntryPrunedAfterRetention(t *testing.T) {
	oldIdle, oldDone := resident.PermIdleTTL, resident.PermDoneTTL
	resident.PermIdleTTL = 15 * time.Millisecond
	resident.PermDoneTTL = 20 * time.Millisecond
	t.Cleanup(func() { resident.PermIdleTTL, resident.PermDoneTTL = oldIdle, oldDone })

	l := resident.NewPermLedger()
	req := newLedgerReq("s", 1, "r-prune")
	old, start, _ := l.Acquire(req, time.Now())
	if !start {
		t.Fatal("first acquire must start")
	}
	old.FinishRetry()
	waitPermSettled(t, old, 2*time.Second)
	time.Sleep(45 * time.Millisecond) // sleep-ok: past PermDoneTTL prune boundary

	fresh, startFresh, _ := l.Acquire(req, time.Now())
	if !startFresh || fresh == nil || fresh == old {
		t.Fatalf("post-prune acquire: start=%v fresh=%v old=%v want a new entry", startFresh, fresh, old)
	}
}

// TestPermStaleIdleTimerDoesNotCancelReArm verifies the epoch guard: a timer
// armed by a waiters==0 FinishRetry cannot settle the replacement arm after
// ReopenForNextGeneration bumps the epoch and stops the timer.
func TestPermStaleIdleTimerDoesNotCancelReArm(t *testing.T) {
	old := resident.PermIdleTTL
	resident.PermIdleTTL = 50 * time.Millisecond
	t.Cleanup(func() { resident.PermIdleTTL = old })

	p := resident.NewPermForTest(newLedgerReq("s", 1, "r"), time.Now())
	p.FinishRetry() // arms the idle timer at epoch 1
	if !p.ReopenForNextGeneration() {
		t.Fatal("reopen must succeed after retry")
	}
	time.Sleep(150 * time.Millisecond) // sleep-ok: exceed the old timer TTL to race the guard
	if _, _, done := p.Outcome(); done {
		t.Fatal("stale idle timer cancelled the replacement arm")
	}
	p.Finish("decide", map[string]any{"behavior": "allow"})
	if action, _, done := p.Outcome(); !done || action != "decide" {
		t.Fatalf("replacement arm outcome = %q done=%v want decide", action, done)
	}
}
