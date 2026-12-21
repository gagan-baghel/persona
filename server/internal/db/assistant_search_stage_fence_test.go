package db

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// fenceStageRow builds one checksummed, chained stage row for the generation-fence tests.
func fenceStageRow(seq int, word, chain string) SearchItemRow {
	r := SearchItemRow{
		Seq: seq, ItemID: fmt.Sprintf("fence-%d#0", seq), Role: "user",
		TS: time.Date(2026, 12, 18, 9, 0, seq, 0, time.UTC), Body: word, Folded: word,
	}
	r.Checksum = SearchRowChecksum(r.Seq, r.ItemID, r.Role, r.Body, r.Folded)
	r.PrefixHash = chain
	return r
}

func stageCursorAfter(t *testing.T, d *DB, machine, session string) (int, bool) {
	t.Helper()
	var after int
	err := d.pool.QueryRow(context.Background(),
		`SELECT after_seq FROM assistant_search_stage_cursors WHERE machine_id=$1 AND session_id=$2`,
		machine, session).Scan(&after)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false
	}
	if err != nil {
		t.Fatalf("read stage cursor: %v", err)
	}
	return after, true
}

func stageItemCount(t *testing.T, d *DB, machine, session string) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM assistant_search_stage_items WHERE machine_id=$1 AND session_id=$2`,
		machine, session).Scan(&n); err != nil {
		t.Fatalf("count stage items: %v", err)
	}
	return n
}

// waitForStageLockWait polls pg_stat_activity (without a fixed sleep) until a backend is blocked on a Lock while
// touching the search rebuild/stage tables. It makes the interleaving deterministic instead of racing a timer.
func waitForStageLockWait(t *testing.T, d *DB, timeout time.Duration) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var waiting int
		err := d.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
			  AND query ILIKE '%assistant_search%'`).Scan(&waiting)
		if err == nil && waiting > 0 {
			return
		}
		select {
		case <-time.After(2 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	t.Fatal("the newer rebuild did not block on the held generation fence")
}

// TestSearchStageGenerationFenceInterleaved proves with two real PostgreSQL sessions that a worker carrying a stale
// rebuild generation cannot write the new generation's staging tables or advance its cursor past a missing prefix,
// and that an in-flight current-generation write is serialized against a rebuild replacement.
func TestSearchStageGenerationFenceInterleaved(t *testing.T) {
	ctx := context.Background()
	d := open(t)
	other := connectTestDB(t) // a second pool = a second connection/session, as another manager process would have

	const machine, session = "server", "fence-conv"

	// Generation 1 is the active rebuild.
	if err := d.ResetSearch(ctx); err != nil {
		t.Fatal(err)
	}
	rb1, ok, err := d.SearchRebuildState(ctx)
	if err != nil || !ok || rb1.Generation != "reset-1" {
		t.Fatalf("gen1 state %+v ok=%v err=%v", rb1, ok, err)
	}

	// A newer rebuild (gen2) replaces the record and clears the stage through the second session.
	if err := other.ResetSearch(ctx); err != nil {
		t.Fatal(err)
	}
	rb2, ok, err := d.SearchRebuildState(ctx)
	if err != nil || !ok || rb2.Generation != "reset-2" {
		t.Fatalf("gen2 state %+v ok=%v err=%v", rb2, ok, err)
	}

	// A stale gen-1 page tries to land a high-seq page and jump the cursor to 100. It must be refused before any write.
	stale := fenceStageRow(100, "stale-gen-one", "stale-chain")
	err = d.PutSearchStagePage(ctx, rb1.Generation, machine, session, "h-stale", 100, "stale-chain", []SearchItemRow{stale})
	if !errors.Is(err, ErrSearchRebuildStale) {
		t.Fatalf("stale gen-1 page error = %v, want ErrSearchRebuildStale", err)
	}
	// A stale tail trim is fenced the same way.
	err = d.PruneSearchStageTail(ctx, rb1.Generation, machine, session, "h-stale", 100, "stale-chain")
	if !errors.Is(err, ErrSearchRebuildStale) {
		t.Fatalf("stale gen-1 prune error = %v, want ErrSearchRebuildStale", err)
	}
	if n := stageItemCount(t, d, machine, session); n != 0 {
		t.Fatalf("stale generation polluted gen-2 stage with %d rows", n)
	}
	if after, ok := stageCursorAfter(t, d, machine, session); ok {
		t.Fatalf("stale generation advanced gen-2 stage cursor to %d", after)
	}

	// Interleaving: a gen-2 worker holds its fenced page transaction open (shared rebuild row lock + its rows).
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	held := fenceStageRow(100, "held-gen-two", "held-chain")
	if err := d.putSearchPageTx(ctx, tx, "assistant_search_stage_items", "assistant_search_stage_cursors",
		rb2.Generation, machine, session, "h-held", 100, "held-chain", []SearchItemRow{held}); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}

	// A gen-3 rebuild from the second session must wait on the held fence rather than replace the generation.
	resetDone := make(chan error, 1)
	go func() { resetDone <- other.ResetSearch(ctx) }()
	waitForStageLockWait(t, d, 10*time.Second)

	// Release the held writer; the queued gen-3 rebuild then completes and clears the held stage rows/cursor.
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-resetDone:
		if err != nil {
			t.Fatalf("gen-3 reset after fence release: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("gen-3 reset did not complete after the held transaction committed")
	}
	rb3, ok, err := d.SearchRebuildState(ctx)
	if err != nil || !ok || rb3.Generation != "reset-3" {
		t.Fatalf("gen3 state %+v ok=%v err=%v", rb3, ok, err)
	}
	if n := stageItemCount(t, d, machine, session); n != 0 {
		t.Fatalf("held gen-2 rows survived the gen-3 clear: %d", n)
	}
	if after, ok := stageCursorAfter(t, d, machine, session); ok {
		t.Fatalf("held gen-2 cursor survived the gen-3 clear at %d", after)
	}

	// The gen-3 worker rebuilds the real prefix 1..3. A rejected high cursor must not leave a gap: the cursor ends at 3.
	chain := ""
	var prefix []SearchItemRow
	for seq := 1; seq <= 3; seq++ {
		r := fenceStageRow(seq, fmt.Sprintf("gen-three word %d", seq), chain)
		chain = SearchPrefixHash(chain, r.Checksum)
		r.PrefixHash = chain
		prefix = append(prefix, r)
	}
	if err := d.PutSearchStagePage(ctx, rb3.Generation, machine, session, "h3", 3, chain, prefix); err != nil {
		t.Fatal(err)
	}
	rows, err := d.SearchStageIndexRowsAfter(ctx, machine, session, -1, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("gen-3 prefix rows = %d, want 3 (full prefix, no missing items): %+v", len(rows), rows)
	}
	for i, r := range rows {
		if r.Seq != i+1 {
			t.Fatalf("gen-3 prefix gap/order at %d: seq=%d", i, r.Seq)
		}
	}
	if after, ok := stageCursorAfter(t, d, machine, session); !ok || after != 3 {
		t.Fatalf("gen-3 cursor after prefix = %d,%v want 3,true", after, ok)
	}

	// After a swap removes the rebuild record, even the current generation's stage write is refused.
	caught := []SearchConversationKey{{MachineID: machine, SessionID: session}}
	if err := d.SwapSearchStage(ctx, rb3.Generation, rb3.TargetReset, caught); err != nil {
		t.Fatal(err)
	}
	err = d.PutSearchStagePage(ctx, rb3.Generation, machine, session, "h4", 4, chain, nil)
	if !errors.Is(err, ErrSearchRebuildStale) {
		t.Fatalf("post-swap stage write error = %v, want ErrSearchRebuildStale", err)
	}
}
