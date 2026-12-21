package db

import (
	"context"
	"testing"
)

// TestConversationHighlightsAppliesClearFloorOnFallback proves the highlight full-text fallback applies the clear
// floor in the same read snapshot and reports it, so the backfilling / incomplete-row fallback has the same bounds
// as the projection-hit path.
func TestConversationHighlightsAppliesClearFloorOnFallback(t *testing.T) {
	ctx := context.Background()
	d, _ := historyDB(t)
	const m, s, h = "box", "hl-floor", "h1"
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: h, Revision: 10, ThroughSeq: 10, Tail: true,
		Items: navBoundaryItems(),
	}); err != nil {
		t.Fatal(err)
	}
	const floor = 5
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_clear_floor=$1 WHERE machine_id=$2 AND session_id=$3`, floor, m, s); err != nil {
		t.Fatal(err)
	}

	// Force the navigation projection to be missing (backfilling): the highlight read must fall back to the SQL query.
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_history='' WHERE machine_id=$1 AND session_id=$2`, m, s); err != nil {
		t.Fatal(err)
	}
	out, err := d.ConversationHighlights(ctx, m, s, h, 10, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.ClearFloorSeq == nil || *out.ClearFloorSeq != floor {
		t.Fatalf("highlight fallback ClearFloorSeq = %v, want %d", out.ClearFloorSeq, floor)
	}
	for _, p := range out.Inputs {
		if p.Seq <= floor {
			t.Fatalf("highlight fallback returned cleared seq %d (floor %d): %+v", p.Seq, floor, out.Inputs)
		}
	}
	if len(out.Inputs) != 5 {
		t.Fatalf("highlight fallback inputs = %d, want 5 (seq6..10)", len(out.Inputs))
	}

	// Consistency with the projection-hit path once the projection is complete and covered from the floor.
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_history=$1, nav_coverage='[{"from":5,"through":10}]'::jsonb WHERE machine_id=$2 AND session_id=$3`, h, m, s); err != nil {
		t.Fatal(err)
	}
	for {
		more, err := d.BackfillConversationNavigation(ctx, m, s, h, 500)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	// Backfill completion copies source coverage; restore the exact floor-edge coverage for the parity assertion.
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_coverage='[{"from":5,"through":10}]'::jsonb WHERE machine_id=$1 AND session_id=$2`, m, s); err != nil {
		t.Fatal(err)
	}
	proj, err := d.ConversationNavigationIndex(ctx, m, s, h, 10, true, true, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !proj.Covered {
		t.Fatalf("projection path not covered: %+v", proj)
	}
	if proj.Index.ClearFloorSeq == nil || *proj.Index.ClearFloorSeq != floor {
		t.Fatalf("projection ClearFloorSeq = %v, want %d", proj.Index.ClearFloorSeq, floor)
	}
	if len(proj.Index.Inputs) != len(out.Inputs) {
		t.Fatalf("path count mismatch: fallback %d vs projection %d", len(out.Inputs), len(proj.Index.Inputs))
	}
	for i := range out.Inputs {
		if out.Inputs[i].Seq != proj.Index.Inputs[i].Seq {
			t.Fatalf("path seq mismatch at %d: fallback %d vs projection %d", i, out.Inputs[i].Seq, proj.Index.Inputs[i].Seq)
		}
	}
}

// TestConversationHighlightsPreservesExplicitZeroFloor pins the wire-presence contract: a clear committed at seq 0 is
// a non-nil boundary the projection path reports; the highlight fallback must report it too rather than dropping it.
func TestConversationHighlightsPreservesExplicitZeroFloor(t *testing.T) {
	ctx := context.Background()
	d, _ := historyDB(t)
	const m, s, h = "box", "hl-zero-floor", "h1"
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: m, SessionID: s, History: h, Revision: 1, ThroughSeq: 3, Tail: true,
		Items: navBoundaryItems()[:3],
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories SET nav_clear_floor=0, nav_history='' WHERE machine_id=$1 AND session_id=$2`, m, s); err != nil {
		t.Fatal(err)
	}
	out, err := d.ConversationHighlights(ctx, m, s, h, 3, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.ClearFloorSeq == nil {
		t.Fatal("highlight fallback dropped an explicit zero clear floor")
	}
	if *out.ClearFloorSeq != 0 {
		t.Fatalf("clear floor = %d, want 0", *out.ClearFloorSeq)
	}
}
