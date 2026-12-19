//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers/writerstest"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// sprintMeeting is the contract's example meeting: 70 minutes from 14:00, a line at each item's time, the calendar
// naming it, its place and its people; photo 2 (at 1950 s) has words, photo 1 none.
func sprintMeeting(t *testing.T, e *testEngine, start time.Time) {
	t.Helper()
	lines := []struct {
		at   float64
		text string
	}{
		{0, "Let's start: the export, the release date and the cache bug."},
		{312, "Ada says the export drops entries over 4 MB."},
		{655, "The size-limit message is done."},
		{1504.5, "So we keep the cap, and warn when an entry is skipped."},
		{1810, "The 20th is at risk."},
		{1830, "Bo raised the load-test QPS to 40K."},
		{2100, "Bo adds the warning text and the regression test by Friday."},
		{2290, "If the cache bug is not fixed by Wednesday, the release moves a week."},
		{2350, "Cy shares the load-test report."},
		{2408, "Is the cap per entry or per recording? Not decided."},
	}
	u := recordingwire.RecordingUpload{Revision: 1, StartedAt: start, Duration: 4200, Language: "en-US", Device: "phone", Complete: true,
		Kind: recordingwire.RecordingMeeting, Calendar: &recordingwire.RecordingCalendar{Title: "Sprint review", Attendees: []string{"Ada", "Bo", "Cy"}, Location: "Room 3"}}
	for _, l := range lines {
		u.Segments = append(u.Segments, kbwire.RecordingSegment{Start: l.at, End: l.at + 9, Text: l.text})
	}
	end := start.Add(70 * time.Minute)
	u.EndedAt = &end
	putRecording(t, e, recID, u, start.Add(2*time.Hour))
	addPhoto(t, e, recID, photoUpload(1, 100, "", ""), false)
	addPhoto(t, e, recID, photoUpload(2, 1950, "Whiteboard", "cache bug: reproduced once, weak network"), false)
}

// sprintReply is what a model answers for sprintMeeting in the summary card's shape, its key figures marked.
const sprintReply = `{
  "title": "Sprint review",
  "where": "",
  "attendees": ["Ada", "Bo", "Cy"],
  "headline": "Export ships with the size cap; the release date waits on the cache fix",
  "conclusions": [
    {"text": "Export ships with the **4 MB** cap and a warning", "line": 4},
    {"text": "The release date hangs on the cache fix by **Wednesday**", "line": 8},
    {"text": "Load target raised to **40K** QPS", "line": "[6]"}
  ],
  "topics": [
    {"title": "Export", "group": "Project progress", "icon": "progress",
     "points": [{"text": "Export drops entries over **4 MB**", "line": 2, "who": "Ada"},
                {"text": "The export size-limit message is **done**", "line": 3}],
     "decisions": [{"text": "Export **keeps the cap**, with a warning when an entry is skipped", "line": 4}]},
    {"title": "Release date", "group": "Project progress", "icon": "schedule",
     "points": [{"text": "The release on the 20th is **at risk**", "line": 5}],
     "decisions": [{"text": "The release moves **a week** unless the cache bug is fixed by Wednesday", "line": 8}]},
    {"title": "Load testing", "group": "Tooling and performance", "icon": "performance",
     "points": [{"text": "Load-test QPS raised to **40K**", "line": 6, "who": "Bo"}]},
    {"title": "Cache bug", "group": "Tooling and performance", "icon": "quality",
     "points": [{"text": "The cache bug reproduced **once** on a weak network", "photo": "P2"}]}
  ],
  "actions": [
    {"who": "Bo", "what": "Add the warning text and the regression test", "by": "Friday", "due_date": "2026-11-13", "line": 7},
    {"who": "Cy", "what": "Share the load-test report", "line": 9}
  ],
  "open": [{"text": "Whether the cap is per entry or per recording", "line": 10}]
}`

