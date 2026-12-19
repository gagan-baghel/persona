package searchindex

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestRewindToolOnlyTailRewindsRawCursor covers the cursor/raw-tail separation: a rewind that removes only
// non-searchable tail rows (tool calls) must move the source cursor back to the new verified raw tail. Otherwise the
// cursor stays past the real source end and a later searchable append reusing a freed seq is skipped.
func TestRewindToolOnlyTailRewindsRawCursor(t *testing.T) {
	c, h, feed, st := indexRig(t, "trip")
	feed.page = 50
	feed.history["trip"] = "h1"
	feed.items["trip"] = []proto.Item{
		tmsg(1, "user", "first searchable alpha"),
		{ID: "tool2#0", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu1", Text: "calling a tool"},
	}
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.AfterSeq == 2
	})
	if rows := st.rows(true, "trip"); len(rows) != 1 || rows[0].Seq != 1 {
		t.Fatalf("initial index should hold only the searchable seq1: %+v", rows)
	}

	// Rewind removes the tool-only tail: the new raw source tail is seq1 while the searchable prefix is unchanged.
	feed.items["trip"] = []proto.Item{tmsg(1, "user", "first searchable alpha")}
	feed.history["trip"] = "h2"
	h.mu.Lock()
	h.list[0].Rev = 2
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h2"
	})
	cur, _ := st.cursor(true, "trip")
	if cur.AfterSeq != 1 {
		t.Fatalf("tool-only tail rewind left raw cursor at %d, want the verified raw tail 1", cur.AfterSeq)
	}

	// A new searchable message reuses the freed seq2. It must be indexed and searchable.
	feed.items["trip"] = []proto.Item{
		tmsg(1, "user", "first searchable alpha"),
		tmsg(2, "user", "second searchable beta"),
	}
	feed.history["trip"] = "h3"
	h.mu.Lock()
	h.list[0].Rev = 3
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h3" && cur.AfterSeq == 2
	})
	if got := answerWords(t, c, "beta"); len(got) != 1 {
		t.Fatalf("appended searchable text after tool-tail rewind was skipped: %v", got)
	}
	if got := answerWords(t, c, "alpha"); len(got) != 1 {
		t.Fatalf("common prefix searchable text lost: %v", got)
	}
}

// TestRewindEmptiedSourceRewindsCursorToZero covers the verified zero-tail case: a conversation that only ever had
// non-searchable rows leaves the cursor above zero with an empty searchable prefix; a rewind that empties the source
// must move the cursor back to zero so a later searchable append reusing seq1 is indexed.
func TestRewindEmptiedSourceRewindsCursorToZero(t *testing.T) {
	c, h, feed, st := indexRig(t, "trip")
	feed.page = 50
	feed.history["trip"] = "h1"
	feed.items["trip"] = []proto.Item{
		{ID: "tool1#0", Seq: 1, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu1"},
		{ID: "tool2#0", Seq: 2, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu1", Text: "ok"},
	}
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.AfterSeq == 2
	})
	if rows := st.rows(true, "trip"); len(rows) != 0 {
		t.Fatalf("tool-only source should have no searchable rows: %+v", rows)
	}

	// Rewind to an empty source.
	feed.items["trip"] = nil
	feed.history["trip"] = "h2"
	h.mu.Lock()
	h.list[0].Rev = 2
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h2"
	})
	if cur, _ := st.cursor(true, "trip"); cur.AfterSeq != 0 {
		t.Fatalf("emptied-source rewind left cursor at %d, want 0", cur.AfterSeq)
	}

	// A searchable append reuses seq1 and must be found.
	feed.items["trip"] = []proto.Item{tmsg(1, "user", "first searchable after empty")}
	feed.history["trip"] = "h3"
	h.mu.Lock()
	h.list[0].Rev = 3
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h3" && cur.AfterSeq == 1
	})
	if got := answerWords(t, c, "empty"); len(got) != 1 {
		t.Fatalf("searchable append after emptied-source rewind was skipped: %v", got)
	}
}

// TestRewindMultipleNonSearchableTailRowsRewindsToLastRawSeq checks the raw tail tracks the highest removed gap when
// several trailing rows are non-searchable.
func TestRewindMultipleNonSearchableTailRows(t *testing.T) {
	c, h, feed, st := indexRig(t, "trip")
	feed.page = 50
	feed.history["trip"] = "h1"
	feed.items["trip"] = []proto.Item{
		tmsg(1, "user", "base searchable gamma"),
		{ID: "tool2#0", Seq: 2, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu1"},
		{ID: "tool3#0", Seq: 3, Role: "assistant", Kind: proto.KindToolResult, ToolUseID: "tu1"},
	}
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.AfterSeq == 3
	})

	feed.items["trip"] = []proto.Item{tmsg(1, "user", "base searchable gamma")}
	feed.history["trip"] = "h2"
	h.mu.Lock()
	h.list[0].Rev = 2
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h2"
	})
	if cur, _ := st.cursor(true, "trip"); cur.AfterSeq != 1 {
		t.Fatalf("raw cursor after dropping two non-searchable tail rows = %d, want 1", cur.AfterSeq)
	}

	feed.items["trip"] = []proto.Item{
		tmsg(1, "user", "base searchable gamma"),
		tmsg(2, "assistant", "followup searchable delta"),
	}
	feed.history["trip"] = "h3"
	h.mu.Lock()
	h.list[0].Rev = 3
	h.mu.Unlock()
	runSweeps(t, c, func() bool {
		cur, ok := st.cursor(true, "trip")
		return ok && cur.History == "h3" && cur.AfterSeq == 2
	})
	if got := answerWords(t, c, "delta"); len(got) != 1 {
		t.Fatalf("followup after multi-row tool rewind was skipped: %v", got)
	}
}
