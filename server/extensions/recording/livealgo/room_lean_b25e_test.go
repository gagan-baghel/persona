package livealgo

import (
	"testing"
	"time"
)

func TestRoomSpan(t *testing.T) {
	seg := func(start, end float64, text string) Segment {
		return Segment{Start: start, End: end, Text: text}
	}
	cases := []struct {
		name      string
		segs      []Segment
		fed, at   int
		wantFrom  float64
		wantTo    float64
		wantRunes int
		wantSeen  bool
	}{
		{name: "nil", segs: nil, fed: 0, at: 0},
		{name: "empty", segs: []Segment{}, fed: 0, at: 0},
		{name: "only empty positions", segs: []Segment{{Text: ""}, {Text: ""}}, fed: 2, at: 0},
		{name: "single", segs: []Segment{seg(10, 12.5, "abc")}, fed: 1, at: 0, wantFrom: 10, wantTo: 12.5, wantRunes: 3, wantSeen: true},
		{name: "aggregates min start max end and runes", segs: []Segment{
			seg(20, 22, "ab"), seg(5, 9, "cde"), seg(9, 19, "f"),
		}, fed: 3, at: 0, wantFrom: 5, wantTo: 22, wantRunes: 6, wantSeen: true},
		{name: "skips empty text", segs: []Segment{seg(1, 2, "a"), {Start: 3, End: 4, Text: ""}, seg(4, 5, "bb")},
			fed: 3, at: 0, wantFrom: 1, wantTo: 5, wantRunes: 3, wantSeen: true},
		{name: "counts runes not bytes", segs: []Segment{seg(0, 1, "一二三四五")}, fed: 1, at: 0,
			wantFrom: 0, wantTo: 1, wantRunes: 5, wantSeen: true},
		{name: "starts at feed position", segs: []Segment{seg(0, 1, "old"), seg(10, 11, "new")},
			fed: 2, at: 1, wantFrom: 10, wantTo: 11, wantRunes: 3, wantSeen: true},
		{name: "at clamps past fed end", segs: []Segment{seg(0, 1, "a")}, fed: 1, at: 9, wantSeen: false},
		{name: "negative at clamps to zero", segs: []Segment{seg(2, 3, "ab")}, fed: 1, at: -5,
			wantFrom: 2, wantTo: 3, wantRunes: 2, wantSeen: true},
		{name: "fed clamps past len", segs: []Segment{seg(2, 3, "ab")}, fed: 99, at: 0,
			wantFrom: 2, wantTo: 3, wantRunes: 2, wantSeen: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			from, to, runes := RoomSpan(tc.segs, tc.fed, tc.at)
			if !tc.wantSeen {
				if from != 0 || to != 0 || runes != 0 {
					t.Fatalf("RoomSpan = (%v,%v,%d), want zero span", from, to, runes)
				}
				return
			}
			if from != tc.wantFrom || to != tc.wantTo || runes != tc.wantRunes {
				t.Fatalf("RoomSpan = (%v,%v,%d), want (%v,%v,%d)", from, to, runes, tc.wantFrom, tc.wantTo, tc.wantRunes)
			}
		})
	}
}

func TestRoomCompactDue(t *testing.T) {
	const span = 45 * 60 // seconds
	line := func(from, to float64, runes int) Segment {
		return Segment{Start: from, End: to, Text: repeatRunes("a", runes)}
	}
	cases := []struct {
		name   string
		segs   []Segment
		fed    int
		spanAt int
		want   bool
	}{
		{name: "exact both thresholds", segs: []Segment{line(0, span, 10000)}, fed: 1, want: true},
		{name: "span one second short", segs: []Segment{line(0, span-1, 50000)}, fed: 1, want: false},
		{name: "runes one short", segs: []Segment{line(0, span, 9999)}, fed: 1, want: false},
		{name: "span long runes huge", segs: []Segment{line(600, 600+span, 25000)}, fed: 1, want: true},
		{name: "nil nothing", segs: nil, fed: 0, want: false},
		{name: "spanAt excludes the first line", segs: []Segment{line(0, span, 10000), line(span, span+1, 1)}, fed: 2, spanAt: 1, want: false},
		{name: "spanAt beyond fed", segs: []Segment{line(0, span, 10000)}, fed: 1, spanAt: 3, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RoomCompactDue(tc.segs, tc.fed, tc.spanAt); got != tc.want {
				t.Fatalf("RoomCompactDue = %v, want %v", got, tc.want)
			}
		})
	}
	if RoomCompactSpan != 45*time.Minute || RoomCompactRunes != 10000 {
		t.Fatalf("limits drifted: %v / %d", RoomCompactSpan, RoomCompactRunes)
	}
}

func TestRoomListsDue(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name     string
		listsDue bool
		listsAt  time.Time
		now      time.Time
		want     bool
	}{
		{name: "explicit due", listsDue: true, listsAt: now, now: now, want: true},
		{name: "never showed lists", listsAt: time.Time{}, now: now, want: true},
		{name: "exactly every interval old", listsAt: now.Add(-RoomListsEvery), now: now, want: true},
		{name: "one second before interval", listsAt: now.Add(-RoomListsEvery + time.Second), now: now, want: false},
		{name: "fresh enough", listsAt: now.Add(-time.Minute), now: now, want: false},
		{name: "clock slightly behind listsAt", listsAt: now.Add(time.Minute), now: now, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RoomListsDue(tc.listsDue, tc.listsAt, tc.now); got != tc.want {
				t.Fatalf("RoomListsDue = %v, want %v", got, tc.want)
			}
		})
	}
	if RoomListsEvery != 30*time.Minute {
		t.Fatalf("RoomListsEvery = %v, want 30m", RoomListsEvery)
	}
}

func repeatRunes(s string, n int) string {
	r := []rune(s)
	out := make([]rune, 0, n)
	for len(out) < n {
		out = append(out, r...)
	}
	return string(out[:n])
}
