package livealgo

import (
	"reflect"
	"strings"
	"testing"
)

func TestFeedBatchOfLines(t *testing.T) {
	long := strings.Repeat("a", FeedBatchRunes/2)
	segs := []Segment{{Text: "first"}, {Text: long}, {Text: ""}, {Text: long}, {Text: "last"}}
	asks := []FeedAsk{}

	b := FeedBatchOf(segs, asks, 1, false, false)
	if b.Upto != 5 || b.LeftOut != 1 || len(b.Lines) != 2 || b.Lines[0].Text != long || b.Lines[1].Text != "last" {
		t.Fatalf("incremental batch %+v", b)
	}
	if b.SoFar || b.End {
		t.Fatalf("fresh/end flags = %v/%v", b.SoFar, b.End)
	}
	if b.Asks == nil {
		t.Fatal("Asks map must be initialized even with no asks")
	}

	fresh := FeedBatchOf(segs, asks, 1, true, false)
	if fresh.LeftOut != 2 || !fresh.SoFar {
		t.Fatalf("so-far batch %+v", fresh)
	}

	onlyEmpty := FeedBatchOf([]Segment{{Text: ""}}, nil, 0, false, false)
	if len(onlyEmpty.Lines) != 0 || onlyEmpty.Upto != 1 || onlyEmpty.LeftOut != 0 {
		t.Fatalf("only an empty position: %+v", onlyEmpty)
	}
}

func TestFeedBatchOfRuneCapAndOrder(t *testing.T) {
	// Three 4000-rune lines fit together exactly at 12000 runes; a fourth is
	// left out. The latest-first scan keeps the newest three and reverses them
	// back to oldest first.
	mk := func(prefix string, n int) Segment {
		return Segment{Start: float64(n), End: float64(n + 1), Text: strings.Repeat(prefix, n)}
	}
	segs := []Segment{mk("a", 4000), mk("b", 4000), mk("c", 4000), mk("d", 4000)}
	b := FeedBatchOf(segs, nil, 0, false, false)
	if b.LeftOut != 1 || len(b.Lines) != 3 {
		t.Fatalf("cap batch leftOut=%d lines=%d", b.LeftOut, len(b.Lines))
	}
	if got := []string{b.Lines[0].Text[:1], b.Lines[1].Text[:1], b.Lines[2].Text[:1]}; !reflect.DeepEqual(got, []string{"b", "c", "d"}) {
		t.Fatalf("order = %v, want b c d (oldest first)", got)
	}

	// A line larger than the whole cap is kept alone? No: when runes is 0 the
	// first newest oversized line does not fit, so it and every older line are
	// left out; empty positions never count.
	oversized := strings.Repeat("x", FeedBatchRunes+1)
	b = FeedBatchOf([]Segment{{Text: "old"}, {Text: oversized}, {Text: ""}, {Text: "new"}}, nil, 0, false, false)
	// "new" (3) fits first; the oversized one then fails and sets leftOut; the
	// older "old" is counted too once leftOut is already set.
	if b.LeftOut != 2 || len(b.Lines) != 1 || b.Lines[0].Text != "new" {
		t.Fatalf("oversized batch %+v", b)
	}
}

func TestFeedBatchOfAsks(t *testing.T) {
	asks := []FeedAsk{
		{ID: "a1", State: AskAnswered, Answer: "yes", Fed: false},
		{ID: "a2", State: AskAnswered, Answer: "yes", Fed: true},
		{ID: "a3", State: "pending", Answer: "", Fed: false},
		{ID: "a4", State: AskAnswered, Answer: "", Fed: false},
		{ID: "a5", State: AskAnswered, Answer: "late", Fed: false},
	}
	b := FeedBatchOf(nil, asks, 0, false, false)
	wantIDs := []AskID{"a1", "a5"}
	if got := askIDs(b.Answers); !reflect.DeepEqual(got, wantIDs) {
		t.Fatalf("incremental answers %v, want %v", got, wantIDs)
	}
	for _, id := range wantIDs {
		if !b.Asks[id] {
			t.Fatalf("Asks[%q] not set", id)
		}
	}
	if len(b.Asks) != len(wantIDs) {
		t.Fatalf("Asks = %v, want exactly the selected ids", b.Asks)
	}

	// Fresh feeds every answered ask with an answer, including ones already
	// marked fed.
	fresh := FeedBatchOf(nil, asks, 0, true, true)
	if got := askIDs(fresh.Answers); !reflect.DeepEqual(got, []AskID{"a1", "a2", "a5"}) {
		t.Fatalf("fresh answers %v", got)
	}
	if !fresh.End {
		t.Fatal("end flag not preserved")
	}
}

func TestFeedBatchOfNilSemantics(t *testing.T) {
	b := FeedBatchOf(nil, nil, 0, false, false)
	if b.Lines != nil {
		t.Fatalf("nil segs must yield nil Lines, got %#v", b.Lines)
	}
	if b.Answers != nil {
		t.Fatalf("nil asks must yield nil Answers, got %#v", b.Answers)
	}
	if b.Asks == nil || len(b.Asks) != 0 {
		t.Fatalf("Asks must be an empty non-nil map, got %#v", b.Asks)
	}
	if b.Upto != 0 {
		t.Fatalf("Upto = %d, want 0", b.Upto)
	}
}

func askIDs(asks []FeedAsk) []AskID {
	out := make([]AskID, 0, len(asks))
	for _, a := range asks {
		out = append(out, a.ID)
	}
	return out
}
