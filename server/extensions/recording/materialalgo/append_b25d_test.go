package materialalgo

import (
	"errors"
	"math"
	"testing"
)

func validAppend() Append {
	from := 0
	return Append{
		Base:     1,
		Revision: 2,
		From:     &from,
		Segments: []Segment{{Start: 0, End: 1, Text: "hello"}},
	}
}

func TestCheckAppendValidationOrderAndMessages(t *testing.T) {
	neg := -1
	nan := math.NaN()
	inf := math.Inf(1)
	cases := []struct {
		name   string
		mutate func(*Append)
		want   string
	}{
		{"base zero", func(a *Append) { a.Base = 0 }, "base is required"},
		{"base negative", func(a *Append) { a.Base = -1 }, "base is required"},
		{"revision equal base", func(a *Append) { a.Revision = 1 }, "revision must be above base"},
		{"revision below base", func(a *Append) { a.Revision = 0 }, "revision must be above base"},
		{"from nil", func(a *Append) { a.From = nil }, "from must be 0 or more"},
		{"from negative", func(a *Append) { a.From = &neg }, "from must be 0 or more"},
		{"too many segments", func(a *Append) {
			a.Segments = make([]Segment, MaxAppendSegments+1)
		}, "at most 500 segments a request"},
		{"duration NaN", func(a *Append) { a.Duration = &nan }, "duration must be a number"},
		{"duration +Inf", func(a *Append) { a.Duration = &inf }, "duration must be a number"},
		{"segment start NaN", func(a *Append) { a.Segments = []Segment{{Start: nan, End: 1}} }, "segment times must be numbers"},
		{"segment end -Inf", func(a *Append) {
			a.Segments = []Segment{{Start: 0, End: math.Inf(-1)}}
		}, "segment times must be numbers"},
		{"bookmark at NaN", func(a *Append) {
			a.Bookmarks = &[]TranscriptBookmark{{At: nan}}
		}, "bookmark times must be numbers"},
		{"bookmark at +Inf", func(a *Append) {
			a.Bookmarks = &[]TranscriptBookmark{{At: inf}}
		}, "bookmark times must be numbers"},
		{"coverage to non-finite", func(a *Append) {
			a.Coverage = &Coverage{To: nan}
		}, "coverage.to must be a number"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := validAppend()
			tc.mutate(&a)
			err := CheckAppend(&a)
			if err == nil {
				t.Fatal("expected error")
			}
			if !errors.Is(err, ErrBadUpload) {
				t.Fatalf("expected ErrBadUpload, got %v", err)
			}
			if want := "invalid recording: " + tc.want; err.Error() != want {
				t.Fatalf("error = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestCheckAppendOrdering(t *testing.T) {
	// The first failing rule in the fixed order wins even when several are bad.
	a := validAppend()
	a.Base = 0
	a.Revision = 0 // also <= base
	a.From = nil   // also missing
	a.Segments = make([]Segment, MaxAppendSegments+1)
	a.Segments[0] = Segment{Start: math.NaN(), End: math.NaN()}
	if err := CheckAppend(&a); err == nil || err.Error() != "invalid recording: base is required" {
		t.Fatalf("expected base error first, got %v", err)
	}

	// The segment-count limit is checked before segment-time finiteness.
	a = validAppend()
	a.Segments = make([]Segment, MaxAppendSegments+1)
	for i := range a.Segments {
		a.Segments[i] = Segment{Start: math.NaN(), End: math.NaN()}
	}
	if err := CheckAppend(&a); err == nil || err.Error() != "invalid recording: at most 500 segments a request" {
		t.Fatalf("expected segment-limit error, got %v", err)
	}
}

func TestCheckAppendAcceptsBoundaries(t *testing.T) {
	from := 0
	dur := 12.5
	a := Append{
		Base:      1,
		Revision:  2,
		From:      &from,
		Segments:  make([]Segment, MaxAppendSegments), // exactly the cap is allowed
		Duration:  &dur,
		Bookmarks: &[]TranscriptBookmark{{At: 0, Label: "start"}, {At: 3.5, Label: "bm"}},
	}
	for i := range a.Segments {
		a.Segments[i] = Segment{Start: float64(i), End: float64(i + 1)}
	}
	if err := CheckAppend(&a); err != nil {
		t.Fatalf("exact cap and finite times must pass: %v", err)
	}

	// A negative-zero-ish / zero From is valid.
	zero := 0
	a = validAppend()
	a.From = &zero
	if err := CheckAppend(&a); err != nil {
		t.Fatalf("from 0 must pass: %v", err)
	}
}

func TestCheckAppendMendsCoverage(t *testing.T) {
	a := validAppend()
	a.Coverage = &Coverage{To: -5, Gaps: []Gap{{From: 300, To: 200, Reason: " paused "}, {From: 250, To: 400, Reason: "paused"}}}
	if err := CheckAppend(&a); err != nil {
		t.Fatal(err)
	}
	if a.Coverage == nil || a.Coverage.To != 0 {
		t.Fatalf("coverage not mended: %+v", a.Coverage)
	}
	want := []Gap{{From: 200, To: 400, Reason: "paused"}}
	if len(a.Coverage.Gaps) != 1 || a.Coverage.Gaps[0] != want[0] {
		t.Fatalf("gaps = %+v, want %+v", a.Coverage.Gaps, want)
	}

	// Nil coverage stays nil (MendCoverage(nil) -> nil, nil).
	a = validAppend()
	if err := CheckAppend(&a); err != nil || a.Coverage != nil {
		t.Fatalf("nil coverage: err=%v cov=%v", err, a.Coverage)
	}
}
