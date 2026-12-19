package livealgo

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMeetingSessionID(t *testing.T) {
	wantRoom := "f8c566f7-0dc7-4670-b267-d669b07fcb25"
	if got := MeetingSessionID("rec1", "room"); got != wantRoom {
		t.Fatalf("room id = %q, want %q", got, wantRoom)
	}
	// The recording id is lower-cased before hashing.
	if got := MeetingSessionID("REC1", "room"); got != wantRoom {
		t.Fatalf("uppercase recording gave %q, want %q", got, wantRoom)
	}
	if got := MeetingSessionID("rec1", "followup"); got == wantRoom {
		t.Fatal("different part must derive a different id")
	}
	id := MeetingSessionID("rec1", "room")
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if !uuid.MatchString(id) {
		t.Fatalf("%q is not a UUIDv4", id)
	}
	// Deterministic across calls.
	if MeetingSessionID("rec1", "room") != id {
		t.Fatal("not deterministic")
	}
}

func TestRoomStateValid(t *testing.T) {
	for _, s := range []RoomState{RoomNone, RoomStarting, RoomReady, RoomUnavailable, RoomEnded, RoomDeleted} {
		if !s.Valid() {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []RoomState{"", "active", "RUNNING"} {
		if s.Valid() {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestMeetingEnd(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("trimmed ends now", func(t *testing.T) {
		at, due := MeetingEnd(MeetingEndInput{Trimmed: true}, now)
		if !at.Equal(now) || !due {
			t.Fatalf("at=%v due=%v", at, due)
		}
	})

	t.Run("ended_at and complete", func(t *testing.T) {
		liveEnd := now.Add(-time.Hour)
		at, due := MeetingEnd(MeetingEndInput{EndedAtSet: true, Complete: true, LiveEndedAt: liveEnd}, now)
		if !at.Equal(liveEnd) || !due {
			t.Fatalf("past live end: at=%v due=%v", at, due)
		}
		// No live ended_at: the clock now is the end (cmp.Or zero, now).
		at, due = MeetingEnd(MeetingEndInput{EndedAtSet: true, Complete: true}, now)
		if !at.Equal(now) || !due {
			t.Fatalf("zero live end: at=%v due=%v", at, due)
		}
		// A live end still in the future is returned as-is; the complete
		// upload branch marks it due unconditionally (the source returns
		// cmp.Or(l.EndedAt, now), true), so a slightly ahead clock still ends.
		future := now.Add(time.Hour)
		at, due = MeetingEnd(MeetingEndInput{EndedAtSet: true, Complete: true, LiveEndedAt: future}, now)
		if !at.Equal(future) || !due {
			t.Fatalf("future live end: at=%v due=%v (source marks due)", at, due)
		}
	})

	t.Run("live ended_at waits FeedEndWait", func(t *testing.T) {
		// Exactly the wait has elapsed: due (at == now, !now.Before(at)).
		liveEnd := now.Add(-FeedEndWait)
		at, due := MeetingEnd(MeetingEndInput{LiveEndedAt: liveEnd}, now)
		if want := liveEnd.Add(FeedEndWait); !at.Equal(want) || !due {
			t.Fatalf("boundary: at=%v want=%v due=%v", at, want, due)
		}
		// Two minutes in: not yet due.
		liveEnd = now.Add(-2 * time.Minute)
		at, due = MeetingEnd(MeetingEndInput{LiveEndedAt: liveEnd}, now)
		if want := liveEnd.Add(FeedEndWait); !at.Equal(want) || due {
			t.Fatalf("waiting: at=%v want=%v due=%v", at, want, due)
		}
	})

	t.Run("stale after last update", func(t *testing.T) {
		// Exactly FeedStale since the update: due.
		updated := now.Add(-FeedStale)
		at, due := MeetingEnd(MeetingEndInput{Updated: updated}, now)
		if want := updated.Add(FeedStale); !at.Equal(want) || !due {
			t.Fatalf("stale boundary: at=%v want=%v due=%v", at, want, due)
		}
		// Recent update: not due.
		updated = now.Add(-time.Hour)
		at, due = MeetingEnd(MeetingEndInput{Updated: updated}, now)
		if want := updated.Add(FeedStale); !at.Equal(want) || due {
			t.Fatalf("recent: at=%v want=%v due=%v", at, want, due)
		}
	})
}

func TestMeetingRunning(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	if MeetingRunning(MeetingRunningInput{Trimmed: true}, now) {
		t.Fatal("trimmed recording is not running")
	}

	t.Run("recent without ended_at", func(t *testing.T) {
		in := MeetingRunningInput{Updated: now.Add(-time.Hour)}
		if !MeetingRunning(in, now) {
			t.Fatal("recent upload without ended_at should run")
		}
		// Exactly FeedStale old is not "recent" (<), and with no room it stops.
		in.Updated = now.Add(-FeedStale)
		if MeetingRunning(in, now) {
			t.Fatal("exactly FeedStale old should not run without a room")
		}
		in.Updated = now.Add(-FeedStale + time.Minute)
		if !MeetingRunning(in, now) {
			t.Fatal("just inside FeedStale should run")
		}
	})

	t.Run("ended_at set stops the stale path", func(t *testing.T) {
		in := MeetingRunningInput{EndedAtSet: true, Updated: now.Add(-time.Hour)}
		if MeetingRunning(in, now) {
			t.Fatal("an ended recording with no room should not run")
		}
	})

	t.Run("room states", func(t *testing.T) {
		for _, state := range []RoomState{RoomStarting, RoomReady, RoomUnavailable} {
			in := MeetingRunningInput{EndedAtSet: true, RoomPresent: true, RoomState: state}
			if !MeetingRunning(in, now) {
				t.Errorf("room %s should keep the meeting running", state)
			}
		}
		for _, state := range []RoomState{RoomNone, RoomEnded, RoomDeleted, ""} {
			in := MeetingRunningInput{EndedAtSet: true, RoomPresent: true, RoomState: state}
			if MeetingRunning(in, now) {
				t.Errorf("room %q should not keep the meeting running", state)
			}
		}
	})

	t.Run("stale recording still runs for a live room", func(t *testing.T) {
		in := MeetingRunningInput{Updated: now.Add(-13 * time.Hour), RoomPresent: true, RoomState: RoomReady}
		if !MeetingRunning(in, now) {
			t.Fatal("a ready room keeps a stale meeting running")
		}
	})

	t.Run("no room", func(t *testing.T) {
		in := MeetingRunningInput{EndedAtSet: true, RoomPresent: false}
		if MeetingRunning(in, now) {
			t.Fatal("nil room should not run")
		}
	})
}

func TestCutMiddle(t *testing.T) {
	if got, cut := CutMiddle("abcdefghij", 4); got != "ab\n…\nij" || !cut {
		t.Fatalf("ascii: %q %v", got, cut)
	}
	if got, cut := CutMiddle("abc", 4); got != "abc" || cut {
		t.Fatalf("short: %q %v", got, cut)
	}
	if got, cut := CutMiddle("甲乙丙丁戊己庚辛壬癸", 4); got != "甲乙\n…\n壬癸" || !cut {
		t.Fatalf("chinese: %q %v", got, cut)
	}
	if got, cut := CutMiddle("甲乙丙", 10); got != "甲乙丙" || cut {
		t.Fatalf("chinese short: %q %v", got, cut)
	}
}

func TestMeetingLinesText(t *testing.T) {
	clock := func(sec float64) string { return fmt.Sprintf("wall-%d", int(sec)) }
	segs := []Segment{
		{Start: 100, End: 102, Text: "old line"},
		{Start: 200, End: 202, Text: "new line"},
	}

	t.Run("oldest first with both clocks", func(t *testing.T) {
		got := MeetingLinesText(segs, nil, nil, clock)
		want := "[1:40 · wall-100] old line\n[3:20 · wall-200] new line"
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("from filter inclusive boundary", func(t *testing.T) {
		from := 150.0
		if got := MeetingLinesText(segs, &from, nil, clock); got != "[3:20 · wall-200] new line" {
			t.Fatalf("from=150: %q", got)
		}
		boundary := 102.0 // older End == from: kept
		if got := MeetingLinesText(segs, &boundary, nil, clock); !strings.Contains(got, "old line") {
			t.Fatalf("from=102 should keep the boundary line: %q", got)
		}
	})

	t.Run("to filter inclusive boundary", func(t *testing.T) {
		to := 150.0
		if got := MeetingLinesText(segs, nil, &to, clock); got != "[1:40 · wall-100] old line" {
			t.Fatalf("to=150: %q", got)
		}
		boundary := 200.0 // newer Start == to: kept
		if got := MeetingLinesText(segs, nil, &boundary, clock); !strings.Contains(got, "new line") {
			t.Fatalf("to=200 should keep the boundary line: %q", got)
		}
	})

	t.Run("empty selection", func(t *testing.T) {
		if got := MeetingLinesText(nil, nil, nil, clock); got != "(nothing said in that time)" {
			t.Fatalf("nil segs: %q", got)
		}
		empty := []Segment{{Start: 1, End: 2, Text: ""}}
		if got := MeetingLinesText(empty, nil, nil, clock); got != "(nothing said in that time)" {
			t.Fatalf("placeholder only: %q", got)
		}
		from := 1000.0
		if got := MeetingLinesText(segs, &from, nil, clock); got != "(nothing said in that time)" {
			t.Fatalf("filtered all: %q", got)
		}
	})

	t.Run("one line collapsed", func(t *testing.T) {
		s := []Segment{{Start: 1, End: 2, Text: "a\t b\n c  d"}}
		got := MeetingLinesText(s, nil, nil, clock)
		if !strings.Contains(got, "[0:01 · wall-1] a b c d") {
			t.Fatalf("whitespace not collapsed: %q", got)
		}
	})

	t.Run("rune cap keeps newest", func(t *testing.T) {
		many := make([]Segment, 200)
		for i := range many {
			many[i] = Segment{Start: float64(i), End: float64(i + 1), Text: fmt.Sprintf("L%03d %s", i, strings.Repeat("x", 180))}
		}
		got := MeetingLinesText(many, nil, nil, clock)
		if got == "(nothing said in that time)" {
			t.Fatal("expected capped lines")
		}
		if n := utf8.RuneCountInString(got); n > MeetingLinesRunes {
			t.Fatalf("output %d runes exceeds cap %d", n, MeetingLinesRunes)
		}
		if !strings.Contains(got, "L199") {
			t.Fatal("newest line must be kept")
		}
		if strings.Contains(got, "L000") {
			t.Fatal("oldest line should be dropped by the cap")
		}
		// The newest line is last after reversal.
		if !strings.HasSuffix(got, "L199 "+strings.Repeat("x", 180)) {
			t.Fatal("newest line should be last")
		}
	})
}
