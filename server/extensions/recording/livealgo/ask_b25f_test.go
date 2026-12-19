package livealgo

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestHeardLines(t *testing.T) {
	segs := []Segment{
		{Start: 90, End: 100, Text: "overlapping"},
		{Start: 50, End: 55, Text: "ends exactly at the boundary"},
		{Start: 40, End: 54.9, Text: "ends just before the window"},
		{Start: 100, End: 104, Text: "starts exactly at at"},
		{Start: 100.1, End: 105, Text: "starts just after at"},
		{Start: 60, End: 62, Text: ""}, // placeholder, never heard
		{Start: 120, End: 130, Text: "far in the future"},
	}
	got := HeardLines(segs, 100)
	want := []string{"overlapping", "ends exactly at the boundary", "starts exactly at at"}
	if len(got) != len(want) {
		t.Fatalf("got %d lines %+v, want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].Text != w {
			t.Fatalf("line %d = %q, want %q", i, got[i].Text, w)
		}
	}

	// No match keeps the host's nil result, for nil and empty input alike.
	if got := HeardLines(nil, 100); got != nil {
		t.Fatalf("nil input: got non-nil %#v", got)
	}
	if got := HeardLines([]Segment{}, 100); got != nil {
		t.Fatalf("empty input: got non-nil %#v", got)
	}
	if got := HeardLines([]Segment{{Start: 0, End: 1, Text: "old"}}, 1000); got != nil {
		t.Fatalf("no overlap: got non-nil %#v", got)
	}
}

func TestMeetingClock(t *testing.T) {
	cases := []struct {
		sec  float64
		want string
	}{
		{0, "0:00"},
		{5, "0:05"},
		{65, "1:05"},
		{3599, "59:59"},
		{3600, "1:00:00"},
		{3661, "1:01:01"},
		{3661.9, "1:01:01"}, // truncated to the whole second
		{7385, "2:03:05"},
		{-5, "0:00"}, // negative clamps to zero
		{-100, "0:00"},
	}
	for _, c := range cases {
		if got := MeetingClock(c.sec); got != c.want {
			t.Errorf("MeetingClock(%v) = %q, want %q", c.sec, got, c.want)
		}
	}
}

func TestPlainAnswer(t *testing.T) {
	t.Run("markdown and whitespace", func(t *testing.T) {
		if got := PlainAnswer("  **Kept**\n the `cap`.  "); got != "Kept the cap." {
			t.Fatalf("%q", got)
		}
	})
	t.Run("short unchanged", func(t *testing.T) {
		s := strings.Repeat("a", MaxAnswerRunes)
		if got := PlainAnswer(s); got != s {
			t.Fatalf("exactly %d runes should be unchanged", MaxAnswerRunes)
		}
	})
	t.Run("chinese cut with ellipsis", func(t *testing.T) {
		got := PlainAnswer(strings.Repeat("会", 500))
		if n := len([]rune(got)); n != MaxAnswerRunes || !strings.HasSuffix(got, "…") {
			t.Fatalf("%d %q", n, got)
		}
	})
	t.Run("english sentence end in latter half", func(t *testing.T) {
		got := PlainAnswer(strings.Repeat("Bo owns it. ", 40))
		if n := len([]rune(got)); n > MaxAnswerRunes || !strings.HasSuffix(got, "it.") {
			t.Fatalf("%d %q", n, got)
		}
	})
	t.Run("early sentence end is not used", func(t *testing.T) {
		got := PlainAnswer("Hi. " + strings.Repeat("a", 500))
		if n := len([]rune(got)); n != MaxAnswerRunes || !strings.HasSuffix(got, "…") {
			t.Fatalf("%d %q", n, got)
		}
	})
	t.Run("chinese sentence end closes", func(t *testing.T) {
		s := strings.Repeat("甲", 300) + "。" + strings.Repeat("乙", 200)
		got := PlainAnswer(s)
		if !strings.HasSuffix(got, "。") || len([]rune(got)) != 301 {
			t.Fatalf("%d %q", len([]rune(got)), got)
		}
	})
	for _, mark := range []string{".", "!", "?", "！", "？"} {
		t.Run("sentence mark "+mark, func(t *testing.T) {
			s := strings.Repeat("x", 250) + mark + strings.Repeat("y", 250)
			got := PlainAnswer(s)
			if !strings.HasSuffix(got, mark) {
				t.Fatalf("mark %q not kept: %q", mark, got)
			}
		})
	}
}

