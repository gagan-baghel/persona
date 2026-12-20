package db

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The generation guard in SearchAssistantItems must not hide results for sessions that have search rows but no
// durable history row yet (live-indexed conversations), and must keep returning same-generation hits.
func TestReviewSearchGenerationGuardPreservesLegacyAndSameGenPG(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()

	// A: search row + cursor but NO conversation_histories row (live-indexed before durable history).
	const mA, sA, wordA = "box", "live-only", "livewordalpha"
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_items
		(machine_id,session_id,seq,item_id,role,body,folded) VALUES ($1,$2,1,'live-1','user',$3,$3)`, mA, sA, wordA); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_cursors
		(machine_id,session_id,history,after_seq) VALUES ($1,$2,'h1',1)`, mA, sA); err != nil {
		t.Fatal(err)
	}
	hitsA, err := d.SearchAssistantItems(ctx, []string{mA}, []string{sA}, []string{wordA}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsA) != 1 {
		t.Fatalf("session without durable history must remain searchable, got %d hits", len(hitsA))
	}

	// B: durable history and search cursor at the same generation -> hit retained.
	const mB, sB, wordB = "box", "same-gen", "samewordbeta"
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: mB, SessionID: sB, History: "h1",
		Revision: 1, FromSeq: 0, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{historyItem("same-1", 1, wordB)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_items
		(machine_id,session_id,seq,item_id,role,body,folded) VALUES ($1,$2,1,'same-1','user',$3,$3)`, mB, sB, wordB); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_cursors
		(machine_id,session_id,history,after_seq) VALUES ($1,$2,'h1',1)`, mB, sB); err != nil {
		t.Fatal(err)
	}
	hitsB, err := d.SearchAssistantItems(ctx, []string{mB}, []string{sB}, []string{wordB}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hitsB) != 1 {
		t.Fatalf("same-generation search must return the hit, got %d", len(hitsB))
	}

	// C: two sessions in one query keep their per-conversation results independently.
	all, err := d.SearchAssistantItems(ctx, []string{mA, mB}, []string{sA, sB}, []string{"word"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("combined query must return one hit per session, got %d", len(all))
	}
}
