package durablehistory

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538268 (P1): when Answer catches up a partially committed delta whose tail is still a live
// projection (commitPending), it must not mark the change synced and must not answer with only the persisted
// prefix. The uncommitted projection is shown immediately at the current revision while the conversation stays
// dirty pending a later sync.
func TestReviewAnswerCommitPendingShowsProjectionAndStaysPending(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	// A real pending change: noteDeltaSynced would advance checked and clear Dirty.
	c.MarkChanged("pc", "s1")

	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		page := map[string]any{
			"items":            []proto.Item{deltaNewItem(7, "committed"), deltaNewItem(8, "projection")},
			"history":          "h1",
			"from_seq":         6,
			"to_seq":           8,
			"more_after":       false,
			"committed_to_seq": 7,
		}
		if p.After != nil {
			if *p.After != 6 {
				return nil, nil
			}
			return page, nil
		}
		// The full newest read the Answer must fall through to: it carries the live projection tail.
		return page, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})

	if len(page.Items) == 0 || page.Items[len(page.Items)-1].Seq != 8 {
		t.Fatalf("Answer must immediately show the uncommitted projection seq 8, got items=%+v", page.Items)
	}
	if !c.Dirty("pc", "s1") {
		t.Fatal("a commitPending delta must not mark the conversation synced")
	}
	h := deltaStored(t, st)
	if h.TailSeq != nil && *h.TailSeq > 6 {
		t.Fatalf("durable tail must stay at 6 through the projection, got %d", *h.TailSeq)
	}
	if !logread.Covers(h.Coverage, 0, 7) {
		t.Fatalf("coverage must extend only through committed 7, got %+v", h.Coverage)
	}
}
