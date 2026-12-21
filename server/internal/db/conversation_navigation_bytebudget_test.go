package db

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestNavigationBackfillByteBudgetCapsDecodeAndResumes proves a backfill call stops decoding at the byte budget and
// resumes at the last decoded row, so large payloads cannot be decoded in one unbounded batch and no row is lost.
func TestNavigationBackfillByteBudgetCapsDecodeAndResumes(t *testing.T) {
	ctx := context.Background()
	d, _ := historyDB(t)
	const m, s, h = "box", "bytecap", "h1"
	const n = 40
	items := make([]proto.Item, 0, n)
	for seq := 1; seq <= n; seq++ {
		// ~4 KiB payload each so a tiny budget cuts after a few rows.
		items = append(items, proto.Item{
			ID: fmt.Sprintf("b%02d#0", seq), Seq: seq, Role: "user", Kind: proto.KindText,
			Text: strings.Repeat(fmt.Sprintf("word%02d ", seq), 600),
		})
	}
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: h, Revision: 1, ThroughSeq: n, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate a legacy history whose projection has not been backfilled yet.
	if _, err := d.pool.Exec(ctx, `DELETE FROM conversation_navigation_items WHERE machine_id=$1 AND session_id=$2`, m, s); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_history='',nav_coverage='[]',nav_clear_floor=NULL,
		nav_backfill_seq=0,nav_backfill_position=0,nav_backfill_item='',nav_backfill_done=false
		WHERE machine_id=$1 AND session_id=$2`, m, s); err != nil {
		t.Fatal(err)
	}

	// A 16 KiB decode budget with a large row limit forces multiple bounded calls.
	const budget int64 = 16 << 10
	calls := 0
	var totalProjected int
	for {
		more, err := d.backfillConversationNavigation(ctx, m, s, h, 5000, budget)
		if err != nil {
			t.Fatal(err)
		}
		calls++
		var count int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM conversation_navigation_items WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&count); err != nil {
			t.Fatal(err)
		}
		totalProjected = count
		if !more {
			break
		}
		if calls > n+2 {
			t.Fatalf("backfill did not converge under the byte budget after %d calls", calls)
		}
	}
	if calls < 2 {
		t.Fatalf("byte budget did not split the backfill into multiple calls: %d", calls)
	}
	if totalProjected != n {
		t.Fatalf("projected %d rows, want all %d after resume", totalProjected, n)
	}
	// The persisted keyset cursor reached the end (done).
	var done bool
	if err := d.pool.QueryRow(ctx, `SELECT nav_backfill_done FROM conversation_histories WHERE machine_id=$1 AND session_id=$2`, m, s).Scan(&done); err != nil {
		t.Fatal(err)
	}
	if !done {
		t.Fatal("backfill not marked done after budgeted resume")
	}
}
