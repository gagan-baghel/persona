package driver

import (
	"strconv"
	"sync"
	"testing"

	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"
)

func item(id, kind, role, text string) runtimesdk.SessionItem {
	return runtimesdk.SessionItem{ID: id, Kind: kind, Role: role, Text: text}
}

func TestSeqBookMonotonicAndDedup(t *testing.T) {
	b := newSeqBook()

	// First three live items take 1,2,3.
	for i, id := range []string{"a", "b", "c"} {
		seq, dup := b.assignItem(item(id, "text", "assistant", "x"))
		if dup || seq != int64(i+1) {
			t.Fatalf("assign %s = seq %d dup %v", id, seq, dup)
		}
	}

	// Re-delivering the same stable id returns the original seq and dup.
	seq, dup := b.assignItem(item("b", "text", "assistant", "x"))
	if !dup || seq != 2 {
		t.Fatalf("redeliver b = seq %d dup %v, want 2/true", seq, dup)
	}

	// A genuinely new item continues at 4, never regresses.
	seq, dup = b.assignItem(item("d", "text", "assistant", "y"))
	if dup || seq != 4 {
		t.Fatalf("new d = seq %d dup %v, want 4/false", seq, dup)
	}
	if b.highWater() != 4 {
		t.Fatalf("high water = %d, want 4", b.highWater())
	}
}

func TestSeqBookSeedDiskCanonical(t *testing.T) {
	b := newSeqBook()
	disk := []runtimesdk.SessionItem{
		{ID: "m1", Seq: 1, Kind: "text", Role: "user", Text: "q"},
		{ID: "m2", Seq: 2, Kind: "text", Role: "assistant", Text: "a"},
		{ID: "te1", Seq: 3, Kind: "turn_end", Role: "system"},
	}
	b.seedDisk(disk)
	if b.highWater() != 3 {
		t.Fatalf("high = %d want 3", b.highWater())
	}

	// Live replay of a disk item reuses its canonical seq (no duplicate push).
	seq, dup := b.assignItem(item("m2", "text", "assistant", "a"))
	if !dup || seq != 2 {
		t.Fatalf("live m2 = %d/%v want 2/true", seq, dup)
	}

	// A new live item takes 4, above the disk high-water.
	seq, dup = b.assignItem(item("m3", "text", "assistant", "new"))
	if dup || seq != 4 {
		t.Fatalf("live m3 = %d/%v want 4/false", seq, dup)
	}

	// Seeding again (a second scan) must not move the high water backwards or
	// overwrite the live claim.
	b.seedDisk(disk)
	if b.highWater() != 4 {
		t.Fatalf("high after reseed = %d want 4", b.highWater())
	}
}

func TestSeqBookDoesNotOverwriteLiveClaim(t *testing.T) {
	b := newSeqBook()
	// Live event claims id "x" at seq 1 before disk is seeded.
	if seq, dup := b.assignItem(item("x", "text", "assistant", "live")); dup || seq != 1 {
		t.Fatalf("live claim = %d/%v", seq, dup)
	}
	// Disk projection carries the same id at canonical seq 9 (e.g. resumed
	// history). Seeding must not overwrite the live-claimed key or lower high.
	b.seedDisk([]runtimesdk.SessionItem{{ID: "x", Seq: 9}})
	seq, dup := b.assignItem(item("x", "text", "assistant", "live"))
	if !dup || seq != 1 {
		t.Fatalf("post-seed x = %d/%v want 1/true (live claim preserved)", seq, dup)
	}
	if b.highWater() < 9 {
		t.Fatalf("high must adopt disk count 9, got %d", b.highWater())
	}
}

func TestSeqBookFingerprintFallback(t *testing.T) {
	b := newSeqBook()
	noID := runtimesdk.SessionItem{Kind: "turn_end", Role: "system"}
	seq, dup := b.assignItem(noID)
	if dup || seq != 1 {
		t.Fatalf("first fingerprint = %d/%v", seq, dup)
	}
	// Same content fingerprint collapses even without an id.
	seq, dup = b.assignItem(runtimesdk.SessionItem{Kind: "turn_end", Role: "system"})
	if !dup || seq != 1 {
		t.Fatalf("identical fingerprint = %d/%v want 1/true", seq, dup)
	}
	// Different content is a different item.
	seq, dup = b.assignItem(runtimesdk.SessionItem{Kind: "turn_aborted", Role: "system"})
	if dup || seq != 2 {
		t.Fatalf("different fingerprint = %d/%v want 2/false", seq, dup)
	}
}

func TestSeqBookConcurrent(t *testing.T) {
	b := newSeqBook()
	var wg sync.WaitGroup
	const goroutines = 16
	const per = 200
	seen := make(chan int64, goroutines*per)
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < per; i++ {
				seq, dup := b.assignItem(runtimesdk.SessionItem{
					Kind: "text", Role: "assistant",
					Text: "unique-" + strconv.Itoa(g) + "-" + strconv.Itoa(i),
				})
				if !dup {
					seen <- seq
				}
			}
		}(g)
	}
	wg.Wait()
	close(seen)

	// All allocated seqs must be unique and dense from 1.
	got := map[int64]bool{}
	var n int64
	for s := range seen {
		if got[s] {
			t.Fatalf("duplicate seq %d", s)
		}
		got[s] = true
		if s > n {
			n = s
		}
	}
	if int64(len(got)) != n {
		t.Fatalf("seqs not dense: %d unique up to %d", len(got), n)
	}
}

// TestRound2BookPositionScopedLegacyReplies guards P2-7 at the sequence
// authority: legacy no-ID agent replies that the projection now identifies by
// rollout position must be independent items even when their text is identical,
// while a repeated scan of the same position stays idempotent.
func TestRound2BookPositionScopedLegacyReplies(t *testing.T) {
	b := newSeqBook()
	replyAt := func(posID string) runtimesdk.SessionItem {
		return runtimesdk.SessionItem{
			ID:   "agentmsg@" + posID,
			Kind: "text",
			Role: "assistant",
			Text: "done",
		}
	}

	// Two distinct turns/positions carrying the same legacy reply text.
	s1, dup1 := b.assignItem(replyAt("100"))
	s2, dup2 := b.assignItem(replyAt("240"))
	if dup1 || dup2 {
		t.Fatalf("distinct positions must not be duplicates: %d/%v %d/%v", s1, dup1, s2, dup2)
	}
	if s1 == s2 {
		t.Fatalf("distinct positions allocated the same seq %d", s1)
	}
	if s2 != s1+1 {
		t.Fatalf("seqs = %d,%d want consecutive", s1, s2)
	}

	// Rescanning the same record (same position id) is idempotent.
	s1again, dup := b.assignItem(replyAt("100"))
	if !dup || s1again != s1 {
		t.Fatalf("same position rescan = %d/%v want %d/true", s1again, dup, s1)
	}
}
