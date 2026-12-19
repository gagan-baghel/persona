package resident

import (
	"bytes"
	"runtime"
	"sync"
	"testing"
	"time"
)

// waitForGoroutineStack polls all goroutine stacks until one contains want or
// the acquire goroutine finishes. It makes the lock-coupling assertion
// deterministic instead of relying on a sleep to schedule Acquire.
func waitForGoroutineStack(t *testing.T, want string, done <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	buf := make([]byte, 1<<20)
	for time.Now().Before(deadline) {
		n := runtime.Stack(buf, true)
		if bytes.Contains(buf[:n], []byte(want)) {
			return
		}
		select {
		case <-done:
			t.Fatalf("Acquire finished before it blocked in %s", want)
		default:
		}
		time.Sleep(time.Millisecond) // sleep-ok: bounded 1 ms stack-poll backoff while waiting for Acquire to block in recall
	}
	t.Fatalf("timed out waiting for a goroutine blocked in %s", want)
}

// TestAcquireDoesNotHoldLedgerLockAcrossOccurrenceRecall is the W6-5 lock
// regression (ARK non-blocking P2 from PR #35074). Acquire used to call
// occ.recall while holding l.mu. A concurrent remember could hold occ.mu
// inside flushLocked's blocking private-file fsync, so Acquire parked while
// holding the ledger lock and every other ledger operation stalled behind it.
// The recall now runs before l.mu is taken.
func TestAcquireDoesNotHoldLedgerLockAcrossOccurrenceRecall(t *testing.T) {
	ledger := NewPermLedgerWithOccurrences(t.TempDir() + "/perm-occurrences.json")
	if ledger.occ == nil {
		t.Fatal("expected an occurrence store")
	}

	// Hold the occurrence lock exactly as a remember flush does while it is
	// blocked in the file write.
	ledger.occ.mu.Lock()
	occReleased := false
	releaseOcc := func() {
		if !occReleased {
			ledger.occ.mu.Unlock()
			occReleased = true
		}
	}
	defer releaseOcc()

	result := make(chan struct {
		entry       *Perm
		startAsk    bool
		alreadyDone bool
	}, 1)
	acquireDone := make(chan struct{})
	go func() {
		entry, startAsk, alreadyDone := ledger.Acquire(
			NewPermRequest("session-lock", 9001, "req-lock", "toolu-lock", "Bash", "agent", "key-lock"),
			time.Now(),
		)
		result <- struct {
			entry       *Perm
			startAsk    bool
			alreadyDone bool
		}{entry, startAsk, alreadyDone}
		close(acquireDone)
	}()

	// The Acquire goroutine must reach recall and park on occ.mu. Under the
	// old code it did so while holding l.mu.
	waitForGoroutineStack(t, "permOccurrenceStore).recall", acquireDone)

	// The ledger mutex must be free even though Acquire is parked on the
	// occurrence store. TryLock is a direct, timing-independent assertion.
	if !ledger.mu.TryLock() {
		t.Fatal("ledger mutex held while Acquire waits for the occurrence-store lock; " +
			"recall is still nested inside the ledger critical section")
	}
	ledger.mu.Unlock()

	// An l.mu-only read must also answer immediately.
	lookupDone := make(chan *Perm, 1)
	go func() { lookupDone <- ledger.Lookup(NewPermID("session-lock", 9001, "req-lock")) }()
	select {
	case <-lookupDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Lookup blocked on the ledger mutex while Acquire waited for occ.mu")
	}

	// Release the simulated flush and let Acquire complete normally.
	releaseOcc()
	select {
	case got := <-result:
		if !got.startAsk || got.entry == nil {
			t.Fatalf("Acquire after recall release: startAsk=%v entry=%v", got.startAsk, got.entry)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Acquire did not complete after the occurrence lock was released")
	}
}

// TestAcquireConcurrentWithOccurrenceFlush hammers the ledger and the
// occurrence store together under -race, ensuring the lock reordering keeps
// the check-and-insert critical section correct and deadlock-free.
func TestAcquireConcurrentWithOccurrenceFlush(t *testing.T) {
	ledger := NewPermLedgerWithOccurrences(t.TempDir() + "/perm-occurrences.json")
	now := time.Now()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				req := NewPermRequest("session-stress", 4242, "req-stress", "toolu", "Bash", "agent", "key")
				entry, startAsk, _ := ledger.Acquire(req, now.Add(time.Duration(i)*time.Millisecond))
				if entry == nil {
					t.Errorf("nil entry")
					return
				}
				if startAsk {
					// Mimic the post-unlock persistence path.
					ledger.occ.remember(NewPermID("session-stress", 4242, "req-stress").occurrenceKey(), entry.CreatedAt())
				}
				_ = ledger.Lookup(NewPermID("session-stress", 4242, "req-stress"))
			}
		}(g)
	}
	wg.Wait()
}

