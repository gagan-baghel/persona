package writers

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// Coverage is mended, never refused for order or overlap.
func TestDayCoverageMended(t *testing.T) {
	long := strings.Repeat("x", 40)
	c, err := mendCoverage(&RecordingCoverage{To: -5, Gaps: []CoverageGap{
		{From: 300, To: 200, Reason: " paused "},      // ends swapped
		{From: 250, To: 400, Reason: "paused"},        // overlaps the one before, same reason: one
		{From: 400, To: 450, Reason: "paused"},        // touches it, same reason: one
		{From: 420, To: 500, Reason: "interrupted"},   // overlaps another reason: starts where it ends
		{From: 430, To: 440, Reason: "erased"},        // inside one before: gone
		{From: -10, To: 10, Reason: long},             // clamped, reason cut
		{From: 600, To: 600, Reason: "lost"},          // empty
		{From: 700, To: 800, Reason: "something new"}, // unknown reason kept
		{From: 800, To: 810, Reason: GapErased},       // touches another reason: apart
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := []CoverageGap{{From: 0, To: 10, Reason: long[:maxGapReason]}, {From: 200, To: 450, Reason: "paused"}, {From: 450, To: 500, Reason: "interrupted"}, {From: 700, To: 800, Reason: "something new"},
		{From: 800, To: 810, Reason: GapErased}}
	if c.To != 0 || !slices.Equal(c.Gaps, want) {
		t.Errorf("mended %+v\nwant %+v", c, want)
	}
	// More than maxCoverageGaps: the closest joined.
	var gaps []CoverageGap
	for i := range maxCoverageGaps + 20 {
		at := float64(i * 100)
		if i%2 == 1 {
			at -= 50 // every other one closer to the one before
		}
		gaps = append(gaps, CoverageGap{From: at, To: at + 10, Reason: GapPaused})
	}
	c, _ = mendCoverage(&RecordingCoverage{To: 1e6, Gaps: gaps})
	if len(c.Gaps) != maxCoverageGaps {
		t.Fatalf("%d gaps", len(c.Gaps))
	}
	for i := 1; i < len(c.Gaps); i++ {
		if c.Gaps[i].From < c.Gaps[i-1].To {
			t.Fatalf("overlapping after joining: %+v %+v", c.Gaps[i-1], c.Gaps[i])
		}
	}
	if c.Gaps[0] != (CoverageGap{From: 0, To: 60, Reason: GapPaused}) {
		t.Errorf("first joined %+v", c.Gaps[0])
	}
	// Only gaps of the same reason are joined while that is enough, never erased ones: two paused gaps 90 s apart
	// before a paused and an interrupted one 5 s apart.
	gaps = nil
	for i := range maxCoverageGaps + 1 {
		reason := GapPaused
		if i%2 == 1 {
			reason = GapInterrupted
		}
		gaps = append(gaps, CoverageGap{From: float64(i * 100), To: float64(i*100 + 10), Reason: reason})
	}
	gaps[1].Reason, gaps[3].Reason = GapErased, GapPaused
	gaps[11].From, gaps[11].To = 1015, 1020
	c, _ = mendCoverage(&RecordingCoverage{To: 1e6, Gaps: gaps})
	if len(c.Gaps) != maxCoverageGaps || c.Gaps[1] != (CoverageGap{From: 100, To: 110, Reason: GapErased}) || c.Gaps[2] != (CoverageGap{From: 200, To: 310, Reason: GapPaused}) ||
		!slices.Contains(c.Gaps, CoverageGap{From: 1000, To: 1010, Reason: GapPaused}) || !slices.Contains(c.Gaps, CoverageGap{From: 1015, To: 1020, Reason: GapInterrupted}) {
		t.Errorf("same reason first: %d gaps, %+v", len(c.Gaps), c.Gaps[:12])
	}
	// Reasons alternating past the limit (a phone gone wrong): the closest joined whatever their reason, never erased.
	gaps = nil
	for i := range maxCoverageGaps + 10 {
		reason := GapPaused
		if i%2 == 1 {
			reason = GapInterrupted
		}
		if i == 1 {
			reason = GapErased
		}
		gaps = append(gaps, CoverageGap{From: float64(i * 20), To: float64(i*20 + 10), Reason: reason})
	}
	c, _ = mendCoverage(&RecordingCoverage{To: 1e6, Gaps: gaps})
	if len(c.Gaps) != maxCoverageGaps || c.Gaps[1] != (CoverageGap{From: 20, To: 30, Reason: GapErased}) {
		t.Errorf("alternating: %d gaps, %+v", len(c.Gaps), c.Gaps[:3])
	}
}

// checkAppend delegates to materialalgo.CheckAppend and bridges the sentinel to
// ErrBadRecording with the identical message the HTTP contract asserts.
func TestCheckAppendBridgesToBadRecording(t *testing.T) {
	from := 0
	nan := math.NaN()
	cases := []struct {
		name string
		a    RecordingAppend
		want string
	}{
		{"base", RecordingAppend{Base: 0, Revision: 1, From: &from}, "invalid recording: base is required"},
		{"revision", RecordingAppend{Base: 1, Revision: 1, From: &from}, "invalid recording: revision must be above base"},
		{"from", RecordingAppend{Base: 1, Revision: 2}, "invalid recording: from must be 0 or more"},
		{"segments", RecordingAppend{Base: 1, Revision: 2, From: &from, Segments: make([]kbwire.RecordingSegment, MaxAppendSegments+1)}, "invalid recording: at most 500 segments a request"},
		{"duration", RecordingAppend{Base: 1, Revision: 2, From: &from, Duration: &nan}, "invalid recording: duration must be a number"},
		{"segment time", RecordingAppend{Base: 1, Revision: 2, From: &from, Segments: []kbwire.RecordingSegment{{Start: nan}}}, "invalid recording: segment times must be numbers"},
		{"bookmark time", RecordingAppend{Base: 1, Revision: 2, From: &from, Bookmarks: &[]RecordingBookmark{{At: nan}}}, "invalid recording: bookmark times must be numbers"},
		{"coverage", RecordingAppend{Base: 1, Revision: 2, From: &from, Coverage: &RecordingCoverage{To: nan}}, "invalid recording: coverage.to must be a number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkAppend(&tc.a)
			if !errors.Is(err, ErrBadRecording) {
				t.Fatalf("error %v does not wrap ErrBadRecording", err)
			}
			if err.Error() != tc.want {
				t.Fatalf("error = %q, want %q", err.Error(), tc.want)
			}
		})
	}

	// A valid append has its coverage mended in place through the delegate.
	a := RecordingAppend{Base: 1, Revision: 2, From: &from, Coverage: &RecordingCoverage{To: -3}}
	if err := checkAppend(&a); err != nil {
		t.Fatal(err)
	}
	if a.Coverage == nil || a.Coverage.To != 0 {
		t.Fatalf("coverage not mended back: %+v", a.Coverage)
	}
}
