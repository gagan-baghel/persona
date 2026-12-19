package durablehistory

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// pgRevisionTailStore wraps the in-memory pageStore and faithfully reproduces PostgreSQL's
// reconcileSameGenerationRevision: a same-generation revision advance on a non-tail write clears tail_seq
// (the old end is no proof of the new end). The plain fake keeps the old TailSeq, which hides the caller bug
// under review r4979538341.
type pgRevisionTailStore struct {
	*pageStore
}

func (s *pgRevisionTailStore) PutConversationPage(ctx context.Context, p db.ConversationPage) error {
	k := searchKey{p.MachineID, p.SessionID}
	s.mu.Lock()
	prevRev, hadTail := int64(0), false
	if prev := s.history[k]; prev != nil {
		prevRev = prev.Revision
		hadTail = prev.TailSeq != nil
	}
	s.mu.Unlock()

	if err := s.pageStore.PutConversationPage(ctx, p); err != nil {
		return err
	}
	if !p.Tail && hadTail && p.Revision > prevRev {
		s.mu.Lock()
		if h := s.history[k]; h != nil && h.History == p.History {
			h.TailSeq = nil
		}
		s.mu.Unlock()
	}
	return nil
}

// Review thread r4979538341 (caller side): when a revision-growth partial delta clears tail_seq in the store,
// persistHistoryDelta must not unconditionally return deltaFallback. The committed interval is continuously
// covered, so runHistoryDelta returns deltaPersisted with commitPending; the temporary projection tail is shown
// live but not stored.
func TestReviewRunHistoryDeltaRevBumpTailClearStillPersistedPending(t *testing.T) {
	c, host, node, _ := newDeltaFixture(t)
	ctx := t.Context()
	fake := newPageStore()
	st := &pgRevisionTailStore{pageStore: fake}

	seedDeltaHistory(t, fake, deltaItems(6), 100)                              // tail_seq=6, revision=100
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 200}) // revision growth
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
	if err != nil || h == nil || h.TailSeq == nil || *h.TailSeq != 6 {
		t.Fatalf("seed tail state wrong: %+v err=%v", h, err)
	}

	res := c.runHistoryDelta(ctx, st, "pc", "s1", h)
	if res.kind != deltaPersisted {
		t.Fatalf("revision-growth partial delta must be deltaPersisted, got kind=%d err=%v", res.kind, res.err)
	}
	if !res.commitPending {
		t.Fatal("the uncommitted projection tail must keep commitPending=true")
	}
	if res.end != 7 {
		t.Fatalf("logical end must stop at committed 7, got %d", res.end)
	}

	updated, _ := st.ConversationHistory(ctx, "pc", "s1")
	if updated.TailSeq != nil {
		t.Fatalf("revision growth must clear tail_seq (PostgreSQL behavior), got %d", *updated.TailSeq)
	}
	if !logread.Covers(updated.Coverage, 0, 7) {
		t.Fatalf("committed interval must stay continuously covered: %+v", updated.Coverage)
	}
	rows := fake.items[searchKey{"pc", "s1"}]
	has7, has8 := false, false
	for _, row := range rows {
		if row.Item.Seq == 8 {
			has8 = true
		}
		if row.Item.Seq == 7 {
			has7 = true
		}
	}
	if has8 {
		t.Fatal("the uncommitted projection seq 8 must not be persisted")
	}
	if !has7 {
		t.Fatalf("committed seq 7 must be stored, rows=%d", len(rows))
	}
}
