package recordingview

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestParseWindow(t *testing.T) {
	cases := []struct {
		name       string
		from, to   string
		wantLo     int
		wantHi     int
		wantActive bool
		wantErr    string
	}{
		{name: "empty", wantLo: 0, wantHi: secondsPerDay},
		{name: "minutes", from: "11:30", to: "13:30", wantLo: 41400, wantHi: 48600, wantActive: true},
		{name: "seconds and surrounding space", from: " 11:30:15 ", to: "13:30:45", wantLo: 41415, wantHi: 48645, wantActive: true},
		{name: "one digit hour", from: "9:05", wantLo: 32700, wantHi: secondsPerDay, wantActive: true},
		{name: "from only", from: "23:00", wantLo: 82800, wantHi: secondsPerDay, wantActive: true},
		{name: "to only", to: "01:00", wantLo: 0, wantHi: 3600, wantActive: true},
		{name: "equal is an empty half-open window", from: "11:30", to: "11:30", wantLo: 41400, wantHi: 41400, wantActive: true},
		{name: "bad format", from: "11:30:00.5", wantErr: "from: invalid clock time"},
		{name: "missing minute", to: "11", wantErr: "to: invalid clock time"},
		{name: "bad hour", from: "24:00", wantErr: "outside 00:00:00"},
		{name: "bad minute", to: "11:60", wantErr: "outside 00:00:00"},
		{name: "bad second", to: "11:30:60", wantErr: "outside 00:00:00"},
		{name: "not a clock", from: "noon", wantErr: "from: invalid clock time"},
		{name: "too many parts", to: "11:30:00:00", wantErr: "to: invalid clock time"},
		{name: "reversed", from: "13:30", to: "11:30", wantErr: "from must not be later than to"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lo, hi, active, err := ParseWindow(tc.from, tc.to)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("ParseWindow error = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseWindow: %v", err)
			}
			if lo != tc.wantLo || hi != tc.wantHi || active != tc.wantActive {
				t.Fatalf("ParseWindow = (%d,%d,%v), want (%d,%d,%v)", lo, hi, active, tc.wantLo, tc.wantHi, tc.wantActive)
			}
		})
	}
}

func TestSelectLinesWindowBoundariesAndBookmarks(t *testing.T) {
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	rec := recordingwire.Recording{
		StartedAt: start,
		Bookmarks: []recordingwire.RecordingBookmark{{At: 8100, Label: "Decision"}},
	}
	segments := []kbwire.RecordingSegment{
		{Start: 5399, End: 5400, Text: "before-window"},
		{Start: 5400, End: 5401, Text: "window-start"},
		{Start: 5401.5, End: 5402, Text: "fractional-start"},
		{Start: 12599, End: 12600, Text: "window-last"},
		{Start: 12600, End: 12601, Text: "at-to-excluded"},
		{Start: 5000, End: 5001, Text: "   "},
	}
	lines, err := SelectLines(segments, rec, time.UTC, "11:30:00", "13:30:00")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(lines, "\n")
	for _, want := range []string{"11:30:00 window-start", "11:30:01 fractional-start", "12:15:00 [bookmark] Decision", "13:29:59 window-last"} {
		if !strings.Contains(got, want) {
			t.Errorf("window missing %q:\n%s", want, got)
		}
	}
	for _, excluded := range []string{"before-window", "at-to-excluded"} {
		if strings.Contains(got, excluded) {
			t.Errorf("window leaked %q:\n%s", excluded, got)
		}
	}
	if strings.Contains(got, "11:29:59") || strings.Contains(got, "13:30:00") {
		t.Errorf("window included a boundary line:\n%s", got)
	}

	fromOnly, err := SelectLines(segments, rec, time.UTC, "13:30", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fromOnly) != 1 || !strings.Contains(fromOnly[0], "at-to-excluded") {
		t.Fatalf("from-only window = %v", fromOnly)
	}
	toOnly, err := SelectLines(segments, rec, time.UTC, "", "11:30")
	if err != nil {
		t.Fatal(err)
	}
	if len(toOnly) != 1 || !strings.Contains(toOnly[0], "before-window") {
		t.Fatalf("to-only window = %v", toOnly)
	}
	empty, err := SelectLines(segments, rec, time.UTC, "11:30", "11:30")
	if err != nil {
		t.Fatal(err)
	}
	if len(empty) != 0 {
		t.Fatalf("equal window returned %v", empty)
	}
}