// The contract's example meeting answered in the summary card's shape: the stored minutes are the shared fixture's
// "rich" case, overview and legacy lists alike, word for word, and so is their Markdown; the legacy lists have no
// marks, the push counts the decisions as before.
func TestMinutesOverview(t *testing.T) {
	rich := writerstest.OverviewCases(t, "../../../..")["rich"]
	var want recordingwire.Minutes
	if err := json.Unmarshal(rich.Input.Minutes, &want); err != nil || want.Overview == nil {
		t.Fatalf("fixture: %v", err)
	}
	m := &captureModel{reply: sprintReply}
	e := goldenEngine(t, m)
	var told []recordingwire.Minutes
	e.OnWritten(func(_ context.Context, _ recordingwire.Recording, mm recordingwire.Minutes) { told = append(told, mm) }, nil)
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	sprintMeeting(t, e, start)
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d", n)
	}
	got, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != want.Title || got.When != want.When || got.Where != want.Where || strings.Join(got.Attendees, ",") != "Ada,Bo,Cy" ||
		got.Language != "en" {
		t.Errorf("head %+v", got)
	}
	for name, pair := range map[string][2]any{"points": {got.Points, want.Points}, "decisions": {got.Decisions, want.Decisions},
		"actions": {got.Actions, want.Actions}, "open": {got.Open, want.Open}} {
		if !writerstest.JSONEqual[any](t, pair[0], pair[1]) {
			a, _ := json.Marshal(pair[0])
			b, _ := json.Marshal(pair[1])
			t.Errorf("%s\n got %s\nwant %s", name, a, b)
		}
	}
	if !writerstest.JSONEqual[recordingwire.MinutesOverview](t, got.Overview, want.Overview) {
		a, _ := json.MarshalIndent(got.Overview, "", " ")
		t.Errorf("overview:\n%s", a)
	}
	writerstest.CheckOverview(t, got)
	if got.Markdown != *rich.Expected.Markdown {
		t.Errorf("markdown:\n%s\n--- want ---\n%s", got.Markdown, *rich.Expected.Markdown)
	}
	if md := readFile(t, e, recID, "minutes.md"); md != got.Markdown+"\n" {
		t.Errorf("minutes.md %q", md)
	}
	// What minutes.json carries for clients to show has no ** (only its Markdown has): strong is a field of its own.
	var stored map[string]any
	if err := json.Unmarshal([]byte(readFile(t, e, recID, "minutes.json")), &stored); err != nil {
		t.Fatal(err)
	}
	delete(stored, "markdown")
	if raw, _ := json.Marshal(stored); strings.Contains(string(raw), "**") || !strings.Contains(string(raw), `"strong":[`) {
		t.Errorf("minutes.json:\n%s", raw)
	}
	if len(told) != 1 || len(told[0].Decisions) != 2 || len(told[0].Actions) != 2 {
		t.Errorf("told %+v", told)
	}
	// Searched as before: a decision is found in minutes.md, after its "Decided:".
	if ms := e.Matches(recordingwire.KindRecording, recID, "keeps the cap", 40); len(ms) != 1 || !strings.HasSuffix(ms[0].Path, "/minutes.md") {
		t.Errorf("matches %+v", ms)
	}
	// The cited photos are the items': photo 2 only.
	if ps, _, _ := e.Photos(recID); len(ps) != 2 || ps[0].Cited || !ps[1].Cited {
		t.Errorf("photos %+v", ps)
	}
}

// writeOne writes the minutes of a three-line English meeting (lines 1–3 at 0, 10 and 20 s) answered with reply,
// and what the log said.
func writeOne(t *testing.T, reply string) (*testEngine, *recordingwire.Minutes, []string) {
	t.Helper()
	e := goldenEngine(t, &funcModel{f: func(int, string, string) (string, error) { return reply, nil }})
	var mu sync.Mutex
	var logged []string
	e.Logf = func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logged = append(logged, fmt.Sprintf(f, a...))
	}
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	u := meetingUpload(1, start, "First line", "Second line", "Third line")
	u.Language = "en-US"
	putRecording(t, e, recID, u, start.Add(time.Hour))
	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("wrote %d of %s; log %v", n, reply, logged)
	}
	m, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatal(err)
	}
	if r := recordingNow(t, e, recID); r.MinutesState != recordingwire.MinutesReady || r.MinutesFails != 0 {
		t.Fatalf("%q after %d failures", r.MinutesState, r.MinutesFails)
	}
	return e, m, logged
}

