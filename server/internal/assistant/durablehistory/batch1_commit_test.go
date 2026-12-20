package durablehistory

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestCommittedPersistPrefix(t *testing.T) {
	items := deltaItems(10)

	// No watermark: legacy behavior trusts the whole page.
	kept, through, tail := committedPersistPrefix(items, nil, 10)
	if len(kept) != 10 || through != 10 || !tail {
		t.Fatalf("nil watermark must keep the whole page: n=%d through=%d tail=%v", len(kept), through, tail)
	}

	// Watermark 3 with page end 10: only the committed prefix persists; the end is not fully committed.
	commit3 := 3
	kept, through, tail = committedPersistPrefix(items, &commit3, 10)
	if len(kept) != 3 || through != 3 || tail {
		t.Fatalf("commit=3 must keep 1..3 through 3 and leave tail false: n=%d through=%d tail=%v", len(kept), through, tail)
	}
	for _, it := range kept {
		if it.Seq > 3 {
			t.Fatalf("projection item seq %d must be excluded", it.Seq)
		}
	}

	// Watermark reaches the end: tail may advance.
	commit10 := 10
	if _, _, tail = committedPersistPrefix(items, &commit10, 10); !tail {
		t.Fatal("commit reaching page end must prove the tail")
	}

	// Watermark beyond the page still keeps only the items present but proves the end.
	commit12 := 12
	kept, through, tail = committedPersistPrefix(items, &commit12, 10)
	if len(kept) != 10 || through != 10 || !tail {
		t.Fatalf("commit beyond page: n=%d through=%d tail=%v", len(kept), through, tail)
	}
}

func TestRememberPersistsOnlyCommittedPrefix(t *testing.T) {
	c, _, _, st := newDeltaFixture(t)
	ctx := t.Context()
	commit := 3
	page := Page{History: "h1", Items: deltaItems(10), ToSeq: ptrCommit(10), CommittedToSeq: &commit}

	if err := c.Remember(ctx, st, "pc", "s1", nil, Params{SessionID: "s1"}, page, 1); err != nil {
		t.Fatal(err)
	}
	h, err := st.ConversationHistory(ctx, "pc", "s1")
	if err != nil || h == nil {
		t.Fatalf("history missing: %v", err)
	}
	if h.TailSeq != nil {
		t.Fatalf("tail_seq must not advance past the committed prefix, got %d", *h.TailSeq)
	}
	if !logread.Covers(h.Coverage, 0, 3) {
		t.Fatalf("coverage must reach only 3, got %+v", h.Coverage)
	}
	stored := st.items[searchKey{"pc", "s1"}]
	if len(stored) != 3 {
		t.Fatalf("only committed items must be stored, got %d", len(stored))
	}

	// Once the runtime exports the whole tail, Remember advances tail_seq.
	commit10 := 10
	page.CommittedToSeq = &commit10
	if err := c.Remember(ctx, st, "pc", "s1", h, Params{SessionID: "s1"}, page, 2); err != nil {
		t.Fatal(err)
	}
	h2, _ := st.ConversationHistory(ctx, "pc", "s1")
	if h2.TailSeq == nil || *h2.TailSeq != 10 {
		t.Fatalf("fully committed page must advance tail to 10, got %+v", h2.TailSeq)
	}
}

func TestRunHistoryDeltaCapsAtCommittedPrefixAndStaysPending(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	ctx := t.Context()
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil || *p.After != 6 {
			return nil, nil
		}
		return map[string]any{
			"items":            []proto.Item{deltaNewItem(7, "committed"), deltaNewItem(8, "projection")},
			"history":          "h1",
			"from_seq":         6,
			"to_seq":           8,
			"more_after":       false,
			"committed_to_seq": 7,
		}, nil
	})
	h, err := st.ConversationHistory(ctx, "pc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	res := c.runHistoryDelta(ctx, st, "pc", "s1", h)
	if res.kind != deltaPersisted {
		t.Fatalf("delta kind = %d err=%v", res.kind, res.err)
	}
	if res.end != 7 {
		t.Fatalf("logical/observed end must stop at committed 7, got %d", res.end)
	}
	if !res.commitPending {
		t.Fatal("an uncommitted projection tail must keep the delta pending sync")
	}
	updated, _ := st.ConversationHistory(ctx, "pc", "s1")
	if updated.TailSeq == nil || *updated.TailSeq != 6 {
		t.Fatalf("tail must stay at 6 until seq 7..8 commit, got %+v", updated.TailSeq)
	}
	if !logread.Covers(updated.Coverage, 0, 7) {
		t.Fatalf("coverage should extend through committed 7: %+v", updated.Coverage)
	}
}

func ptrCommit(v int) *int { return &v }

// TestSyncLeavesProjectionTailPending verifies the Sync entry point persists only the committed prefix and does
// not settle/summarize a terminal page whose tail is still a live projection. A later fully-committed sync then
// advances the tail and completes.
func TestSyncLeavesProjectionTailPending(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	ctx := t.Context()
	seedDeltaHistory(t, st, deltaItems(6), 100)
	session := proto.Session{SessionID: "s1", Assistant: true, Rev: 100}
	host.setSession(session)
	MarkProbed(c, "pc", "s1", time.Now())

	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil || *p.After != 6 {
			return map[string]any{"items": []proto.Item{}, "history": "h1", "to_seq": 6}, nil
		}
		return map[string]any{
			"items":            []proto.Item{deltaNewItem(7, "committed"), deltaNewItem(8, "projection")},
			"history":          "h1",
			"from_seq":         6,
			"to_seq":           8,
			"more_after":       false,
			"committed_to_seq": 7,
		}, nil
	})

	if err := c.Sync(ctx, st, "pc", session); err != nil {
		t.Fatal(err)
	}
	h, _ := st.ConversationHistory(ctx, "pc", "s1")
	if h.TailSeq != nil && *h.TailSeq > 7 {
		t.Fatalf("Sync advanced tail over the projection to %d", *h.TailSeq)
	}
	if !logread.Covers(h.Coverage, 0, 7) {
		t.Fatalf("Sync coverage must reach only committed 7: %+v", h.Coverage)
	}
	if node.handoffCalls() != 0 {
		t.Fatalf("an uncommitted projection tail must not run the final summary, calls=%d", node.handoffCalls())
	}

	// Once seq 8 is exported (watermark 8), the next sync completes the tail and summarizes.
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		after := 6
		if p.After != nil {
			after = *p.After
		}
		return map[string]any{
			"items":            []proto.Item{deltaNewItem(after+1, "exported")},
			"history":          "h1",
			"from_seq":         after,
			"to_seq":           after + 1,
			"more_after":       false,
			"committed_to_seq": after + 1,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		return map[string]any{"summary": "done"}, nil
	})
	if err := c.Sync(ctx, st, "pc", session); err != nil {
		t.Fatal(err)
	}
	h2, _ := st.ConversationHistory(ctx, "pc", "s1")
	if h2.TailSeq == nil || *h2.TailSeq != 8 {
		t.Fatalf("fully committed sync must advance tail to 8, got %+v", h2.TailSeq)
	}
}
