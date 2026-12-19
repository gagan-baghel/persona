package kb

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// foldEngine is goldenEngine for a test or a benchmark: an empty knowledge base in the golden zone, no model.
func foldEngine(t testing.TB) *Engine {
	t.Helper()
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Rezone(goldenZone); err != nil {
		t.Fatal(err)
	}
	return &Engine{Store: st, Logf: func(string, ...any) {}}
}

// putMeetings stores meetings items (kind meetings unless an item says otherwise), failing the test on an error.
func putMeetings(t testing.TB, e *Engine, items ...*Item) {
	t.Helper()
	for _, it := range items {
		if it.Kind == "" {
			it.Kind = KindMeeting
		}
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
}

// carryMeeting writes recording id from start to end (no end: zero) as an extension's, its meeting the item kind/meeting.
func carryMeeting(t testing.TB, e *Engine, id string, start, end time.Time, kind recordingwire.CalendarKind, meeting string, segs ...kbwire.RecordingSegment) {
	t.Helper()
	w := extMinutesWrite(id, start, "# Design review\n\n- Kept the cap")
	w.EndedAt, w.Transcript = end, segs
	w.Meeting = &recordingwire.RecordingWriteMeeting{Kind: kind, ID: recordingwire.ItemID(meeting)}
	if _, err := e.PutExtensionRecording(w, "minutes-ext", start.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
}

// foldedIDs are the stored IDs the fold has, sorted.
func foldedIDs(e *Engine) []string {
	return slices.Sorted(maps.Keys(e.meetingFold(e.Store.Items(KindMeeting))))
}

// listedMeetings are the meetings List gives with tag, by ID, sorted.
func listedMeetings(e *Engine, tag string) []string {
	var ids []string
	for _, en := range e.List(KindMeeting, tag) {
		ids = append(ids, en.ID)
	}
	slices.Sort(ids)
	return ids
}

// A meeting the connected app lists once per join (#28748): the recording's row stands for every entry of that
// meeting, its other joins leave the meetings list; a recurring meeting's other occurrences, another meeting in the
// window, the same title from another app and entries outside the recording's window stay; an entry a recording
// carries as its own imported meeting is never left out.
func TestMeetingFold(t *testing.T) {
	e := foldEngine(t)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 20, h, m, 0, 0, goldenZone) }
	// One meeting joined at 10:00, joined again at 10:04 and from a second device at 10:30; around it, the same title a
	// week before, before the recording's window and after its end, another meeting and the same title in another app.
	putMeetings(t, e,
		&Item{Source: "lark", ID: "join-1", Title: "Design review", At: at(10, 0), Tagging: Tagging{Tags: []string{"design"}}},
		&Item{Source: "lark", ID: "join-2", Title: " Design review ", At: at(10, 4), Tagging: Tagging{Tags: []string{"design"}}},
		&Item{Source: "lark", ID: "join-3", Title: "Design review", At: at(10, 30)},
		&Item{Source: "lark", ID: "last-week", Title: "Design review", At: at(10, 0).AddDate(0, 0, -7)},
		&Item{Source: "lark", ID: "earlier", Title: "Design review", At: at(9, 40)},
		&Item{Source: "lark", ID: "later", Title: "Design review", At: at(10, 46)},
		&Item{Source: "lark", ID: "other-meeting", Title: "Budget sync", At: at(10, 10)},
		&Item{Source: "another-app", ID: "other-app", Title: "Design review", At: at(10, 5)})
	if got := e.meetingFold(e.Store.Items(KindMeeting)); got != nil || len(listedMeetings(e, "")) != 8 {
		t.Fatalf("no recording carries a meeting: fold %v, listed %v", got, listedMeetings(e, ""))
	}
	// Recorded from 10:01 to 10:45 (its window from 9:46): the two other joins fold into its row.
	const rec1, rec2 = "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666"
	carryMeeting(t, e, rec1, at(10, 1), at(10, 45), recordingwire.CalendarMeetings, "join-1")
	fold := e.meetingFold(e.Store.Items(KindMeeting))
	if got := slices.Sorted(maps.Keys(fold)); !slices.Equal(got, []string{"join-2", "join-3"}) || !slices.Equal(fold["join-2"], []recordingwire.ID{rec1}) {
		t.Fatalf("fold %v, want join-2 and join-3 into %s", fold, rec1)
	}
	if got := listedMeetings(e, ""); !slices.Equal(got, []string{"earlier", "join-1", "last-week", "later", "other-app", "other-meeting"}) {
		t.Fatalf("the meetings list %v", got)
	}
	if got := listedMeetings(e, "design"); !slices.Equal(got, []string{"join-1"}) {
		t.Fatalf("tagged design %v, want the one the recording carries", got)
	}
	// A second recording of the same meeting that carries the second join keeps it: each recording its own row.
	carryMeeting(t, e, rec2, at(10, 5), at(10, 40), recordingwire.CalendarMeetings, "join-2")
	fold = e.meetingFold(e.Store.Items(KindMeeting))
	if got := slices.Sorted(maps.Keys(fold)); !slices.Equal(got, []string{"join-3"}) || !slices.Equal(slices.Sorted(slices.Values(fold["join-3"])), []recordingwire.ID{rec1, rec2}) {
		t.Fatalf("fold with join-2 carried %v, want join-3 into both", fold)
	}
	if got := listedMeetings(e, ""); !slices.Equal(got, []string{"earlier", "join-1", "join-2", "last-week", "later", "other-app", "other-meeting"}) {
		t.Fatalf("the meetings list with join-2 carried %v", got)
	}
}

