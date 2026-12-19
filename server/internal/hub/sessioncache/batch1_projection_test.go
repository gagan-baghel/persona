package sessioncache

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// hub-projected-prefix: an old window holds unreplaced projected rows (seq above the committed watermark). A new
// latest page that does not cover the whole pending-replacement interval must not inherit those stale projections
// while dropping the watermark. It stores only its own window and keeps backward paging.

func projectedOldWindow() Page {
	items := []proto.Item{
		userItem(1, "q1"), assistantItem(2, "a1"), userItem(3, "q2"), assistantItem(4, "a2"),
		userItem(5, "q3"), assistantItem(6, "a3"), userItem(7, "q4"), assistantItem(8, "a4"),
		userItem(9, "q5"), assistantItem(10, "a5"),
	}
	to := 10
	return Page{items: items, span: Span{history: "h1", toSeq: &to}, committedToSeq: ptr(3)}
}

func TestLatestPageDoesNotInheritUncoveredProjectedPrefix(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	c.Store(k, session, Query{}, projectedOldWindow())

	// New latest page covers only 8..12: it re-confirms 8..10 but never re-reads the projected 4..7 prefix, and it
	// carries no watermark of its own.
	newItems := []proto.Item{
		assistantItem(8, "a4-new"), userItem(9, "q5-new"), assistantItem(10, "a5-new"),
		userItem(11, "q6"), assistantItem(12, "a6"),
	}
	newPage := Page{items: newItems, hasMore: true, span: Span{history: "h1", toSeq: ptr(12)}}
	// The page is a bounded (limit=5) latest window, matching the five returned rows.
	bounded := Query{limit: 5}
	c.Store(k, session, bounded, newPage)

	got, ok := c.Lookup(k, session, bounded)
	if !ok {
		t.Fatal("new latest window must hit for its matching limit")
	}
	seqs := seqList(got.Items())
	if len(seqs) != 5 || seqs[0] != 8 || seqs[len(seqs)-1] != 12 {
		t.Fatalf("cached window must be exactly the new 8..12 page, got %v", seqs)
	}
	for _, it := range got.Items() {
		if it.Seq < 8 {
			t.Fatalf("stale projected prefix seq %d must not be inherited", it.Seq)
		}
	}
	if !got.HasMore() {
		t.Fatal("backward paging must remain available for the dropped prefix")
	}

	c.mu.Lock()
	e := c.entries[k]
	c.mu.Unlock()
	if e == nil || e.coveredFrom != 7 {
		t.Fatalf("coverage floor must stay at the new page boundary 7, got %+v", e)
	}
}

func TestLatestPageCoveringFullProjectionRangeCanMerge(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	c.Store(k, session, Query{}, projectedOldWindow())

	// The new page reaches back to the frontier and through the old top, so it re-confirms every projection.
	newItems := []proto.Item{
		userItem(3, "q2"), assistantItem(4, "a2"), userItem(5, "q3"), assistantItem(6, "a3"),
		userItem(7, "q4"), assistantItem(8, "a4"), userItem(9, "q5"), assistantItem(10, "a5"),
		userItem(11, "q6"), assistantItem(12, "a6"),
	}
	newPage := Page{items: newItems, hasMore: true, committedToSeq: ptr(10), span: Span{history: "h1", toSeq: ptr(12)}}
	c.Store(k, session, Query{}, newPage)

	got, ok := c.Lookup(k, session, Query{})
	if !ok {
		t.Fatal("merged window must hit")
	}
	seqs := seqList(got.Items())
	if len(seqs) == 0 || seqs[0] > 3 {
		t.Fatalf("committed prefix should remain mergeable when the full range is covered, got %v", seqs)
	}
	// Every sequence 3..12 should be present.
	want := map[int]bool{}
	for s := 3; s <= 12; s++ {
		want[s] = true
	}
	for _, s := range seqs {
		delete(want, s)
	}
	if len(want) != 0 {
		t.Fatalf("missing sequences %v after full-cover merge", want)
	}
}

func seqList(items []proto.Item) []int {
	out := make([]int, 0, len(items))
	for _, it := range items {
		out = append(out, it.Seq)
	}
	return out
}