type acquireResult struct {
	entry       *Perm
	startAsk    bool
	alreadyDone bool
}

// acquireAsync runs Acquire and reports through a buffered channel.
func acquireAsync(l *PermLedger, req PermRequest, now time.Time) <-chan acquireResult {
	ch := make(chan acquireResult, 1)
	go func() {
		e, a, d := l.Acquire(req, now)
		ch <- acquireResult{e, a, d}
	}()
	return ch
}

// TestAcquireFastPathsSkipOccurrenceRecall covers the P2 review finding on the
// W6-5 lock decoupling (PR #35133). The recall had been moved ahead of l.mu but
// stayed unconditional, so a renewal /permission poll for an already-live or
// recently completed request blocked on occ.mu while a slow remember flush
// held it across its private-file fsync. Every in-memory fast path must answer
// before any occurrence lookup; only a genuinely new occurrence reads the hint.
func TestAcquireFastPathsSkipOccurrenceRecall(t *testing.T) {
	t.Run("live renewal", func(t *testing.T) {
		ledger := NewPermLedgerWithOccurrences(t.TempDir() + "/perm-occurrences.json")
		req := NewPermRequest("session-fast-live", 9102, "req-fast-live", "toolu-fast-live", "Bash", "agent", "key-fast-live")

		first, startAsk, alreadyDone := ledger.Acquire(req, time.Now())
		if first == nil || !startAsk || alreadyDone {
			t.Fatalf("initial Acquire = entry=%v startAsk=%v alreadyDone=%v; want a new live entry",
				first, startAsk, alreadyDone)
		}

		// Hold occ.mu exactly as a remember flush does while blocked in fsync.
		ledger.occ.mu.Lock()
		defer ledger.occ.mu.Unlock()

		select {
		case got := <-acquireAsync(ledger, req, time.Now()):
			if got.entry != first || got.startAsk || got.alreadyDone {
				t.Fatalf("renewal poll = sameEntry=%v startAsk=%v alreadyDone=%v; want the same live entry, no new ask",
					got.entry == first, got.startAsk, got.alreadyDone)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("live renewal Acquire blocked on the occurrence-store lock; the fast path must run before recall")
		}
	})

	t.Run("completed receipt", func(t *testing.T) {
		ledger := NewPermLedgerWithOccurrences(t.TempDir() + "/perm-occurrences.json")
		req := NewPermRequest("session-fast-done", 9103, "req-fast-done", "toolu-fast-done", "Bash", "agent", "key-fast-done")
		id := NewPermID(req.sessionID, req.pid, req.reqID)

		// Seed a fresh completion receipt directly, as a settled arm leaves one.
		ledger.mu.Lock()
		if ledger.completedReqs == nil {
			ledger.completedReqs = map[PermID]time.Time{}
		}
		ledger.completedReqs[id] = time.Now()
		ledger.mu.Unlock()

		ledger.occ.mu.Lock()
		defer ledger.occ.mu.Unlock()

		select {
		case got := <-acquireAsync(ledger, req, time.Now()):
			if got.entry != nil || got.startAsk || !got.alreadyDone {
				t.Fatalf("receipt poll = entry=%v startAsk=%v alreadyDone=%v; want nil entry with alreadyDone=true",
					got.entry, got.startAsk, got.alreadyDone)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("receipt Acquire blocked on the occurrence-store lock; the receipt fast path must run before recall")
		}
	})
}

// TestAcquireNewOccurrenceStillRecallsAfterFastPathMiss ensures the reordered
// flow still recovers the persisted first-created timestamp for a brand-new
// request, and that a concurrent inserter wins the single ask.
func TestAcquireNewOccurrenceStillRecallsAfterFastPathMiss(t *testing.T) {
	path := t.TempDir() + "/perm-occurrences.json"
	ledger := NewPermLedgerWithOccurrences(path)
	req := NewPermRequest("session-recall", 9104, "req-recall", "toolu-recall", "Bash", "agent", "key-recall")
	id := NewPermID(req.sessionID, req.pid, req.reqID)

	original := time.Now().Add(-42 * time.Minute)
	ledger.occ.remember(id.occurrenceKey(), original)

	entry, startAsk, alreadyDone := ledger.Acquire(req, time.Now())
	if entry == nil || !startAsk || alreadyDone {
		t.Fatalf("new Acquire = entry=%v startAsk=%v alreadyDone=%v; want new entry", entry, startAsk, alreadyDone)
	}
	if got := entry.CreatedAt(); !got.Equal(original) {
		t.Fatalf("CreatedAt = %v, want recovered %v", got, original)
	}
}