func TestStripMarkdown(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"link keeps text", `[see here](https://example.com/a)`, "see here"},
		{"link drops url", `[a](u) and [b](v)`, "a and b"},
		{"heading marker removed", "# Title", "Title"},
		{"h2", "## Title", "Title"},
		{"heading with three spaces", "   # Title", "Title"},
		{"four spaces are code, untouched", "    # Title", "    # Title"},
		{"dash list", "- item", "item"},
		{"star list", "* item", "item"},
		{"numbered list dot", "1. item", "item"},
		{"numbered list paren", "2) item", "item"},
		{"quote", "> quoted", "quoted"},
		{"link inside heading", "# [t](u)", "t"},
		{"emphasis left for PlainAnswer", "[**x**](u)", "**x**"},
		{"plain text unchanged", "just a reply", "just a reply"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := StripMarkdown(c.in); got != c.want {
				t.Fatalf("StripMarkdown(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestAskSourceKindValid(t *testing.T) {
	for _, k := range []AskSourceKind{AskSourceRecording, AskSourceProject} {
		if !k.Valid() {
			t.Errorf("%q should be valid", k)
		}
	}
	for _, k := range []AskSourceKind{"", "recording", "other"} {
		if k.Valid() {
			t.Errorf("%q should be invalid", k)
		}
	}
}

func TestAnswerSources(t *testing.T) {
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	earlier := []EarlierMeeting{
		{
			ID: MeetingID("m1"), Name: "Standup", When: "Mon 10:00", Start: start, End: end,
			Projects: []EarlierProject{{Slug: ProjectSlug("p1"), Name: "Project One"}},
		},
		{
			ID: MeetingID("m2"), Name: "Review",
			Projects: []EarlierProject{{Slug: ProjectSlug("p2"), Name: "Project Two"}},
		},
	}
	raw := func(v string) json.RawMessage { return json.RawMessage(v) }
	obj := func(v string) json.RawMessage { return json.RawMessage(v) }

	t.Run("empty stays non-nil empty", func(t *testing.T) {
		got := AnswerSources(earlier, nil)
		if got == nil || len(got) != 0 {
			t.Fatalf("got %#v, want non-nil empty", got)
		}
		if got := AnswerSources(nil, []json.RawMessage{raw(`"recordings/m1"`)}); len(got) != 0 || got == nil {
			t.Fatalf("no earlier meetings: %#v", got)
		}
	})

	t.Run("prefixed recording and project", func(t *testing.T) {
		got := AnswerSources(earlier, []json.RawMessage{raw(`"recordings/m1"`), raw(`"projects/p1"`)})
		if len(got) != 2 {
			t.Fatalf("got %+v", got)
		}
		if got[0].Kind != AskSourceRecording || got[0].ID != AskSourceID("m1") || got[0].Name != "Standup" ||
			got[0].When != "Mon 10:00" || !got[0].Start.Equal(start) || !got[0].End.Equal(end) {
			t.Fatalf("recording source wrong: %+v", got[0])
		}
		if got[1].Kind != AskSourceProject || got[1].ID != AskSourceID("p1") || got[1].Name != "Project One" {
			t.Fatalf("project source wrong: %+v", got[1])
		}
	})

	t.Run("bare refs and case-insensitive meeting id", func(t *testing.T) {
		got := AnswerSources(earlier, []json.RawMessage{raw(`"M1"`), raw(`"p2"`)})
		if len(got) != 2 {
			t.Fatalf("got %+v", got)
		}
		if got[0].Kind != AskSourceRecording || got[0].ID != AskSourceID("m1") { // canonical id kept
			t.Fatalf("meeting source %+v", got[0])
		}
		if got[1].Kind != AskSourceProject || got[1].ID != AskSourceID("p2") {
			t.Fatalf("project source %+v", got[1])
		}
	})

	t.Run("object forms", func(t *testing.T) {
		got := AnswerSources(earlier, []json.RawMessage{obj(`{"id":"m2"}`), obj(`{"slug":"p1"}`), obj(`{"id":"m1","slug":"p2"}`)})
		// m2, p1, and the id-first object resolves to m1 (cmp.Or prefers id).
		if len(got) != 3 {
			t.Fatalf("got %+v", got)
		}
		if got[2].Kind != AskSourceRecording || got[2].ID != AskSourceID("m1") {
			t.Fatalf("id should win over slug: %+v", got[2])
		}
	})

	t.Run("order and dedup", func(t *testing.T) {
		named := []json.RawMessage{
			raw(`"projects/p2"`),
			raw(`"recordings/m2"`),
			raw(`"recordings/m2"`),
			obj(`{"id":"m2"}`),
			raw(`"projects/p2"`),
		}
		got := AnswerSources(earlier, named)
		if len(got) != 2 {
			t.Fatalf("dedup failed: %+v", got)
		}
		if got[0].Kind != AskSourceProject || got[1].Kind != AskSourceRecording {
			t.Fatalf("model order not kept: %+v", got)
		}
	})

	t.Run("unknown and malformed dropped", func(t *testing.T) {
		named := []json.RawMessage{
			raw(`"recordings/nope"`),
			raw(`"projects/nope"`),
			raw(`"recordings/"`),
			raw(`"other/m1"`),
			raw(`123`),
			obj(`{"unrelated":true}`),
			obj(`{not json`),
		}
		if got := AnswerSources(earlier, named); len(got) != 0 {
			t.Fatalf("unexpected sources: %+v", got)
		}
	})

	t.Run("uppercase prefix is not stripped, id match still fails", func(t *testing.T) {
		// The prefix constants are the lowercase stored kinds; an uppercase
		// prefix is left as part of the ref and does not equal any id.
		if got := AnswerSources(earlier, []json.RawMessage{raw(`"Recordings/m1"`)}); len(got) != 0 {
			t.Fatalf("uppercase prefix should not strip: %+v", got)
		}
	})

	t.Run("whitespace around ref", func(t *testing.T) {
		got := AnswerSources(earlier, []json.RawMessage{raw(`"  recordings/m1  "`)})
		if len(got) != 1 || got[0].ID != AskSourceID("m1") {
			t.Fatalf("%+v", got)
		}
	})
}