// The window an entry folds in is the recording's match window, to the nanosecond and whatever the zones: from 15
// minutes before it started (included) until it ended (excluded); without an end, its start plus what was recorded, at
// least a minute. A recording that carries an event, or a meeting no longer stored, folds nothing; an entry with no
// time never folds.
func TestMeetingFoldWindowEdges(t *testing.T) {
	e := foldEngine(t)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, goldenZone)
	east, west := time.FixedZone("UTC+8", 8*3600), time.FixedZone("UTC-5", -5*3600)
	end := start.Add(30 * time.Minute)
	putMeetings(t, e,
		&Item{Source: "lark", ID: "edge", Title: "Edge", At: start},
		&Item{Source: "lark", ID: "at-from", Title: "Edge", At: start.Add(-recordingwire.CalendarAhead)},
		&Item{Source: "lark", ID: "before-from", Title: "Edge", At: start.Add(-recordingwire.CalendarAhead - time.Nanosecond)},
		&Item{Source: "lark", ID: "before-to", Title: "Edge", At: end.Add(-time.Nanosecond).In(west)},
		&Item{Source: "lark", ID: "at-to", Title: "Edge", At: end.In(east)},
		&Item{Source: "lark", ID: "other-zone", Title: "Edge", At: start.Add(10 * time.Minute).In(time.UTC)},
		&Item{Source: "lark", ID: "no-time", Title: "Edge"},
		// No end, nothing recorded: until a minute after the start.
		&Item{Source: "lark", ID: "short", Title: "Short", At: start.Add(4 * time.Hour)},
		&Item{Source: "lark", ID: "short-in", Title: "Short", At: start.Add(4*time.Hour + 59*time.Second)},
		&Item{Source: "lark", ID: "short-out", Title: "Short", At: start.Add(4*time.Hour + time.Minute)},
		// No end, half an hour recorded: until half an hour after the start.
		&Item{Source: "lark", ID: "spoken", Title: "Spoken", At: start.Add(6 * time.Hour)},
		&Item{Source: "lark", ID: "spoken-in", Title: "Spoken", At: start.Add(6*time.Hour + 30*time.Minute - time.Second)},
		&Item{Source: "lark", ID: "spoken-out", Title: "Spoken", At: start.Add(6*time.Hour + 30*time.Minute)},
		// An event's recording, and one whose meeting is gone, beside entries of a title nothing carries.
		&Item{Source: "lark", ID: "plain", Title: "Plain", At: start.Add(8 * time.Hour)},
		&Item{Source: "lark", ID: "plain-2", Title: "Plain", At: start.Add(8*time.Hour + 5*time.Minute)},
		&Item{Kind: KindEvent, ID: "event", Title: "Plain", At: start.Add(8 * time.Hour)},
		&Item{Source: "lark", ID: "gone", Title: "Gone", At: start.Add(10 * time.Hour)},
		&Item{Source: "lark", ID: "gone-2", Title: "Gone", At: start.Add(10*time.Hour + 5*time.Minute)})
	carryMeeting(t, e, "11111111-1111-4111-8111-111111111111", start.In(east), end.In(east), recordingwire.CalendarMeetings, "edge")
	carryMeeting(t, e, "22222222-2222-4222-8222-222222222222", start.Add(4*time.Hour), time.Time{}, recordingwire.CalendarMeetings, "short")
	carryMeeting(t, e, "33333333-3333-4333-8333-333333333333", start.Add(6*time.Hour), time.Time{}, recordingwire.CalendarMeetings, "spoken",
		kbwire.RecordingSegment{Start: 0, End: 1800, Text: "we keep the cap"})
	carryMeeting(t, e, "44444444-4444-4444-8444-444444444444", start.Add(8*time.Hour), start.Add(9*time.Hour), recordingwire.CalendarEvents, "event")
	carryMeeting(t, e, "55555555-5555-4555-8555-555555555555", start.Add(10*time.Hour), start.Add(11*time.Hour), recordingwire.CalendarMeetings, "gone")
	if err := os.Remove(filepath.Join(e.Store.Dir, KindMeeting, "gone.json")); err != nil {
		t.Fatal(err)
	}
	if got := foldedIDs(e); !slices.Equal(got, []string{"at-from", "before-to", "other-zone", "short-in", "spoken-in"}) {
		t.Fatalf("folded %v", got)
	}
}

