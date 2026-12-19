package node

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type testUploadEntry struct {
	uploadLease
	discarded atomic.Int32
}

func (e *testUploadEntry) discard() { e.discarded.Add(1) }

func TestUploadPoolLifecycleAndConcurrency(t *testing.T) {
	var pool uploadPool[string, *testUploadEntry]
	entry := &testUploadEntry{}
	pool.insert("u1", entry, time.Hour)

	got, err := pool.start("u1")
	if err != nil || got != entry {
		t.Fatalf("start = (%v, %v)", got, err)
	}
	if _, err := pool.start("u1"); err == nil {
		t.Fatal("expected busy error on concurrent start")
	}

	// Expiry for a superseded epoch must leave the active entry untouched.
	entry.mu.Lock()
	staleEpoch := entry.epoch - 1
	entry.mu.Unlock()
	pool.expire("u1", entry, staleEpoch)
	if pool.lookup("u1") != entry || entry.discarded.Load() != 0 {
		t.Fatal("stale expire retired active upload")
	}

	// Aborting while busy defers cleanup until the active owner finishes and checks retired state.
	pool.abort("u1")
	if pool.lookup("u1") != nil || entry.discarded.Load() != 0 {
		t.Fatal("busy abort should remove entry from registry without premature discard")
	}
	entry.mu.Lock()
	retired := entry.retired
	entry.busy = false
	entry.mu.Unlock()
	if !retired {
		t.Fatal("expected entry to be marked retired")
	}
	if _, err := pool.start("u1"); !errors.Is(err, errUploadRetired) {
		t.Fatalf("start after abort err = %v, want errUploadRetired", err)
	}
}

func TestUploadPoolAbortAllDiscardsIdleEntries(t *testing.T) {
	var pool uploadPool[string, *testUploadEntry]
	a := &testUploadEntry{}
	b := &testUploadEntry{}
	pool.insert("a", a, time.Hour)
	pool.insert("b", b, time.Hour)

	pool.abortAll()
	if pool.lookup("a") != nil || pool.lookup("b") != nil {
		t.Fatal("abortAll left entries in pool")
	}
	if a.discarded.Load() != 1 || b.discarded.Load() != 1 {
		t.Fatalf("discarded counts = (%d, %d), want (1, 1)", a.discarded.Load(), b.discarded.Load())
	}
}
