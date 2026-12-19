package histguard

import (
	"fmt"
	"testing"
	"time"
)

func TestAttentionScansStartEachRevisionOnce(t *testing.T) {
	var a AttentionScans
	const key = "server|conv1"
	rev := func(r int64) AttentionScan { return NewAttentionScan("server", "conv1", r, "", "", time.Time{}) }
	if !a.Want(key, rev(1)) {
		t.Fatal("the first revision started no run")
	}
	if a.Want(key, rev(2)) {
		t.Fatal("a second run started while one ran")
	}
	if got, ok := a.Take(key); !ok || got.Rev() != 2 {
		t.Fatalf("Take = %+v, %v; want the newest revision asked for, 2", got, ok)
	}
	a.Settle(key, 2)
	if got, ok := a.Take(key); ok {
		t.Fatalf("Take = %+v after the newest revision was taken; want none, and the run's end", got)
	}
	if a.Want(key, rev(2)) {
		t.Fatal("a revision whose verdict is cached started a run")
	}
	if !a.Want(key, rev(3)) {
		t.Fatal("a new revision started no run after the last run ended")
	}
}

func TestAttentionScansBackoffAndSnapshotReset(t *testing.T) {
	var a AttentionScans
	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	a.SetNowFunc(func() time.Time { return now })
	const key = "server|conv1"
	scan := NewAttentionScan("server", "conv1", 15, "done", "", now)

	// Initial scan -> unsettled -> permits 1 immediate retry.
	if !a.Want(key, scan) {
		t.Fatal("initial scan must start")
	}
	got, ok := a.Take(key)
	if !ok || got.Rev() != 15 {
		t.Fatalf("Take = %+v %v", got, ok)
	}
	a.NoteUnsettled(key, got)
	if _, ok := a.Take(key); ok {
		t.Fatal("queue should be empty after first scan")
	}

	// Second scan with identical snapshot: runs, also unsettled -> enters 30s backoff and drops duplicate queued next.
	if !a.Want(key, scan) {
		t.Fatal("immediate retry must be allowed")
	}
	got, ok = a.Take(key)
	if !ok {
		t.Fatal("expected immediate retry scan")
	}
	// Duplicate arrival while 2nd scan is in flight must be dropped once backoff activates.
	if a.Want(key, scan) {
		t.Fatal("duplicate arrival while running must not start second goroutine")
	}
	a.NoteUnsettled(key, got)
	if _, ok := a.Take(key); ok {
		t.Fatal("identical queued retry must be dropped once backoff activates")
	}
	if a.Want(key, scan) {
		t.Fatal("unchanged snapshot must be blocked inside 30s backoff")
	}

	// Snapshot change (LastText) immediately bypasses backoff.
	changed := NewAttentionScan("server", "conv1", 15, "done", "Handled", now)
	if !a.Want(key, changed) {
		t.Fatal("changed LastText must bypass backoff immediately")
	}
	got, ok = a.Take(key)
	if !ok {
		t.Fatal("expected changed scan")
	}
	a.Settle(key, got.Rev())
	if _, ok := a.Take(key); ok {
		t.Fatal("expected queue drained after settle")
	}
	if a.Want(key, scan) {
		t.Fatal("settled revision must not re-run")
	}
}

func TestOpenBackoffLazyPruning(t *testing.T) {
	var b OpenBackoff[string]
	t0 := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)

	for i := 0; i <= openBackoffPruneLimit+5; i++ {
		k := fmt.Sprintf("k-%d", i)
		b.Note(k, "sig", t0)
		if i%2 == 0 {
			b.Note(k, "sig", t0) // enters 30s backoff
		}
	}
	// After OpenScanMaxBackoff + 1s, all earlier entries are expired/stale and must be pruned on next Note.
	b.Note("fresh", "sig", t0.Add(OpenScanMaxBackoff+time.Second))
	if got := len(b.entries); got != 1 {
		t.Fatalf("entries after lazy prune = %d, want 1", got)
	}
}