func TestSelectLinesAfterMidnightUsesClockOfDay(t *testing.T) {
	start := time.Date(2030, 1, 2, 23, 50, 0, 0, time.UTC)
	rec := recordingwire.Recording{StartedAt: start}
	segments := []kbwire.RecordingSegment{
		{Start: 300, End: 301, Text: "before-midnight"},
		{Start: 900, End: 901, Text: "after-midnight"},
	}
	lines, err := SelectLines(segments, rec, time.UTC, "00:00", "01:00")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "00:05:00 after-midnight") {
		t.Fatalf("after-midnight window = %v", lines)
	}
	lines, err = SelectLines(segments, rec, time.UTC, "23:00", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "23:55:00 before-midnight") {
		t.Fatalf("late-evening window = %v", lines)
	}
}

func TestHourIndexGroupsSpeakersSegmentsAndBookmarks(t *testing.T) {
	start := time.Date(2030, 1, 2, 10, 0, 0, 0, time.UTC)
	rec := recordingwire.Recording{
		StartedAt: start,
		Bookmarks: []recordingwire.RecordingBookmark{{At: 4815, Label: "Budget decision"}},
	}
	segments := []kbwire.RecordingSegment{
		{Start: 3720, End: 3725, Text: "Alpha says the budget is approved", Speaker: "s1", N: 101},
		{Start: 6000, End: 6004, Text: "Beta agrees", Speaker: "s2", N: 102},
		{Start: 7140, End: 7144, Text: "Alpha follows up", Speaker: "s1", N: 103},
		{Start: 11100, End: 11104, Text: "Later topic", Speaker: "s1", N: 201},
	}
	speakers := &kbwire.DetailSpeakers{People: []kbwire.DetailSpeakerPerson{{ID: "s1", Name: "Alice"}, {ID: "s2", Name: "Bob"}}}
	index := HourIndex(segments, rec, time.UTC, speakers)
	for _, want := range []string{
		"[transcript hour index; local recording time]",
		"11:00-11:59: 4 lines",
		"speakers Alice",
		"Bob",
		"segments 101-103",
		`bookmarks 11:20:15 "Budget decision"`,
		"13:00-13:59: 1 lines",
		`from="HH:MM" to="HH:MM"`,
		`section="messages" offset=<line> limit=<n>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("hour index missing %q:\n%s", want, index)
		}
	}
	if strings.Contains(index, "12:00-12:59") {
		t.Fatalf("index listed an empty hour:\n%s", index)
	}
	if strings.Index(index, "11:00-11:59") > strings.Index(index, "13:00-13:59") {
		t.Fatalf("hours are not in recording order:\n%s", index)
	}
	if got := HourIndex(nil, recordingwire.Recording{StartedAt: start}, time.UTC, speakers); got != "" {
		t.Fatalf("empty transcript index = %q", got)
	}
}

func TestHourIndexLimitsBookmarkAndSpeakerDetails(t *testing.T) {
	start := time.Date(2030, 1, 2, 6, 0, 0, 0, time.UTC)
	rec := recordingwire.Recording{
		StartedAt: start,
		Bookmarks: []recordingwire.RecordingBookmark{
			{At: 3660, Label: "one"},
			{At: 3720, Label: "two"},
			{At: 3780, Label: "three"},
		},
	}
	segments := make([]kbwire.RecordingSegment, 0, 5)
	for i, speaker := range []string{"s1", "s2", "s3", "s4"} {
		segments = append(segments, kbwire.RecordingSegment{Start: float64(3600 + i), Text: "words", Speaker: kbwire.SpeakerID(speaker)})
	}
	index := HourIndex(segments, rec, time.UTC, nil)
	if !strings.Contains(index, "(+1 more)") {
		t.Fatalf("bookmark overflow not summarized:\n%s", index)
	}
	if strings.Contains(index, "s4 ") {
		t.Fatalf("more than three speakers shown:\n%s", index)
	}
	if !strings.Contains(index, "s1") {
		t.Fatalf("speaker id fallback missing:\n%s", index)
	}
}
