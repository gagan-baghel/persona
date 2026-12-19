package db

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538310 (real PostgreSQL storage evidence): a generation-switch full replacement reached with
// an empty committed prefix (the fixed durablehistory Remember path) atomically clears the old generation's
// conversation items and navigation projection. The derived assistant search index is reconciled separately by the
// search indexer's history-divergence prune; this test evidences that path against real Postgres.
func TestReviewGenerationSwitchClearsNavigationAndReconcilesSearchPG(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()
	const m, s = "box", "chat"

	// Seed the old generation's durable tail item.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{historyItem("old-1", 1, "old")},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed an old navigation projection row and an old search index row + cursor at h1.
	if _, err := d.pool.Exec(ctx, `INSERT INTO conversation_navigation_items
		(machine_id,session_id,history,item_id,seq,position) VALUES ($1,$2,'h1','nav-old',1,0)`, m, s); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_items
		(machine_id,session_id,seq,item_id,role,body,folded) VALUES ($1,$2,1,'search-old','user','hello','hello')`, m, s); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_cursors
		(machine_id,session_id,history,after_seq) VALUES ($1,$2,'h1',1)
		ON CONFLICT (machine_id,session_id) DO UPDATE SET history=EXCLUDED.history, after_seq=EXCLUDED.after_seq`, m, s); err != nil {
		t.Fatal(err)
	}

	count := func(table string) int {
		var n int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if got := count("conversation_items"); got == 0 {
		t.Fatal("precondition: old conversation item should exist")
	}
	if got := count("conversation_navigation_items"); got == 0 {
		t.Fatal("precondition: old navigation row should exist")
	}
	if got := count("assistant_search_items"); got != 1 {
		t.Fatalf("precondition: one old search row, got %d", got)
	}

	// The exact empty-committed-prefix generation replacement the fixed Remember now reaches: no items, from 0.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h2", ExpectedHistory: "h1",
		Revision: 101, FromSeq: 0, ThroughSeq: 0, Tail: false, Items: nil,
	}); err != nil {
		t.Fatalf("empty committed-prefix generation replacement must succeed on PostgreSQL: %v", err)
	}

	if got := count("conversation_items"); got != 0 {
		t.Fatalf("old generation conversation_items must be atomically cleared, got %d", got)
	}
	if got := count("conversation_navigation_items"); got != 0 {
		t.Fatalf("old generation navigation items must be atomically cleared, got %d", got)
	}
	h, err := d.ConversationHistory(ctx, m, s)
	if err != nil || h == nil || h.History != "h2" {
		t.Fatalf("durable history generation = %+v err=%v", h, err)
	}

	// The derived search index is not part of the durable transaction: its cursor still names h1. The search
	// indexer reconciles the new generation via PruneSearchTail at divergence 0 (the full replacement).
	var cursorHistory string
	if err := d.pool.QueryRow(ctx, `SELECT history FROM assistant_search_cursors WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&cursorHistory); err != nil {
		t.Fatal(err)
	}
	if cursorHistory != "h1" {
		t.Fatalf("precondition: search cursor should still be h1 before indexer reconciliation, got %q", cursorHistory)
	}
	if err := d.PruneSearchTail(ctx, m, s, "h2", 0, ""); err != nil {
		t.Fatalf("search generation prune failed: %v", err)
	}
	if got := count("assistant_search_items"); got != 0 {
		t.Fatalf("old search rows must be pruned for the new generation, got %d", got)
	}
	if err := d.pool.QueryRow(ctx, `SELECT history FROM assistant_search_cursors WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&cursorHistory); err != nil {
		t.Fatal(err)
	}
	if cursorHistory != "h2" {
		t.Fatalf("search cursor must advance to h2, got %q", cursorHistory)
	}
}
