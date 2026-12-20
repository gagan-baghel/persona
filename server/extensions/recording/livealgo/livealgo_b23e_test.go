package livealgo

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCutBytesUTF8Boundary(t *testing.T) {
	// ASCII is cut byte-exact.
	if got := CutBytes("abcdef", 3); got != "abc" {
		t.Fatalf("ascii cut = %q", got)
	}
	if got := CutBytes("abc", 10); got != "abc" {
		t.Fatalf("n over length = %q", got)
	}
	// A Chinese rune is three bytes; cutting at byte 2 backs up to the rune start.
	s := "中文字" // 9 bytes
	if got := CutBytes(s, 4); got != "中" {
		t.Fatalf("cut at 4 = %q, want %q", got, "中")
	}
	if got := CutBytes(s, 3); got != "中" {
		t.Fatalf("cut at 3 = %q, want %q", got, "中")
	}
	if got := CutBytes(s, 1); got != "" {
		t.Fatalf("cut at 1 = %q, want empty", got)
	}
	if got := CutBytes(s, 9); got != s {
		t.Fatalf("cut at full length = %q", got)
	}
}

func TestTopicLine(t *testing.T) {
	if got := TopicLine(" Export\n cap \t x "); got != "Export cap x" {
		t.Fatalf("topicLine = %q", got)
	}
	// Invalid UTF-8 is replaced rather than kept.
	if got := TopicLine("a\xffb"); !strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("invalid utf8 not replaced: %q", got)
	}
}

func TestTopicStateClosedSet(t *testing.T) {
	for _, s := range []TopicState{TopicDone, TopicCurrent, TopicOpen} {
		if !s.Valid() {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range []TopicState{"", "DONE", "other"} {
		if s.Valid() {
			t.Errorf("%q should be invalid", s)
		}
	}
}

func TestCleanTopicsAcceptsAndNormalizes(t *testing.T) {
	at := 12.5
	got, err := CleanTopics([]Topic{
		{Title: " Export\n cap ", State: " Done ", At: &at, Note: "kept\tat 4 MB"},
		{Title: "b", State: TopicCurrent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d", len(got))
	}
	if got[0].Title != "Export cap" || got[0].State != TopicDone || got[0].Note != "kept at 4 MB" {
		t.Fatalf("normalized topic 0: %+v", got[0])
	}
	if got[0].At == nil || *got[0].At != 12.5 {
		t.Fatalf("at not copied: %+v", got[0].At)
	}
	if got[1].State != TopicCurrent {
		t.Fatalf("current state = %q", got[1].State)
	}
	// An empty list cleans to nil, not an empty non-nil slice.
	if none, err := CleanTopics(nil); err != nil || none != nil {
		t.Fatalf("nil input: none=%v err=%v", none, err)
	}
}

func TestCleanTopicsLimits(t *testing.T) {
	one := func(title string, state TopicState) Topic { return Topic{Title: title, State: state} }
	twenty := make([]Topic, MaxTopics)
	for i := range twenty {
		twenty[i] = one("t", TopicOpen)
	}
	cases := map[string]struct {
		topics []Topic
		want   string
	}{
		"too many": {append(twenty, one("x", TopicOpen)), "21 topics, over the 20"},
		"long title": {
			[]Topic{{Title: strings.Repeat("字", MaxTopicTitle+1), State: TopicOpen}},
			"topic 1's title is 81 characters, over the 80",
		},
		"empty title": {[]Topic{{Title: " \n ", State: TopicOpen}}, "topic 1 has no title"},
		"bad state":   {[]Topic{one("a", TopicState("paused"))}, `state is "paused", not done, current or open`},
		"two current": {[]Topic{one("a", TopicCurrent), one("b", "Current")}, "2 topics are current"},
		"long note": {
			[]Topic{{Title: "a", State: TopicOpen, Note: strings.Repeat("n", MaxTopicNote+1)}},
			"topic 1's note is 201 characters, over the 200",
		},
		"negative at": {
			[]Topic{{Title: "a", State: TopicOpen, At: ptrFloat(-1)}},
			"topic 1's at is not 0 or more seconds",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CleanTopics(c.topics)
			if !errors.Is(err, ErrBadTopics) {
				t.Fatalf("error %v does not wrap ErrBadTopics", err)
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want substring %q", err, c.want)
			}
		})
	}
}

func TestCleanTopicsNaNAndInf(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1)} {
		_, err := CleanTopics([]Topic{{Title: "a", State: TopicOpen, At: &v}})
		if !errors.Is(err, ErrBadTopics) {
			t.Fatalf("v=%v err=%v", v, err)
		}
	}
}

func TestLiveClock(t *testing.T) {
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, time.UTC)
	if got := LiveClock(start, 65, time.UTC); got != "14:01" {
		t.Fatalf("clock = %q", got)
	}
	// The zone is applied: 14:00 UTC is 23:00 in a +09:00 zone.
	loc := time.FixedZone("JST", 9*3600)
	if got := LiveClock(start, 0, loc); got != "23:00" {
		t.Fatalf("zone clock = %q", got)
	}
}

