package histguard

import (
	"context"
	"testing"
)

func TestLiveReadContext(t *testing.T) {
	base := context.Background()
	if LiveRead(base) {
		t.Fatal("default context should not enable LiveRead")
	}
	live := WithLiveRead(base)
	if !LiveRead(live) {
		t.Fatal("WithLiveRead did not enable LiveRead")
	}
	cached := WithoutLiveRead(live)
	if LiveRead(cached) {
		t.Fatal("WithoutLiveRead did not clear parent LiveRead")
	}
}

func TestFrozenSegmentContextAndCoverage(t *testing.T) {
	base := context.Background()
	if HasFrozenSegment(base) {
		t.Fatal("default context should not report HasFrozenSegment")
	}
	if _, _, ok := FrozenSegment(base); ok {
		t.Fatal("default context should not return FrozenSegment")
	}

	ctx := WithFrozenSegment(base, "gen-1", 12)
	if !HasFrozenSegment(ctx) {
		t.Fatal("HasFrozenSegment = false, want true")
	}
	hist, end, ok := FrozenSegment(ctx)
	if !ok || hist != "gen-1" || end != 12 {
		t.Fatalf("FrozenSegment = (%q, %d, %v), want (gen-1, 12, true)", hist, end, ok)
	}

	if gotEnd, covered := FrozenCovered(ctx, "gen-1", func(from, through int) bool {
		return from == 0 && through == 12
	}); !covered || gotEnd != 12 {
		t.Fatalf("FrozenCovered matching = (%d, %v), want (12, true)", gotEnd, covered)
	}
	if _, covered := FrozenCovered(ctx, "gen-2", func(int, int) bool { return true }); covered {
		t.Fatal("FrozenCovered accepted mismatched generation")
	}
	if _, covered := FrozenCovered(ctx, "gen-1", func(int, int) bool { return false }); covered {
		t.Fatal("FrozenCovered accepted incomplete coverage")
	}
	if _, covered := FrozenCovered(ctx, "gen-1", nil); covered {
		t.Fatal("FrozenCovered accepted nil covers callback")
	}

	zeroEnd := WithFrozenSegment(base, "gen-1", 0)
	if !HasFrozenSegment(zeroEnd) {
		t.Fatal("HasFrozenSegment should still report marker presence for end=0")
	}
	if _, _, ok := FrozenSegment(zeroEnd); ok {
		t.Fatal("FrozenSegment should reject end <= 0")
	}
	emptyGen := WithFrozenSegment(base, "", 5)
	if _, _, ok := FrozenSegment(emptyGen); ok {
		t.Fatal("FrozenSegment should reject empty generation")
	}
}

func TestPageMetaReachesTheNearestCaller(t *testing.T) {
	RecordPageMeta(context.Background(), true, true) // nobody asked: nothing to tell, and no panic
	var outer, inner [][2]bool
	ctx := WithPageMeta(context.Background(), func(coverage, payload bool) { outer = append(outer, [2]bool{coverage, payload}) })
	RecordPageMeta(ctx, true, false)
	nested := WithPageMeta(ctx, func(coverage, payload bool) { inner = append(inner, [2]bool{coverage, payload}) })
	RecordPageMeta(nested, false, true)
	if len(outer) != 1 || outer[0] != [2]bool{true, false} {
		t.Fatalf("outer caller was told %v, want one [true false]", outer)
	}
	if len(inner) != 1 || inner[0] != [2]bool{false, true} {
		t.Fatalf("nested caller was told %v, want one [false true]", inner)
	}
}