// Every reader that shows meetings as entries agrees with the list (#28748): the searches (the apps' Find, kb.search
// and GET /api/v1/kb-search, kb_search with and without a kind) pass over a folded entry, a title resolves to the
// meeting the recording carries, the recording module's calendar items mark it, and kb_get on its id still reads it and
// names the recording.
func TestMeetingFoldReaders(t *testing.T) {
	e := foldEngine(t)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, goldenZone)
	putMeetings(t, e,
		&Item{Source: "lark", ID: "join-1", Title: "Design review", At: start, Tagging: Tagging{Tags: []string{"design"}}},
		&Item{Source: "lark", ID: "join-2", Title: "Design review", At: start.Add(4 * time.Minute), Note: "canaryxyz", Tagging: Tagging{Tags: []string{"design"}}},
		&Item{Source: "lark", ID: "other", Title: "Budget sync", At: start.Add(3 * time.Hour), Tagging: Tagging{Tags: []string{"design"}}},
		&Item{Kind: KindDoc, Source: "lark", ID: "doc-1", Title: "Design notes", Tagging: Tagging{Tags: []string{"design"}}})
	searched := func() string {
		var b strings.Builder
		for _, q := range []string{"Design review", "canaryxyz"} {
			for _, r := range e.Find(q, 40) {
				fmt.Fprintf(&b, "find:%s/%s\n", r.Entry.Kind, r.Entry.ID)
			}
			for _, hits := range [][]Hit{e.Search(q, false, 40), e.SearchRankedFiltered(q, false, 40, nil), e.SearchKind(q, KindMeeting, false, 40)} {
				for _, h := range hits {
					fmt.Fprintf(&b, "hit:%s\n", h.Path)
				}
			}
			fmt.Fprintf(&b, "%s\n%s\n", e.SearchTieredText(q, false, 40, nil), e.SearchKindText(q, KindMeeting, false, 40, nil))
		}
		return b.String()
	}
	// Before a recording carries the meeting, both entries are found and the title is two meetings.
	if out := searched(); !strings.Contains(out, "join-2") {
		t.Fatalf("before the fold, the searches do not find join-2:\n%s", out)
	}
	if _, hint := e.ResolveEntityID(KindMeeting, "Design review", nil); !strings.Contains(hint, "join-2") {
		t.Fatalf("before the fold, the title resolves without join-2: %q", hint)
	}
	const rec = "55555555-5555-4555-8555-555555555555"
	carryMeeting(t, e, rec, start.Add(time.Minute), start.Add(45*time.Minute), recordingwire.CalendarMeetings, "join-1")
	if out := searched(); strings.Contains(out, "join-2") || !strings.Contains(out, "join-1") {
		t.Fatalf("the searches after the fold:\n%s", out)
	}
	if id, hint := e.ResolveEntityID(KindMeeting, "Design review", nil); id != "join-1" || hint != "" {
		t.Fatalf("the title resolves to %q (%q), want join-1", id, hint)
	}
	if id, hint := e.ResolveEntityID(KindMeeting, "join-2", nil); id != "join-2" || hint != "" {
		t.Fatalf("join-2 by its id resolves to %q (%q)", id, hint)
	}
	for _, id := range []string{"join-1", "join-2"} {
		if rs := e.RecordingsAt(KindMeeting, id); len(rs) != 1 || rs[0].ID != rec {
			t.Fatalf("recordings at %s: %v", id, rs)
		}
		if _, err := e.Get(KindMeeting, id, 0); err != nil {
			t.Fatalf("%s is not readable by its id: %v", id, err)
		}
	}
	if rs := e.RecordingsAt(KindMeeting, "other"); len(rs) != 0 {
		t.Fatalf("recordings at another meeting: %v", rs)
	}
	folded := map[recordingwire.ItemID]bool{}
	for _, it := range (recordingCore{e}).CalendarItems(recordingwire.CalendarMeetings) {
		folded[it.ID] = it.Folded
	}
	if !folded["join-2"] || folded["join-1"] || folded["other"] || len(folded) != 3 {
		t.Fatalf("the recording module's calendar items: %v", folded)
	}
	// A tagged list is the list filtered, as List with the tag gives it.
	for _, kind := range []string{KindMeeting, KindDoc} {
		if got, want := Tagged(e.List(kind, ""), "design"), e.List(kind, "design"); !slices.EqualFunc(got, want, func(a, b Entry) bool { return a.ID == b.ID }) {
			t.Fatalf("%s tagged: %v, List gives %v", kind, got, want)
		}
	}
	if got := Tagged(e.List(KindMeeting, ""), "none"); got != nil {
		t.Fatalf("no entry tagged none: %v", got)
	}
}