func TestHighlightMinute(t *testing.T) {
	cases := map[string][2]any{
		"9:05":     {"09:05", true},
		"09:05":    {"09:05", true},
		"23:59":    {"23:59", true},
		"[ 9:05 ]": {"09:05", true},
		"24:00":    {"", false},
		"9:60":     {"", false},
		"009:05":   {"", false},
		"1:02:03":  {"", false},
		"9":        {"", false},
		"":         {"", false},
	}
	for in, want := range cases {
		got, ok := HighlightMinute(in)
		if ok != want[1].(bool) || got != want[0].(string) {
			t.Errorf("HighlightMinute(%q) = (%q,%v), want (%q,%v)", in, got, ok, want[0], want[1])
		}
	}
}

func TestCleanHighlightsNormalizes(t *testing.T) {
	got, err := CleanHighlights([]HighlightSaid{
		{Text: " Keep\n the\tcap ", SaidAt: " [9:05] "},
		{Text: strings.Repeat("字", MaxHighlightText), SaidAt: "[ 23:59 ]"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Text != "Keep the cap" || got[0].SaidAt != "09:05" {
		t.Fatalf("first = %+v", got[0])
	}
	if got[1].SaidAt != "23:59" || utf8.RuneCountInString(got[1].Text) != MaxHighlightText {
		t.Fatalf("second = %+v", got[1])
	}
	if none, err := CleanHighlights(nil); err != nil || none != nil {
		t.Fatalf("nil: %v %v", none, err)
	}
}

func TestCleanHighlightsLimits(t *testing.T) {
	four := []HighlightSaid{{Text: "a", SaidAt: "0:00"}, {Text: "b", SaidAt: "0:01"}, {Text: "c", SaidAt: "0:02"}, {Text: "d", SaidAt: "0:03"}}
	cases := map[string]struct {
		said []HighlightSaid
		want string
	}{
		"too many":   {append(four, HighlightSaid{Text: "x", SaidAt: "0:00"}), "5 highlights, over the 4"},
		"malformed":  {[]HighlightSaid{{Malformed: true}}, "highlight 1 is not an object"},
		"empty text": {[]HighlightSaid{{Text: "  ", SaidAt: "0:00"}}, "highlight 1 has no text"},
		"long text": {
			[]HighlightSaid{{Text: strings.Repeat("字", MaxHighlightText+1), SaidAt: "0:00"}},
			"highlight 1's text is 81 characters, over the 80 a highlight may have",
		},
		"bad minute": {[]HighlightSaid{{Text: "a", SaidAt: "24:00"}}, `said_at is "24:00"`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CleanHighlights(c.said)
			if !errors.Is(err, ErrBadHighlights) || err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestHighlightsResolvedAndLines(t *testing.T) {
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, time.UTC)
	segs := []Segment{
		{Start: 60, End: 90, Text: "one"},       // 14:01
		{Start: 120, End: 150, Text: "two"},     // 14:02
		{Start: 61, End: 88, Text: "one again"}, // 14:01 duplicate minute
	}
	clocks := []string{"14:01", "14:02", "14:01"}
	if at, end, ok := HighlightLines(segs, clocks, "14:01"); !ok || at != 60 || end != 90 {
		t.Fatalf("first minute window = %v %v %v", at, end, ok)
	}
	if at, end2, ok := HighlightLines(segs, clocks, "14:02"); !ok || at != 120 || end2 != 150 {
		t.Fatalf("second minute = %v %v %v", at, end2, ok)
	}
	if _, _, ok := HighlightLines(segs, clocks, "14:09"); ok {
		t.Fatal("missing minute must be false")
	}
	// A placeholder (empty text) never counts as a clock.
	if _, _, ok := HighlightLines([]Segment{{Start: 1, End: 2, Text: ""}}, []string{""}, "14:00"); ok {
		t.Fatal("empty-text segment must not match")
	}

	clean := []HighlightSaid{{Text: "b", SaidAt: "14:02"}, {Text: "a", SaidAt: "14:01"}}
	got, err := HighlightsResolved(clean, segs, start, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	// Stable sort by At: 14:01 (60) before 14:02 (120).
	if len(got) != 2 || got[0].Text != "a" || got[0].At != 60 || got[0].End != 90 || got[1].At != 120 {
		t.Fatalf("resolved = %+v", got)
	}
	if _, err := HighlightsResolved([]HighlightSaid{{Text: "x", SaidAt: "14:09"}}, segs, start, time.UTC); !errors.Is(err, ErrBadHighlights) {
		t.Fatalf("missing line err = %v", err)
	}
	if none, err := HighlightsResolved(nil, segs, start, time.UTC); err != nil || none != nil {
		t.Fatalf("empty clean: %v %v", none, err)
	}
}

func TestLatestLines(t *testing.T) {
	line := func(c string, n int) Segment { return Segment{Text: strings.Repeat(c, n)} }
	segs := []Segment{line("a", 5000), line("b", 5000), {}, line("c", 5000), line("d", 5000)}
	got := LatestLines(segs, MaterialLiveRunes)
	if len(got) != 3 || got[0].Text != strings.Repeat("b", 2000) || got[1].Text != segs[3].Text || got[2].Text != segs[4].Text {
		t.Fatalf("got %d lines, first %d runes", len(got), len([]rune(got[0].Text)))
	}
	if got := LatestLines([]Segment{line("中", 3), {}}, 2); len(got) != 1 || got[0].Text != "中中" {
		t.Fatalf("runes: %+v", got)
	}
	if got := LatestLines(nil, MaterialLiveRunes); len(got) != 0 {
		t.Fatalf("none: %+v", got)
	}
}

func TestLatestPhotos(t *testing.T) {
	long := []Photo{{N: 1, Text: "old"}, {N: 2, Caption: "ab", Text: "cdefgh"}, {N: 3, Text: "xyz"}}
	if got := LatestPhotos(long, 7); len(got) != 2 || got[0] != (Photo{N: 2, Caption: "ab", Text: "cd"}) || got[1].N != 3 {
		t.Fatalf("latest %+v", got)
	}
	// The bound holds for captions and notes too: the older photo is cut to what
	// is left, caption first.
	full := []Photo{
		{N: 1, Caption: strings.Repeat("c", 200), Text: "t", Note: strings.Repeat("n", 1000)},
		{N: 2, Text: strings.Repeat("x", MaterialPhotoRunes-1)},
	}
	got := LatestPhotos(full, MaterialPhotoRunes)
	words := 0
	for _, p := range got {
		words += utf8.RuneCountInString(p.Caption + p.Text + p.Note)
	}
	if words != MaterialPhotoRunes || len(got) != 2 || got[0] != (Photo{N: 1, Caption: "c"}) {
		t.Fatalf("%d runes: %+v", words, got[0])
	}
	if got := LatestPhotos([]Photo{{N: 1, Caption: "ab", Text: "cd", Note: "ef"}}, 5); got[0] != (Photo{N: 1, Caption: "ab", Text: "cd", Note: "e"}) {
		t.Fatalf("cut %+v", got)
	}
	// Photos with no words are skipped.
	if got := LatestPhotos([]Photo{{N: 1}, {N: 2, Text: "x"}}, 10); len(got) != 1 || got[0].N != 2 {
		t.Fatalf("empty photo not skipped: %+v", got)
	}
}

func TestMaterialMinutes(t *testing.T) {
	m := Minutes{
		Title: "T", When: "W", Attendees: []string{"a", "b"},
		Points:    []MinutesPoint{{Text: "p", Who: "ada"}},
		Decisions: []MinutesItem{{Text: "d"}},
		Actions:   []MinutesAction{{Who: "ada", What: "do", By: "Fri", DueDate: "2026-11-13", TodoID: "t1"}},
		Open:      []MinutesItem{{Text: "o"}},
	}
	got := MaterialMinutes(m)
	if got.Title != "T" || got.When != "W" || len(got.Attendees) != 2 || got.Attendees[0] != "a" {
		t.Fatalf("header %+v", got)
	}
	if len(got.Points) != 1 || got.Points[0] != (MinutesPoint{Text: "p", Who: "ada"}) {
		t.Fatalf("points %+v", got.Points)
	}
	if len(got.Decisions) != 1 || got.Decisions[0].Text != "d" {
		t.Fatalf("decisions %+v", got.Decisions)
	}
	if len(got.Actions) != 1 || got.Actions[0].TodoID != "t1" || got.Actions[0].DueDate != "2026-11-13" {
		t.Fatalf("actions %+v", got.Actions)
	}
	if len(got.Open) != 1 || got.Open[0].Text != "o" {
		t.Fatalf("open %+v", got.Open)
	}
	// Slices are clones for attendees; the source is not aliased.
	m.Attendees[0] = "changed"
	if got.Attendees[0] != "a" {
		t.Fatal("attendees not cloned")
	}
}

func TestCalendarHintTitle(t *testing.T) {
	if CalendarHintTitle(nil) != "" {
		t.Fatal("nil calendar")
	}
	if CalendarHintTitle(&Calendar{Title: "Sync"}) != "Sync" {
		t.Fatal("title")
	}
}

func TestTermsOf(t *testing.T) {
	terms := TermsOf("Design review with Ada")
	for _, w := range []string{"design", "review", "ada"} {
		if !terms[w] {
			t.Errorf("missing term %q in %v", w, terms)
		}
	}
	// Stop words are dropped.
	for _, w := range []string{"the", "with", "and", "to"} {
		if terms[w] {
			t.Errorf("stop word %q kept", w)
		}
	}
	// A single latin letter is too short; a two-rune word is kept.
	if TermsOf("a")["a"] {
		t.Error("single latin rune should not be a word term")
	}
	if !TermsOf("ab")["ab"] {
		t.Error("two-rune latin word missing")
	}
	// Han scripts produce adjacent pairs and a lone character.
	han := TermsOf("设计")
	if !han["设计"] {
		t.Errorf("han pair missing: %v", han)
	}
	if han["设"] || han["计"] {
		// Two Han characters form only the pair, no lone singles.
		t.Errorf("lone han runes should not be emitted for a run of two: %v", han)
	}
	lone := TermsOf("设")
	if !lone["设"] {
		t.Errorf("lone han char missing: %v", lone)
	}
}

func TestBuildMeetingTermsAndScore(t *testing.T) {
	tm := BuildMeetingTerms("design review", "Design review", "Design sync", []string{"Ada", "Bo"})
	if !tm.question["design"] || !tm.question["review"] {
		t.Fatalf("question terms %v", tm.question)
	}
	if len(tm.titles) != 2 { // the duplicate own/hint after fold is deduped only when equal; here differ
		t.Fatalf("titles %v", tm.titles)
	}
	// Own and hint that fold to the same title are de-duplicated.
	dedup := BuildMeetingTerms("q", "Same Title", "same title", nil)
	if len(dedup.titles) != 1 || dedup.titles[0] != "same title" {
		t.Fatalf("dedup titles %v", dedup.titles)
	}
	if len(tm.attendees) != 2 || tm.attendees[0] != "ada" {
		t.Fatalf("attendees %v", tm.attendees)
	}

	earlier := &EarlierMeeting{
		ID:   "e1",
		Name: "Design review",
		Minutes: Minutes{
			Title:     "Design review",
			Attendees: []string{"ada"},
			Points:    []MinutesPoint{{Text: "we discussed the design"}, {Text: "review notes"}},
		},
		Projects: []EarlierProject{{Name: "Design System", Status: ProjectActive}},
	}
	score := tm.ScoreEarlierMeeting(earlier)
	// Exact title +8, question terms in minutes +3 each, title terms +2 each,
	// attendee overlap +2: the score must be strongly positive.
	if score < 15 {
		t.Fatalf("score = %d, want a strong match", score)
	}
	// An unrelated meeting scores lower.
	other := &EarlierMeeting{Minutes: Minutes{Title: "Weekly cooking", Points: []MinutesPoint{{Text: "pasta recipe"}}}}
	if got := tm.ScoreEarlierMeeting(other); got >= score {
		t.Fatalf("unrelated score %d >= match %d", got, score)
	}
}

func TestProjectStatusClosedSet(t *testing.T) {
	for _, s := range []ProjectStatus{ProjectActive, ProjectPaused, ProjectDone} {
		if !s.Valid() {
			t.Errorf("%q valid", s)
		}
	}
	if ProjectStatus("ignored").Valid() {
		t.Error("ignored status must be invalid")
	}
}

func TestLiveTitleDueBoundaries(t *testing.T) {
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, time.UTC)
	now := start.Add(5 * time.Minute)
	base := func() TitleDueInput {
		return TitleDueInput{Chars: 5000, Updated: start, Kind: RecordingMeeting}
	}
	if LiveTitleDue(base(), now) != true {
		t.Error("fresh unnamed meeting with enough text should be due")
	}
	notDue := func(mut func(*TitleDueInput), msg string) {
		in := base()
		mut(&in)
		if LiveTitleDue(in, now) {
			t.Error(msg)
		}
	}
	notDue(func(in *TitleDueInput) { in.Kind = RecordingDay }, "a day recording is never due a live title")
	notDue(func(in *TitleDueInput) { in.Complete = true }, "complete recording not due")
	notDue(func(in *TitleDueInput) { in.Trimmed = true }, "trimmed recording not due")
	notDue(func(in *TitleDueInput) { in.Renamed = "Owner" }, "renamed recording not due")
	notDue(func(in *TitleDueInput) { in.Title = "Phone title" }, "titled recording not due")
	notDue(func(in *TitleDueInput) { in.CalendarTitle = "Sync" }, "calendar-named recording not due")
	for _, src := range []TitleSource{TitleSourceSummary, TitleSourceMinutes} {
		in := base()
		in.AITitleFrom = src
		if LiveTitleDue(in, now) {
			t.Errorf("source %q is settled and not due", src)
		}
	}
	notDue(func(in *TitleDueInput) { in.Chars = LiveTitleFirstChars - 1 }, "too little text not due")
	notDue(func(in *TitleDueInput) { in.LiveTitles = LiveTitleMax }, "max calls reached not due")
	notDue(func(in *TitleDueInput) { in.Updated = now.Add(-(LiveTitleStale + time.Minute)) }, "stale upload not due")
	// After a first call, the minimum interval and doubling gate apply.
	in := base()
	in.LiveTitles = 1
	in.LiveTitleAt = now.Add(-time.Minute) // less than LiveTitleEvery
	in.LiveTitleChars = 250
	if LiveTitleDue(in, now) {
		t.Error("too soon after last call not due")
	}
	in.LiveTitleAt = now.Add(-(LiveTitleEvery + time.Minute))
	in.Chars = 499 // >= FirstChars (400) but < 2*250
	if LiveTitleDue(in, now) {
		t.Error("text not doubled since last call not due")
	}
	in.Chars = 500 // exactly 2*250: the gate is Chars < 2*chars, so it passes
	if !LiveTitleDue(in, now) {
		t.Error("text exactly doubled should be due once interval passed")
	}
}

func TestTitleLine(t *testing.T) {
	if got := TitleLine("  “**导出**  上限” "); got != "导出 上限" {
		t.Errorf("TitleLine %q", got)
	}
	if got := TitleLine(strings.Repeat("长", 80)); len([]rune(got)) != TitleRunes || !strings.HasSuffix(got, "…") {
		t.Errorf("a long title: %q", got)
	}
	if got := TitleLine("Plain title"); got != "Plain title" {
		t.Errorf("plain title %q", got)
	}
}

func TestHeadAndTail(t *testing.T) {
	if got := HeadAndTail(strings.Repeat("a", 10)+strings.Repeat("b", 10), 3, 4); got != "aaa\n…（中间省略）…\nbbbb" {
		t.Errorf("headAndTail %q", got)
	}
	short := strings.Repeat("a", 7)
	if got := HeadAndTail(short, 3, 4); got != short {
		t.Errorf("short input should pass through: %q", got)
	}
	// Rune-safe slicing on CJK.
	s := strings.Repeat("中", 10)
	got := HeadAndTail(s, 2, 2)
	if !strings.HasPrefix(got, "中中") || !strings.HasSuffix(got, "中中") {
		t.Errorf("cjk head/tail %q", got)
	}
}

func ptrFloat(v float64) *float64 { return &v }
