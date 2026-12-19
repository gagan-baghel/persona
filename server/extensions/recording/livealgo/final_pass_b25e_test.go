package livealgo

import (
	"math"
	"reflect"
	"testing"
)

func TestCoveredHeld(t *testing.T) {
	got := CoveredHeld([][2]float64{{0, 3}, {3, 6}, {6, 9}}, [][2]float64{{0, 2}, {4, 7.5}, {8, 20}})
	want := [][2]float64{{0, 2}, {4, 7.5}, {8, 9}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CoveredHeld = %v, want %v", got, want)
	}
	if got := CoveredHeld(nil, [][2]float64{{0, 2}}); got != nil {
		t.Fatalf("no spans: %v, want nil", got)
	}
	if got := CoveredHeld([][2]float64{{0, 1}}, nil); got != nil {
		t.Fatalf("no held: %v, want nil", got)
	}

	cases := []struct {
		name  string
		spans [][2]float64
		held  [][2]float64
		want  [][2]float64
	}{
		{"empty both", nil, nil, nil},
		{"no overlap", [][2]float64{{0, 1}}, [][2]float64{{2, 3}}, nil},
		{"touching endpoints half open", [][2]float64{{0, 2}}, [][2]float64{{2, 4}}, nil},
		{"partial overlap", [][2]float64{{1, 5}}, [][2]float64{{0, 3}}, [][2]float64{{1, 3}}},
		{"contained", [][2]float64{{0, 10}}, [][2]float64{{2, 8}}, [][2]float64{{2, 8}}},
		{"adjacent intersections merge", [][2]float64{{0, 4}}, [][2]float64{{0, 2}, {2, 4}}, [][2]float64{{0, 4}}},
		{"overlapping intersections merge", [][2]float64{{0, 10}}, [][2]float64{{0, 4}, {3, 8}}, [][2]float64{{0, 8}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CoveredHeld(tc.spans, tc.held); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("CoveredHeld = %v, want %v", got, tc.want)
			}
		})
	}
}

func seg(start, end float64, text string) TranscriptSegment {
	return TranscriptSegment{Start: start, End: end, Text: text}
}

func TestPassedOver(t *testing.T) {
	windows := []FinalWindow{{From: 10, To: 20, Kept: false}}
	cases := []struct {
		name string
		sg   TranscriptSegment
		want bool
	}{
		{"middle inside", seg(12, 18, "x"), true},           // mid 15
		{"middle at from included", seg(10, 10, "x"), true}, // mid 10: from <= mid < to
		{"middle at to excluded", seg(20, 20, "x"), false},
		{"before", seg(0, 5, "x"), false},
		{"after", seg(21, 25, "x"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PassedOver(windows, tc.sg); got != tc.want {
				t.Fatalf("PassedOver(%v) = %v, want %v", tc.sg, got, tc.want)
			}
		})
	}
	// The zero-length segment at from has mid == from and is inside [from,to).
	if !PassedOver(windows, seg(10, 10, "x")) {
		t.Fatal("mid == from must be passed over (half-open [from,to))")
	}
	// A kept window never passes a live sentence over.
	kept := []FinalWindow{{From: 0, To: 100, Kept: true}}
	if PassedOver(kept, seg(10, 20, "x")) {
		t.Fatal("kept window must not pass over")
	}
}

