package db

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538341 (real PostgreSQL behavior): a revision-growth partial write clears tail_seq via
// reconcileSameGenerationRevision. A further partial write after that clear must still succeed, while the full
// tail-page fence, generation replacement fence and stale-revision tail checks keep rejecting.
func TestReviewRevisionBumpClearsTailThenPartialWriteSucceeds(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()

	// 1. A verified full tail at revision 100. The first insert has no expected history yet.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: "box", SessionID: "chat", History: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{historyItem("first", 1, "first")},
	}); err != nil {
		t.Fatal(err)
	}

	// 2. A revision-growth PARTIAL write (Tail=false) at rev 200. It must succeed and clear tail_seq.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: "box", SessionID: "chat", History: "h1", ExpectedHistory: "h1",
		Revision: 200, FromSeq: 1, ThroughSeq: 2, Tail: false,
		Items: []proto.Item{historyItem("next", 2, "next")},
	}); err != nil {
		t.Fatalf("revision-growth partial write rejected: %v", err)
	}
	h, err := d.ConversationHistory(ctx, "box", "chat")
	if err != nil || h == nil {
		t.Fatalf("history read: %v", err)
	}
	if h.TailSeq != nil {
		t.Fatalf("revision growth must clear tail_seq, got %d", *h.TailSeq)
	}

	// 3. The reviewer's core case: another partial write AFTER tail_seq was cleared must still succeed.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: "box", SessionID: "chat", History: "h1", ExpectedHistory: "h1",
		Revision: 201, FromSeq: 2, ThroughSeq: 3, Tail: false,
		Items: []proto.Item{historyItem("after-clear", 3, "after-clear")},
	}); err != nil {
		t.Fatalf("partial write after tail_seq cleared rejected: %v", err)
	}
	h, _ = d.ConversationHistory(ctx, "box", "chat")
	if h.Revision != 201 || h.TailSeq != nil {
		t.Fatalf("unexpected history after second partial: rev=%d tail=%v", h.Revision, h.TailSeq)
	}
	if !logread.Covers(h.Coverage, 0, 3) {
		t.Fatalf("partial ranges must merge to cover 0..3: %+v", h.Coverage)
	}

	// 4. Guards are not relaxed: a stale-revision full tail is still rejected.
	staleTail := ConversationPage{
		MachineID: "box", SessionID: "chat", History: "h1", ExpectedHistory: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 3, Tail: true,
		Items: []proto.Item{historyItem("stale-tail", 3, "stale-tail")},
	}
	if err := d.PutConversationPage(ctx, staleTail); !errors.Is(err, ErrConversationHistoryChanged) {
		t.Fatalf("stale full-tail write must be fenced, got %v", err)
	}

	// 5. A partial generation replacement (non-zero from_seq on an existing row) is still rejected.
	partialGen := ConversationPage{
		MachineID: "box", SessionID: "chat", History: "h2", ExpectedHistory: "h1",
		Revision: 201, FromSeq: 2, ThroughSeq: 3, Tail: false,
		Items: []proto.Item{historyItem("gen2", 3, "gen2")},
	}
	if err := d.PutConversationPage(ctx, partialGen); !errors.Is(err, ErrConversationHistoryChanged) {
		t.Fatalf("partial generation replacement must be fenced, got %v", err)
	}
}