// RecordingsAt takes an id as the source gave it as well as stored: an id with characters the store replaces names the
// same recordings, as the meeting the recording carries and as one folded into its row.
func TestRecordingsAtTakesTheIDAsGiven(t *testing.T) {
	e := foldEngine(t)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, goldenZone)
	putMeetings(t, e,
		&Item{Source: "lark", ID: "join:1", Title: "Design review", At: start},
		&Item{Source: "lark", ID: "join:2", Title: "Design review", At: start.Add(4 * time.Minute)})
	const rec = "55555555-5555-4555-8555-555555555555"
	carryMeeting(t, e, rec, start.Add(time.Minute), start.Add(45*time.Minute), recordingwire.CalendarMeetings, "join:1")
	for _, id := range []string{"join:1", "join_1", "join:2", "join_2"} {
		if rs := e.RecordingsAt(KindMeeting, id); len(rs) != 1 || rs[0].ID != rec {
			t.Errorf("recordings at %q: %v", id, rs)
		}
	}
}

// seriesRec is the id of longSeries' i-th recording.
func seriesRec(i int) recordingwire.ID {
	return recordingwire.ID(fmt.Sprintf("%08d-0000-4000-8000-%012d", i, i))
}

// longSeries stores n daily occurrences of one recurring meeting, each joined twice (at 10:00 and 10:04) and recorded
// from 10:01 to 10:46 carrying the first join: the shape that made the fold go over every occurrence per recording.
func longSeries(t testing.TB, e *Engine, n int) {
	t.Helper()
	day := time.Date(2024, 1, 1, 10, 0, 0, 0, goldenZone)
	for i := range n {
		at := day.AddDate(0, 0, i)
		putMeetings(t, e,
			&Item{Source: "lark", ID: fmt.Sprintf("first-%04d", i), Title: "Daily standup", At: at},
			&Item{Source: "lark", ID: fmt.Sprintf("again-%04d", i), Title: "Daily standup", At: at.Add(4 * time.Minute)})
		carryMeeting(t, e, string(seriesRec(i)), at.Add(time.Minute), at.Add(46*time.Minute), recordingwire.CalendarMeetings, fmt.Sprintf("first-%04d", i))
	}
}

// A long recurring series folds each occurrence's other join into its own recording, never another occurrence's.
func TestMeetingFoldLongSeries(t *testing.T) {
	e := foldEngine(t)
	const n = 60
	longSeries(t, e, n)
	fold := e.meetingFold(e.Store.Items(KindMeeting))
	if len(fold) != n {
		t.Fatalf("folded %d, want %d", len(fold), n)
	}
	for i := range n {
		if got := fold[fmt.Sprintf("again-%04d", i)]; len(got) != 1 || got[0] != seriesRec(i) {
			t.Fatalf("again-%04d folds into %v", i, got)
		}
	}
	if got := len(e.List(KindMeeting, "")); got != n {
		t.Fatalf("listed %d, want %d", got, n)
	}
}

// BenchmarkMeetingFold is the fold and the meetings list over 1,000 daily occurrences of one meeting, each joined
// twice and recorded (2,000 items, 1,000 recordings): go test -run '^$' -bench MeetingFold ./internal/kb.
func BenchmarkMeetingFold(b *testing.B) {
	e := foldEngine(b)
	longSeries(b, e, 1000)
	meetings := e.Store.Items(KindMeeting)
	b.Run("fold", func(b *testing.B) {
		for b.Loop() {
			e.meetingFold(meetings)
		}
	})
	b.Run("list", func(b *testing.B) {
		for b.Loop() {
			e.List(KindMeeting, "")
		}
	})
}