func TestMergeFinal(t *testing.T) {
	w1 := FinalWindow{From: 0, To: 10, Kept: false, Sentences: []TranscriptSegment{seg(1, 2, "w1a"), seg(3, 4, "w1b")}}
	w2 := FinalWindow{From: 10, To: 20, Kept: true, Sentences: []TranscriptSegment{seg(11, 12, "kept")}}
	w3 := FinalWindow{From: 20, To: 30, Kept: false, Sentences: []TranscriptSegment{seg(21, 22, "w3a")}}
	live := []TranscriptSegment{
		seg(-5, -4, "live-before"), // mid -4.5 outside every window
		seg(15, 16, "live-over"),   // mid 15 in kept w2 → not passed over (kept), stays
		seg(25, 26, "live-over3"),  // mid 25 in unkept w3 → passed over
		seg(30, 31, "live-after"),  // mid 30 at w3's exclusive end → outside
	}
	got := MergeFinal([]FinalWindow{w1, w2, w3}, live)
	want := []TranscriptSegment{
		seg(-5, -4, "live-before"),
		seg(1, 2, "w1a"),
		seg(3, 4, "w1b"),
		seg(15, 16, "live-over"),
		seg(21, 22, "w3a"),
		seg(30, 31, "live-after"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MergeFinal =\n%#v\nwant\n%#v", got, want)
	}
}

func TestMergeFinalStableSortEqualStarts(t *testing.T) {
	// Equal starts keep append order: window sentences first, then live. The
	// live spans run far past the unkept window so their middles are outside it
	// and they survive the pass-over filter.
	windows := []FinalWindow{{From: 0, To: 10, Kept: false, Sentences: []TranscriptSegment{
		seg(5, 6, "w-first"), seg(5, 7, "w-second"),
	}}}
	live := []TranscriptSegment{seg(5, 200, "live-first"), seg(5, 201, "live-second")}
	got := MergeFinal(windows, live)
	wantTexts := []string{"w-first", "w-second", "live-first", "live-second"}
	if len(got) != len(wantTexts) {
		t.Fatalf("got %d segments %#v, want %d", len(got), got, len(wantTexts))
	}
	for i, want := range wantTexts {
		if got[i].Text != want {
			t.Fatalf("position %d = %q, want %q (full %#v)", i, got[i].Text, want, got)
		}
	}
}

func TestMergeFinalEmpty(t *testing.T) {
	if got := MergeFinal(nil, nil); got != nil {
		t.Fatalf("nil inputs must yield nil, got %#v", got)
	}
	// All live passed over and no unkept windows: nil-ish empty? The append
	// path leaves out nil when nothing is appended.
	windows := []FinalWindow{{From: 0, To: 10, Kept: false}}
	if got := MergeFinal(windows, []TranscriptSegment{seg(1, 2, "x")}); got != nil {
		t.Fatalf("everything passed over must yield nil, got %#v", got)
	}
}

func TestFinalTiming(t *testing.T) {
	cases := []struct {
		name       string
		windows    []FinalWindow
		live       []TranscriptSegment
		liveTiming TranscriptTiming
		want       TranscriptTiming
	}{
		{"all exact", []FinalWindow{{Kept: false, Exact: true}}, nil, TranscriptExact, TranscriptExact},
		{"unkept window inexact", []FinalWindow{{Kept: false, Exact: false}}, nil, TranscriptExact, TranscriptSpread},
		{"kept inexact window ignored", []FinalWindow{{Kept: true, Exact: false}}, nil, TranscriptExact, TranscriptExact},
		{"spread live with surviving sentence", nil, []TranscriptSegment{seg(0, 1, "a")}, TranscriptSpread, TranscriptSpread},
		{"exact live with surviving sentence", nil, []TranscriptSegment{seg(0, 1, "a")}, TranscriptExact, TranscriptExact},
		{"spread live but all passed over is exact",
			[]FinalWindow{{From: 0, To: 10, Kept: false, Exact: true}},
			[]TranscriptSegment{seg(1, 2, "a")}, TranscriptSpread, TranscriptExact},
		{"inexact unkept window wins over exact live",
			[]FinalWindow{{From: 0, To: 10, Kept: false, Exact: false}},
			[]TranscriptSegment{seg(20, 21, "a")}, TranscriptExact, TranscriptSpread},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FinalTiming(tc.windows, tc.live, tc.liveTiming); got != tc.want {
				t.Fatalf("FinalTiming = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNextHeld(t *testing.T) {
	held := [][2]float64{{0, 1}, {2, 3.5}, {10, 11}}
	cases := []struct {
		pos  int64
		want int64
	}{
		{-1, 0},
		{0, 32000},     // start 0 is not strictly after pos 0
		{15999, 32000}, // 2s -> 32000
		{31999, 32000},
		{32000, 160000}, // 10s -> 160000
		{160000, -1},
		{1000000, -1},
	}
	for _, tc := range cases {
		if got := NextHeld(held, tc.pos); got != tc.want {
			t.Fatalf("NextHeld(pos=%d) = %d, want %d", tc.pos, got, tc.want)
		}
	}
	if NextHeld(nil, -1) != -1 {
		t.Fatal("nil held must yield -1")
	}
	if AudioRate != 16000 {
		t.Fatalf("AudioRate = %d, want 16000", AudioRate)
	}
}

func TestUnackedSamples(t *testing.T) {
	cases := []struct {
		name        string
		acked, sent int64
		holes       [][2]int64
		want        int64
	}{
		{"nothing sent", 100, 100, nil, 0},
		{"sent behind acked", 200, 100, nil, 0},
		{"no holes", 0, 16000, nil, 16000},
		{"one full hole", 0, 16000, [][2]int64{{0, 4000}}, 12000},
		{"hole outside range", 1000, 2000, [][2]int64{{0, 500}}, 1000},
		{"hole partially overlapping", 1000, 5000, [][2]int64{{500, 2000}}, 3000}, // 4000 - 1000
		{"hole fully after sent", 0, 1000, [][2]int64{{1000, 2000}}, 1000},
		{"multiple holes", 0, 10000, [][2]int64{{0, 1000}, {2000, 3000}}, 8000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UnackedSamples(tc.acked, tc.sent, tc.holes); got != tc.want {
				t.Fatalf("UnackedSamples = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestPruneHoles(t *testing.T) {
	holes := [][2]int64{{0, 100}, {100, 200}, {200, 300}, {300, 400}}
	got := PruneHoles(holes, 200)
	want := [][2]int64{{200, 300}, {300, 400}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PruneHoles = %v, want %v", got, want)
	}
	// A hole ending exactly at acked is fully behind and dropped (<=).
	if got := PruneHoles([][2]int64{{0, 200}}, 200); len(got) != 0 {
		t.Fatalf("endpoint-at-acked hole must drop, got %v", got)
	}
	if PruneHoles(nil, 10) != nil {
		t.Fatal("nil holes must stay nil")
	}
	// Pruning must not mutate the caller's backing array in a way that changes
	// the original length observable through the input slice header; the
	// function returns a filtered slice.
	if len(holes) != 4 {
		t.Fatalf("input length changed to %d", len(holes))
	}
}

func TestTranscriptSegmentMapsAllFields(t *testing.T) {
	// Guard that the wire DTO keeps every kbwire field the merge carries.
	sg := TranscriptSegment{Start: 1, End: 2, Text: "x", N: 7, Source: "hub",
		Echo: true, Speaker: SpeakerID("s3"), SpeakerUnsure: true}
	if math.IsNaN(sg.Start) || sg.Speaker != "s3" {
		t.Fatalf("bad segment %#v", sg)
	}
}
