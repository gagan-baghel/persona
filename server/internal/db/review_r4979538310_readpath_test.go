package db

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538310 read-path evidence against real PostgreSQL. It verifies, using the actual search and
// navigation reads, that h1 is hit before a generation switch, that navigation is immediately fenced afterwards,
// and characterizes the derived full-text search index's known eventual-consistency window (the indexer reconciles
// via PruneSearchTail).
func TestReviewGenerationSwitchReadPathEvidencePG(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()
	const m, s = "box", "chat"
	const word = "uniquewordalpha"

	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{historyItem("old-1", 1, word)},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_items
		(machine_id,session_id,seq,item_id,role,body,folded) VALUES ($1,$2,1,'search-old','user',$3,$4)`,
		m, s, word, word); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO assistant_search_cursors
		(machine_id,session_id,history,after_seq) VALUES ($1,$2,'h1',1)
		ON CONFLICT (machine_id,session_id) DO UPDATE SET history=EXCLUDED.history`, m, s); err != nil {
		t.Fatal(err)
	}

	// BEFORE: real search and navigation reads both hit the h1 message.
	beforeHits, err := d.SearchAssistantItems(ctx, []string{m}, []string{s}, []string{word}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(beforeHits) != 1 {
		t.Fatalf("precondition: search must hit the h1 message once, got %d", len(beforeHits))
	}
	beforeNav, err := d.ConversationNavigationIndex(ctx, m, s, "h1", 1, false, false, nil, nil)
	if err != nil || beforeNav.Backfill || len(beforeNav.Index.Inputs) != 1 {
		t.Fatalf("precondition: nav must serve h1 input, err=%v %+v", err, beforeNav)
	}

	// The h2 empty-committed generation replacement the fixed Remember path now reaches.
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h2", ExpectedHistory: "h1",
		Revision: 101, FromSeq: 0, ThroughSeq: 0, Tail: false, Items: nil,
	}); err != nil {
		t.Fatal(err)
	}

	// Navigation is immediately invalid: reading the old generation token is fenced; the new generation asks for backfill.
	if _, err := d.ConversationNavigationIndex(ctx, m, s, "h1", 1, false, false, nil, nil); !errors.Is(err, ErrConversationHistoryChanged) {
		t.Fatalf("old-generation nav read must be history-fenced, got err=%v", err)
	}
	newNav, err := d.ConversationNavigationIndex(ctx, m, s, "h2", 1, false, false, nil, nil)
	if err != nil || !newNav.Backfill || len(newNav.Index.Inputs) != 0 {
		t.Fatalf("new-generation nav must backfill with no rows, err=%v %+v", err, newNav)
	}

	// SEARCH MUST BE INVISIBLE IMMEDIATELY: the h2 transaction committed, no cleanup/rebuild ran yet. The old
	// generation's message must not be returned by the real user search query.
	staleHits, err := d.SearchAssistantItems(ctx, []string{m}, []string{s}, []string{word}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(staleHits) != 0 {
		t.Fatalf("old-generation search hit still visible before reconciliation: %d hit(s)", len(staleHits))
	}

	// The existing indexer reconciliation (history divergence at 0) removes the old rows and moves the cursor.
	if err := d.PruneSearchTail(ctx, m, s, "h2", 0, ""); err != nil {
		t.Fatal(err)
	}
	afterHits, err := d.SearchAssistantItems(ctx, []string{m}, []string{s}, []string{word}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterHits) != 0 {
		t.Fatalf("search must not return old-generation rows after reconciliation, got %d", len(afterHits))
	}
	var cursorHistory string
	if err := d.pool.QueryRow(ctx, `SELECT history FROM assistant_search_cursors WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&cursorHistory); err != nil {
		t.Fatal(err)
	}
	if cursorHistory != "h2" {
		t.Fatalf("search cursor must advance to h2, got %q", cursorHistory)
	}
}
