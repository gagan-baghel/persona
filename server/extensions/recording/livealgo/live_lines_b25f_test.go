package livealgo

import (
	"encoding/json"
	"math"
	"testing"
)

func TestWholeNumber(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
		ok   bool
	}{
		{"12", 12, true},
		{" 12 ", 12, true},
		{"0", 0, true},
		{"-5", -5, true}, // ParseInt path; the route separately rejects negatives
		{"12.0", 12, true},
		{"12.000", 12, true},
		{"9007199254740992", 9007199254740992, true},   // exactly 2^53 via ParseInt
		{"9007199254740992.0", 9007199254740992, true}, // exactly 2^53 via the float branch (guard is strict >)
		{`"12"`, 0, false}, // quoted: not a number
		{"12.5", 0, false}, // not whole
		{"null", 0, false},
		{"", 0, false},
		{"   ", 0, false},
		{"abc", 0, false},
		{"true", 0, false},
		{"9007199254740994.0", 0, false}, // a whole float strictly above 2^53
	}
	for _, c := range cases {
		got, ok := WholeNumber(json.RawMessage(c.raw))
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("WholeNumber(%q) = %d,%v want %d,%v", c.raw, got, ok, c.want, c.ok)
		}
	}
	// Exponents that decode to a whole in-range float are accepted too.
	if v, ok := WholeNumber(json.RawMessage("1e3")); !ok || v != 1000 {
		t.Errorf("WholeNumber(1e3) = %d,%v want 1000,true", v, ok)
	}
}

func TestParseLiveFrom(t *testing.T) {
	cases := []struct {
		name      string
		vals      []string
		has       bool
		wantFrom  int
		wantGiven bool
		wantOK    bool
	}{
		{"absent", nil, false, 0, false, true},
		{"zero", []string{"0"}, true, 0, true, true},
		{"positive", []string{"599"}, true, 599, true, true},
		{"empty value", []string{""}, true, 0, true, false},
		{"letter", []string{"x"}, true, 0, true, false},
		{"negative", []string{"-1"}, true, 0, true, false},
		{"decimal", []string{"1.5"}, true, 0, true, false},
		{"plus sign", []string{"+3"}, true, 0, true, false},
		{"overflow", []string{"99999999999999999999"}, true, math.MaxInt64, true, false}, // Atoi clamps and errors
		{"uses first value", []string{"7", "8"}, true, 7, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			from, given, ok := ParseLiveFrom(c.vals, c.has)
			if from != c.wantFrom || given != c.wantGiven || ok != c.wantOK {
				t.Fatalf("ParseLiveFrom = (%d,%v,%v), want (%d,%v,%v)", from, given, ok, c.wantFrom, c.wantGiven, c.wantOK)
			}
		})
	}
}

func TestLiveLines(t *testing.T) {
	seg := func(n int, text string) Segment {
		return Segment{Start: float64(n), End: float64(n + 1), Text: text, Source: "hub"}
	}

	t.Run("paging and more", func(t *testing.T) {
		segs := make([]Segment, 600)
		for i := range segs {
			text := "line"
			if i == 1 {
				text = "" // placeholder included
			}
			segs[i] = seg(i, text)
		}
		page, more := LiveLines(segs, 0)
		if len(page) != MaxLiveLines || !more {
			t.Fatalf("first page len=%d more=%v", len(page), more)
		}
		if page[0].N != 0 || page[0].Text != "line" || page[0].Source != "hub" {
			t.Fatalf("first line %+v", page[0])
		}
		if page[1].N != 1 || page[1].Text != "" {
			t.Fatalf("placeholder %+v", page[1])
		}
		if last := page[len(page)-1]; last.N != 499 {
			t.Fatalf("last n=%d", last.N)
		}
		rest, more := LiveLines(segs, 500)
		if len(rest) != 100 || more {
			t.Fatalf("second page len=%d more=%v", len(rest), more)
		}
		if rest[0].N != 500 {
			t.Fatalf("rest first n=%d", rest[0].N)
		}
		end, more := LiveLines(segs, 900)
		if len(end) != 0 || more {
			t.Fatalf("past end len=%d more=%v", len(end), more)
		}
		if end == nil {
			t.Fatal("past-end result must be a non-nil empty slice")
		}
	})

	t.Run("exact boundary no more", func(t *testing.T) {
		segs := []Segment{seg(0, "a"), seg(1, "b")}
		got, more := LiveLines(segs, 0)
		if len(got) != 2 || more {
			t.Fatalf("len=%d more=%v", len(got), more)
		}
		got, more = LiveLines(segs, 2)
		if len(got) != 0 || more {
			t.Fatalf("from==len: len=%d more=%v", len(got), more)
		}
	})

	t.Run("nil input non-nil empty", func(t *testing.T) {
		got, more := LiveLines(nil, 0)
		if got == nil || len(got) != 0 || more {
			t.Fatalf("got=%#v more=%v", got, more)
		}
	})
}
