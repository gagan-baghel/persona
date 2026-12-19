package lifecycle

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

// TestDeterministicJitterIsSignedAndSpread is the ma-review regression for the uint64 underflow in
// DeterministicJitter: the centered ±10% spread must actually produce negative values and must not clump the
// lower half of ids at the +1 clamp.
func TestDeterministicJitterIsSignedAndSpread(t *testing.T) {
	const n = 4000
	neg, atPlusOne := 0, 0
	for i := 0; i < n; i++ {
		id := "todo_ask_jitter_" + itoa(i)
		j := DeterministicJitter(id, "ask-review")
		if j < -1 || j > 1 {
			t.Fatalf("jitter out of [-1,1]: %v", j)
		}
		if j < 0 {
			neg++
		}
		if j == 1 {
			atPlusOne++
		}
	}
	if neg < n/10 {
		t.Fatalf("only %d/%d jitter values are negative; signed spread is broken", neg, n)
	}
	// The unsigned-underflow bug clamped ~half of all ids to exactly +1; with the signed cast the +1 clump
	// should be a small tail (the hash hitting the exact boundary), not a large fraction.
	if atPlusOne > n/4 {
		t.Fatalf("%d/%d jitter values clumped at +1; underflow likely still present", atPlusOne, n)
	}
}

type agedFakeStore struct{ rows []db.TodoRow }

func (f agedFakeStore) ListAgedLifecycleAskTodos(_ context.Context) ([]db.TodoRow, error) {
	return f.rows, nil
}

func TestAgedBriefLinesExcluding(t *testing.T) {
	store := agedFakeStore{rows: []db.TodoRow{
		{ID: "todo_ask_dup", Title: "duplicated question"},
		{ID: "todo_ask_only_lifecycle", Title: "lifecycle only question"},
	}}
	all := AgedBriefLines(context.Background(), store)
	if len(all) != 2 {
		t.Fatalf("AgedBriefLines = %d lines, want 2: %v", len(all), all)
	}
	excluded := AgedBriefLinesExcluding(context.Background(), store, map[string]struct{}{
		"todo_ask_dup": {},
	})
	if len(excluded) != 1 || excluded[0] != "• lifecycle only question" {
		t.Fatalf("excluding dedup id gave %v", excluded)
	}
	if got := AgedBriefLinesExcluding(context.Background(), store, nil); len(got) != 2 {
		t.Fatalf("nil exclude should return all lines, got %d", len(got))
	}
	// A store that does not implement the projection yields nothing rather than panicking.
	if got := AgedBriefLinesExcluding(context.Background(), struct{}{}, nil); got != nil {
		t.Fatalf("non-store should yield nil, got %v", got)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
