package kb

import (
	"testing"
	"time"
)

// Duplicates dropped from a chat take their count off what a lost race left (CompressRaced) too: a chat left with
// nothing pending keeps no race, so its next message waits for chat_min_interval, not only for the chat to go quiet.
func TestDroppedDuplicatesClearTheChatsPacingState(t *testing.T) {
	c := &Chat{Pending: 3, CompressRaced: 3, CompressMore: true, CompressUntil: pacingStart()}
	c.dropPending(2)
	if c.Pending != 1 || c.CompressRaced != 1 || !c.CompressMore {
		t.Fatalf("after dropping 2 of 3: pending=%d raced=%d compress_more=%v, want 1, 1, true", c.Pending, c.CompressRaced, c.CompressMore)
	}
	c.dropPending(5)
	if c.Pending != 0 || c.CompressRaced != 0 || c.CompressMore || !c.CompressUntil.IsZero() {
		t.Fatalf("after dropping the rest: pending=%d raced=%d compress_more=%v compress_until=%v", c.Pending, c.CompressRaced, c.CompressMore, c.CompressUntil)
	}

	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st, Logf: func(string, ...any) {}, Pacing: DefaultPacing}
	now := pacingStart().Add(9 * time.Hour)
	c = &Chat{ID: "c-dup", Name: "Dup", Kind: "group", Created: now.Add(-24 * time.Hour), CompressedAt: now.Add(-time.Hour), CoveredUntil: now.Add(-time.Hour), CompressRaced: 2, Pending: 2}
	c.dropPending(2)
	c.Pending, c.LastAt = 1, now.Add(-compressQuiet-time.Minute) // the next message, quiet since
	if err := e.Store.PutChat(c); err != nil {
		t.Fatal(err)
	}
	if due := e.DueForCompression(now); len(due) != 0 {
		t.Fatalf("a chat whose race was dropped with its duplicates is due an hour after its last compression")
	}
}