// topicsReply is an answer with n topics, topic i titled title(i) holding one point that cites line 1 + i%3.
func topicsReply(n int, title func(i int) string) string {
	var topics []string
	for i := range n {
		topics = append(topics, fmt.Sprintf(`{"title":%q,"icon":"general","points":[{"text":"Point %d","line":%d}]}`, title(i), i, 1+i%3))
	}
	return `{"title":"t","topics":[` + strings.Join(topics, ",") + `]}`
}

// The overview is all or nothing: an old-shaped answer, a mix, a topic with items but no title, more than 12 topics,
// or nothing to put under a topic leaves it out, with the minutes written as before (the Markdown byte for byte),
// never as a failure, and the log saying why. What counts is what is kept.
func TestMinutesOverviewLeftOut(t *testing.T) {
	legacy := "# t\n\n- When: 2026-11-10 14:00–14:01\n\n## Key points\n\n- [14:00:00] First\n\n## Decisions\n\n- [14:00:10] Second"
	for _, tc := range []struct {
		name, reply, why, markdown string
	}{
		{"old shape", `{"title":"t","points":[{"text":"First","line":1}],"decisions":[{"text":"Second","line":2}]}`,
			"points or decisions outside topics", legacy},
		{"mix", `{"title":"t","topics":[{"title":"A","points":[{"text":"First","line":1}]}],"decisions":[{"text":"Second","line":2}]}`,
			"points or decisions outside topics", legacy},
		{"untitled topic", `{"title":"t","topics":[{"title":"A","points":[{"text":"First","line":1}]},{"title":" ** ","decisions":[{"text":"Second","line":2}]}]}`,
			"a topic with items has no title", legacy},
		{"13 topics", topicsReply(13, func(i int) string { return fmt.Sprintf("Topic %d", i) }), "more than 12 topics", ""},
		{"no point or decision", `{"title":"t","topics":[{"title":"A","points":[{"text":"Nowhere","line":9}]}],"actions":[{"what":"Send it","line":3}]}`,
			"no point or decision", "# t\n\n- When: 2026-11-10 14:00–14:01\n\n## Action items\n\n- [14:00:20] Send it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, m, logged := writeOne(t, tc.reply)
			if m.Overview != nil {
				t.Fatalf("overview %+v", m.Overview)
			}
			if tc.markdown != "" && m.Markdown != tc.markdown {
				t.Errorf("markdown:\n%s\n--- want ---\n%s", m.Markdown, tc.markdown)
			}
			if strings.Contains(m.Markdown, "AI-generated") || strings.Contains(m.Markdown, "Core conclusions") {
				t.Errorf("markdown in the card's layout:\n%s", m.Markdown)
			}
			if want := "kb: recording " + recID + ": minutes: no overview: " + tc.why; !slices.Contains(logged, want) {
				t.Errorf("log %q, want %q", logged, want)
			}
		})
	}
	// Counted after the checks: a point outside topics that cites nothing read, and an untitled topic whose items all
	// went, leave the overview in; two titles that differ only in case are one topic, so 13 are 12.
	for name, reply := range map[string]string{
		"dropped outside": `{"title":"t","topics":[{"title":"A","points":[{"text":"First","line":1}]},{"title":"","points":[{"text":"Gone","line":99}]}],` +
			`"points":[{"text":"Nowhere","line":42}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, m, logged := writeOne(t, reply)
			if m.Overview == nil {
				t.Fatalf("no overview: %v", logged)
			}
			writerstest.CheckOverview(t, m)
		})
	}
	_, m, _ := writeOne(t, topicsReply(13, func(i int) string {
		if i == 12 {
			return "TOPIC 0"
		}
		return fmt.Sprintf("Topic %d", i)
	}))
	if g := m.Overview.Groups; len(g) != 1 || len(g[0].Topics) != 12 || g[0].Topics[0].Title != "Topic 0" || len(g[0].Topics[0].Bullets) != 2 {
		t.Errorf("merged %+v", g)
	}
}
