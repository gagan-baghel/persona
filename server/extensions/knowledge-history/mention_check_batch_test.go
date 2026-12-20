package kbhistory

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/sdk/go/history"
)

// A check read reaches the other unchecked mention centers that a page already covered, up to 24 positions away;
// owner anchors, checked mentions, uncovered centers and centers out of reach do not widen it, and without a
// mention context nothing is pending, so the read stays one message.
func TestHistoryCheckQueryReachesNearbyPendingChecks(t *testing.T) {
	ps := &history.PositionState{Have: [][2]int64{{0, 119}, {121, 300}}, Anchors: []history.PositionAnchor{
		{Pos: 100}, {Pos: 105, Mine: true}, {Pos: 110}, {Pos: 115, MentionChecked: true}, {Pos: 120}, {Pos: 124}, {Pos: 130},
	}}
	if q := checkQuery(ps, 100, 80); q.Around != "100" || q.Limit != 49 {
		t.Fatalf("query %+v, want around 100 reaching 124", q)
	}
	if q := checkQuery(ps, 100, 0); q.Around != "100" || q.Limit != 1 {
		t.Fatalf("without a mention context: %+v", q)
	}
	alone := &history.PositionState{Have: ps.Have, Anchors: []history.PositionAnchor{{Pos: 100}, {Pos: 130}}}
	if q := checkQuery(alone, 100, 80); q.Limit != 1 {
		t.Fatalf("a center with nothing pending in reach reads alone: %+v", q)
	}
}

// Search finds three mentions inside an owner window that was already read: one from a bot, one @all only, one
// direct. One check read answers all three (the old reads took one call each), the excluded two are dropped, the
// direct one opens its context, and what is kept is what three single reads kept.
func TestHistoryLateMentionsCheckedInOneRead(t *testing.T) {
	ht, w, st := proofFixture(t)
	configureAnchorSpans(t, ht, true, 10, 80)
	ht.cfg.Sources[0].PageLimit = 0
	ht.plan(true, nil)
	w.need = Need(ht.e.Selection(), testSource, w.chat)
	st.Plan = &w.need
	msgs := ht.src.convs["g"]
	msgs[103].Mentioned, msgs[103].SenderType = true, "bot"
	msgs[105].MentionedAll = true
	// 108 carries no flags of its own: the search hit is what makes it a mention (pages that omit flags fail open).
	if done, err := ht.d.stepPositionalMode(t.Context(), ht.e, w, st, true); err != nil || !done || !historyCovered(st.Positions.Have, 108) {
		t.Fatalf("owner page done=%v, have=%v, err=%v", done, st.Positions.Have, err)
	}
	first := len(ht.src.queries)
	ht.src.pageCap = 30
	ht.d.info.HistoryPageLimit = 90
	var hits []history.HistoryAnchor
	for _, p := range []int{103, 105, 108} {
		hits = append(hits, history.HistoryAnchor{Chat: "g", Position: msgs[p].Position, At: msgs[p].At, Mention: true})
	}
	cache := historyAnchorsCache{Anchors: hits}
	for step := 0; ; step++ {
		if step >= 12 {
			t.Fatalf("window did not converge: %+v", ht.src.queries)
		}
		done, err := ht.d.step(t.Context(), &w, &cache)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
	}
	checks := 0
	for _, q := range ht.src.queries[first:] {
		if q.Around == "103" || q.Around == "105" || q.Around == "108" {
			checks++
		}
	}
	if q := ht.src.queries[first]; q.Around != "103" || q.Limit != 11 || checks != 1 {
		t.Fatalf("checks %d, reads %+v", checks, ht.src.queries[first:])
	}
	got := ht.state("g")
	if !slices.Equal(got.Positions.Dropped, []int64{103, 105}) {
		t.Fatalf("dropped %v", got.Positions.Dropped)
	}
	if kept := ht.kept("g"); !slices.Equal(kept, span(28, 188)) {
		t.Fatalf("kept %v", kept)
	}
}
