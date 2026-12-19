package db

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538310 first-batch evidence. After a generation switch the indexer rebuilds the new
// generation in batches that may start shorter than the old generation. These tests use the real production write
// primitives and the real SearchAssistantItems read (now including the generation guard) to prove that old
// messages outside the new first batch do not reappear once the cursor has advanced to the new generation (so the
// read guard no longer masks them).
func TestReviewSearchFirstBatchAfterGenerationSwitchPG(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()
	const m, s = "box", "batch"
	at := time.Unix(1_700_000_000, 0)

	oldRows := make([]SearchItemRow, 0, 10)
	for seq := 1; seq <= 10; seq++ {
		body := fmt.Sprintf("oldgenword seq%d", seq)
		r := SearchItemRow{Seq: seq, ItemID: fmt.Sprintf("old-%d#0", seq), Role: "user", TS: at.Add(time.Duration(seq) * time.Minute),
			Body: body, Folded: body}
		r.Checksum = SearchRowChecksum(r.Seq, r.ItemID, r.Role, r.Body, r.Folded)
		oldRows = append(oldRows, r)
	}
	chain := SearchPrefixHash("chain", oldRows[0].Checksum)
	for i := 1; i < len(oldRows); i++ {
		chain = SearchPrefixHash(chain, oldRows[i].Checksum)
	}
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 10, Tail: true,
		Items: []proto.Item{historyItem("old-1", 1, "oldgenword seq1")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.PutSearchPage(ctx, m, s, "h1", 10, chain, oldRows); err != nil {
		t.Fatal(err)
	}
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: "h2", ExpectedHistory: "h1",
		Revision: 200, FromSeq: 0, ThroughSeq: 0, Tail: false,
	}); err != nil {
		t.Fatal(err)
	}

	// ---- Path A: legacy history-mismatch reset first batch (reset=true deletes every old row). ----
	newRows := []SearchItemRow{
		{Seq: 1, ItemID: "new-1#0", Role: "user", TS: at, Body: "newgenalpha one", Folded: "newgenalpha one"},
		{Seq: 2, ItemID: "new-2#0", Role: "user", TS: at.Add(time.Minute), Body: "newgenbeta two", Folded: "newgenbeta two"},
	}
	for i := range newRows {
		newRows[i].Checksum = SearchRowChecksum(newRows[i].Seq, newRows[i].ItemID, newRows[i].Role, newRows[i].Body, newRows[i].Folded)
	}
	if err := d.PutSearchItems(ctx, m, s, "h2", 2, newRows, true); err != nil {
		t.Fatal(err)
	}
	assertSearchWords(t, d, m, s,
		map[string]int{"newgenalpha": 1, "newgenbeta": 1, "oldgenword": 0, "seq10": 0, "seq3": 0},
	)

	// ---- Path B: incremental divergence prune for a common prefix. Fresh session. ----
	const m2, s2 = "box", "batch-prune"
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m2, SessionID: s2, History: "h1",
		Revision: 100, FromSeq: 0, ThroughSeq: 10, Tail: true,
		Items: []proto.Item{historyItem("old-1", 1, "oldgenword seq1")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.PutSearchPage(ctx, m2, s2, "h1", 10, chain, oldRows); err != nil {
		t.Fatal(err)
	}
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m2, SessionID: s2, History: "h2", ExpectedHistory: "h1",
		Revision: 200, FromSeq: 0, ThroughSeq: 0, Tail: false,
	}); err != nil {
		t.Fatal(err)
	}
	// New first batch keeps seq 1..2 identical to the old common prefix; divergence starts at seq 3.
	common := oldRows[:2]
	if err := d.PruneSearchTail(ctx, m2, s2, "h2", 3, common[1].PrefixHash); err != nil {
		t.Fatal(err)
	}
	if err := d.PutSearchPage(ctx, m2, s2, "h2", 2, common[1].PrefixHash, common); err != nil {
		t.Fatal(err)
	}
	// In-range common-prefix messages stay; out-of-range old seq3..10 must not reappear.
	assertSearchWords(t, d, m2, s2,
		map[string]int{"oldgenword seq1": 1, "oldgenword seq2": 1, "oldgenword seq3": 0, "oldgenword seq10": 0},
	)
}

func assertSearchWords(t *testing.T, d *DB, m, s string, want map[string]int) {
	t.Helper()
	for word, wantN := range want {
		hits, err := d.SearchAssistantItems(context.Background(), []string{m}, []string{s}, []string{word}, 20)
		if err != nil {
			t.Fatalf("search %q: %v", word, err)
		}
		if len(hits) != wantN {
			t.Fatalf("word %q: hits=%d want %d", word, len(hits), wantN)
		}
	}
}
