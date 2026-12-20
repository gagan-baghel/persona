package db

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// navBoundaryItems builds ten simple user text messages seq 1..10.
func navBoundaryItems() []proto.Item {
	items := make([]proto.Item, 0, 10)
	for seq := 1; seq <= 10; seq++ {
		items = append(items, proto.Item{
			ID: string(rune('a'+seq-1)) + "#0", Seq: seq, Role: "user", Kind: proto.KindText,
			Text: "question number " + string(rune('0'+seq)),
			TS:   time.Date(2026, 12, 10, 8, 0, seq, 0, time.UTC),
		})
	}
	return items
}

// seedNavBoundary seeds a fully projected conversation and then shapes the navigation snapshot to the exclusive
// lower-bound edge: clearFloor=5 (visible (5,10]) and navCoverage starts at From=6, which under the (From,Through]
// contract covers only (6,10] and therefore does NOT prove the first visible seq6. When deleteFirst is true the seq6
// projection row is removed to make the missing first item concrete.
func seedNavBoundary(t *testing.T, coverageJSON string, deleteFirst bool) *DB {
	t.Helper()
	d, _ := historyDB(t)
	ctx := context.Background()
	if err := d.PutConversationPage(ctx, ConversationPage{
		MachineID: "box", SessionID: "boundary", History: "h1", Revision: 10, ThroughSeq: 10, Tail: true,
		Items: navBoundaryItems(),
	}); err != nil {
		t.Fatal(err)
	}
	for {
		more, err := d.BackfillConversationNavigation(ctx, "box", "boundary", "h1", 500)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	if _, err := d.pool.Exec(ctx, `UPDATE conversation_histories
		SET nav_clear_floor = 5, nav_coverage = $1::jsonb
		WHERE machine_id='box' AND session_id='boundary'`, coverageJSON); err != nil {
		t.Fatal(err)
	}
	if deleteFirst {
		if _, err := d.pool.Exec(ctx, `DELETE FROM conversation_navigation_items
			WHERE machine_id='box' AND session_id='boundary' AND seq = 6`); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// TestConversationNavigationExclusiveLowerBoundIndex proves the full index validates coverage from the exclusive
// floor (not floor+1): a coverage range whose From is the first visible seq must be rejected as incomplete so the
// caller falls back / backfills instead of serving an index missing its first visible item.
func TestConversationNavigationExclusiveLowerBoundIndex(t *testing.T) {
	ctx := context.Background()

	// Edge: coverage (6,10] excludes the first visible seq6, which is also absent from the projection.
	d := seedNavBoundary(t, `[{"from":6,"through":10}]`, true)
	res, err := d.ConversationNavigationIndex(ctx, "box", "boundary", "h1", 10, false, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Covered || !res.Backfill {
		t.Fatalf("first-visible-missing boundary was served from projection: %+v (want Covered=false Backfill=true)", res)
	}

	// The correct edge: coverage (5,10] includes seq6 and every visible item; the index is covered.
	d2 := seedNavBoundary(t, `[{"from":5,"through":10}]`, false)
	res2, err := d2.ConversationNavigationIndex(ctx, "box", "boundary", "h1", 10, false, false, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Covered || res2.Backfill {
		t.Fatalf("coverage starting at the floor should be covered: %+v", res2)
	}
	if res2.Index.ClearFloorSeq == nil || *res2.Index.ClearFloorSeq != 5 {
		t.Fatalf("clear floor not reported on covered index: %+v", res2.Index.ClearFloorSeq)
	}
	if res2.Index.Total != 5 {
		t.Fatalf("visible index total = %d, want 5 (seq6..10)", res2.Index.Total)
	}
}

// TestConversationNavigationExclusiveLowerBoundPreview mirrors the index boundary for preview windows: coverage is
// validated from max(seq-1, floor), the exclusive lower edge of the requested window.
func TestConversationNavigationExclusiveLowerBoundPreview(t *testing.T) {
	ctx := context.Background()
	d := seedNavBoundary(t, `[{"from":6,"through":10}]`, true)
	req := proto.InputPreviewRequest{
		SessionID: "boundary",
		Positions: []proto.UserInputRef{{ID: "f#0", Seq: 6}},
	}
	res, err := d.ConversationNavigationPreviews(ctx, "box", "boundary", "h1", req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Covered || !res.Backfill {
		t.Fatalf("preview with missing first item was served from projection: %+v (want Backfill)", res)
	}

	// A request starting above the gap (seq7) is inside the (6,10] coverage and stays covered.
	req7 := proto.InputPreviewRequest{
		SessionID: "boundary",
		Positions: []proto.UserInputRef{{ID: "g#0", Seq: 7}},
	}
	res7, err := d.ConversationNavigationPreviews(ctx, "box", "boundary", "h1", req7)
	if err != nil {
		t.Fatal(err)
	}
	if !res7.Covered || res7.Backfill {
		t.Fatalf("preview fully inside coverage should be covered: %+v", res7)
	}
}
