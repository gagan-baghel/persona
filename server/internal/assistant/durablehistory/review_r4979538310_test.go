package durablehistory

import (
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538310: a generation-switch full replacement whose new generation has an empty
// committed prefix must still atomically replace the old generation (clearing its coverage and stored
// items/navigation). The uncommitted projection items of the new generation must not be persisted.
func TestReviewRememberGenerationSwitchEmptyCommitClearsOld(t *testing.T) {
	c, _, _, st := newDeltaFixture(t)
	ctx := t.Context()

	if err := st.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "pc", SessionID: "s1", History: "h-old", Revision: 100,
		FromSeq: 0, ThroughSeq: 6, Tail: true, Items: deltaItems(6),
	}); err != nil {
		t.Fatal(err)
	}
	prev, err := st.ConversationHistory(ctx, "pc", "s1")
	if err != nil || prev == nil {
		t.Fatalf("seed old generation: %v", err)
	}

	commitZero := 0
	fromZero, toTwo := 0, 2
	page := Page{
		History:        "h-new",
		Items:          []proto.Item{deltaNewItem(1, "proj-one"), deltaNewItem(2, "proj-two")},
		FromSeq:        &fromZero,
		ToSeq:          &toTwo,
		CommittedToSeq: &commitZero,
	}
	if err := c.Remember(ctx, st, "pc", "s1", prev, Params{SessionID: "s1"}, page, 101); err != nil {
		t.Fatalf("generation switch with empty committed prefix must persist the replacement: %v", err)
	}

	h, err := st.ConversationHistory(ctx, "pc", "s1")
	if err != nil || h == nil {
		t.Fatalf("history missing after switch: %v", err)
	}
	if h.History != "h-new" {
		t.Fatalf("history generation = %q, want h-new", h.History)
	}
	if logread.Covers(h.Coverage, 1, 6) || logread.Covers(h.Coverage, 0, 6) {
		t.Fatalf("old generation coverage must be cleared, got %+v", h.Coverage)
	}
	if n := len(st.items[searchKey{"pc", "s1"}]); n != 0 {
		t.Fatalf("old items and uncommitted projections must not be stored, got %d rows", n)
	}
	if h.TailSeq != nil {
		t.Fatalf("tail_seq must be cleared for the new uncommitted generation, got %d", *h.TailSeq)
	}
}
