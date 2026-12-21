package conversationlog_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog"
)

func TestMergeCoverage(t *testing.T) {
	span := conversationlog.NewRange
	ranges := []conversationlog.Range{span(9, 10), span(8, 5), span(-1, 12), span(2, 5), span(0, 3)}
	got := span(5, 7).MergeInto(ranges)
	if !slices.Equal(got, []conversationlog.Range{span(0, 7), span(9, 10)}) || !got[0].Covers(0, 7) || got[0].Covers(0, 8) {
		t.Fatalf("coverage after merging out-of-order source pages: %v", got)
	}
}

func TestPhysicalCursors(t *testing.T) {
	end := 3
	if got := conversationlog.NewRange(8, 5).Span(&end); got != conversationlog.NewRange(3, 3) {
		t.Fatalf("past the end of a retired source: %v", got)
	}
	for _, pair := range [][2]int{{-1, 1}, {math.MaxInt, 1}, {2, math.MaxInt}, {conversationlog.MaxLogicalSeq, 1}} {
		if _, ok := conversationlog.Seq(pair[0], pair[1]); ok {
			t.Errorf("accepted offset and source %v", pair)
		}
	}
}

func TestPrefixKeepsWholeRunes(t *testing.T) {
	for budget, want := range []string{"", "a", "a", "a", "a界", "a界b"} {
		if got := conversationlog.Prefix("a界b", budget); got != want {
			t.Errorf("budget %d: got %q, want %q", budget, got, want)
		}
	}
}
