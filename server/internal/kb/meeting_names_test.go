package kb

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// historyEntry is a meetings item as a connector hands over a meeting history entry that names its meeting (the Lark
// extension: under the entry's own id, the meeting's "feishu_meeting:<meeting id>" as canonical key and alias, the
// entry's time in milliseconds as revision). Without a meeting id it names none, as entries did before. Synthetic ids.
func historyEntry(historyID, meetingID, title string, at time.Time) kbwire.Item {
	it := kbwire.Item{Kind: KindMeeting, ID: historyID, Title: title, At: at, Where: "meetings"}
	if meetingID != "" {
		key := "feishu_meeting:" + meetingID
		it.CanonicalKey, it.Aliases, it.Revision = key, []string{key}, at.UnixMilli()
	}
	return it
}

// ingestMeetings hands items to the knowledge base as the connector "lark" does, failing the test on an error.
func ingestMeetings(t *testing.T, e *Engine, items ...kbwire.Item) ingestItemsResult {
	t.Helper()
	res, err := e.IngestItems(context.Background(), "lark", items)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

const (
	weeklyMeeting = "7400000000000000101"
	weeklyNext    = "7400000000000000202"
	weeklyAgain   = "7400000000000000303"
)

// A meeting nobody recorded, joined twice (a reconnect, a second device): its connector names the meeting on each
// join entry, so the second entry is merged into the first when it comes in and the meeting is one item, one row,
// with the latest entry's time. The same title next week, or again right after under another meeting id, are other
// meetings; entries that name no meeting are kept as before.
func TestMeetingJoinsNamingTheirMeetingAreOneItem(t *testing.T) {
	e := foldEngine(t)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 20, h, m, 0, 0, goldenZone) }
	// The first pull sees the first join only.
	ingestMeetings(t, e, historyEntry("h-1", weeklyMeeting, "Design review", at(10, 7)))
	// The next sees the second join first (the history lists the latest first), then the rest.
	pull := []kbwire.Item{
		historyEntry("h-2", weeklyMeeting, "Design review", at(10, 41)),
		historyEntry("h-1", weeklyMeeting, "Design review", at(10, 7)),
		historyEntry("h-again", weeklyAgain, "Design review", at(11, 30)),
		historyEntry("h-next", weeklyNext, "Design review", at(10, 7).AddDate(0, 0, 7)),
		historyEntry("h-bare-1", "", "Budget sync", at(12, 0)),
		historyEntry("h-bare-2", "", "Budget sync", at(12, 9)),
	}
	ingestMeetings(t, e, pull...)
	if got := listedMeetings(e, ""); !slices.Equal(got, []string{"h-1", "h-again", "h-bare-1", "h-bare-2", "h-next"}) {
		t.Fatalf("the meetings list %v", got)
	}
	if _, ok := e.Store.Item(KindMeeting, "h-2"); ok {
		t.Fatal("the second join is stored apart")
	}
	it, _ := e.Store.Item(KindMeeting, "h-1")
	if !it.At.Equal(at(10, 41)) || it.Title != "Design review" || !slices.Contains(it.Aliases, "h-2") || it.CanonicalKey != "feishu_meeting:"+weeklyMeeting {
		t.Fatalf("the meeting's item: %+v", it)
	}
	if fold := e.meetingFold(e.Store.Items(KindMeeting)); fold != nil {
		t.Fatalf("nothing to fold once the joins are one item: %v", fold)
	}
	// Pulling the same history again changes nothing (the first time again adds each new item's source).
	ingestMeetings(t, e, pull...)
	if res := ingestMeetings(t, e, pull...); res.Written != 0 || res.Updated != 0 {
		t.Fatalf("the same pull again: %+v", res)
	}
	if got := listedMeetings(e, ""); len(got) != 5 {
		t.Fatalf("the meetings list after pulling again %v", got)
	}
}

// An entry that names its meeting still takes a later time and title, as entries that do not: a meeting seen while
// it ran, and again once it ended; an earlier entry arriving after does not move it back.
func TestMeetingNamedEntryTakesItsLaterTime(t *testing.T) {
	e := foldEngine(t)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, goldenZone)
	ingestMeetings(t, e, historyEntry("h-live", weeklyMeeting, "Design review", start))
	ingestMeetings(t, e, historyEntry("h-live", weeklyMeeting, "Design review (renamed)", start.Add(50*time.Minute)))
	it, _ := e.Store.Item(KindMeeting, "h-live")
	if !it.At.Equal(start.Add(50*time.Minute)) || it.Title != "Design review (renamed)" {
		t.Fatalf("the ended meeting: %+v", it)
	}
	ingestMeetings(t, e, historyEntry("h-earlier", weeklyMeeting, "Design review", start.Add(5*time.Minute)))
	it, _ = e.Store.Item(KindMeeting, "h-live")
	if !it.At.Equal(start.Add(50*time.Minute)) || it.Title != "Design review (renamed)" || !slices.Contains(it.Aliases, "h-earlier") {
		t.Fatalf("an earlier join after: %+v", it)
	}
}

// Join entries stored apart before the connector named their meeting, and a meeting that ran across the update (its
// first join stored without the name, its second before the first got it), share the name once pulled again: one row
// each, the latest entry's, in every reader that shows meetings as entries; the folded entries stay stored and
// readable by id.
func TestMeetingEntriesStoredApartFoldByTheirName(t *testing.T) {
	e := foldEngine(t)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 20, h, m, 0, 0, goldenZone) }
	ingestMeetings(t, e,
		historyEntry("p-2", "", "Weekly sync", at(9, 41)),
		historyEntry("p-1", "", "Weekly sync", at(9, 7)),
		historyEntry("q-1", "", "Planning", at(14, 5)),
		historyEntry("other", "", "Weekly sync", at(9, 7).AddDate(0, 0, -7)))
	if got := listedMeetings(e, ""); len(got) != 4 {
		t.Fatalf("before the connector names meetings %v", got)
	}
	ingestMeetings(t, e,
		historyEntry("q-2", weeklyNext, "Planning", at(14, 50)),
		historyEntry("q-1", weeklyNext, "Planning", at(14, 5)),
		historyEntry("p-2", weeklyMeeting, "Weekly sync", at(9, 41)),
		historyEntry("p-1", weeklyMeeting, "Weekly sync", at(9, 7)))
	for _, id := range []string{"p-1", "p-2", "q-1", "q-2"} {
		if _, ok := e.Store.Item(KindMeeting, id); !ok {
			t.Fatalf("%s is not stored apart", id)
		}
	}
	if got := foldedIDs(e); !slices.Equal(got, []string{"p-1", "q-1"}) {
		t.Fatalf("folded %v, want the earlier entry of each meeting", got)
	}
	if got := listedMeetings(e, ""); !slices.Equal(got, []string{"other", "p-2", "q-2"}) {
		t.Fatalf("the meetings list %v", got)
	}
	if id, hint := e.ResolveEntityID(KindMeeting, "Planning", nil); id != "q-2" || hint != "" {
		t.Fatalf("the title resolves to %q (%q), want q-2", id, hint)
	}
	for _, hits := range [][]Hit{e.Search("Planning", false, 40), e.SearchKind("Planning", KindMeeting, false, 40)} {
		for _, h := range hits {
			if strings.Contains(h.Path, "q-1") {
				t.Fatalf("a search finds the folded entry: %+v", hits)
			}
		}
	}
	if out := e.SearchTieredText("Planning", false, 40, nil); strings.Contains(out, "q-1") || !strings.Contains(out, "q-2") {
		t.Fatalf("the tiered search:\n%s", out)
	}
	folded := map[string]bool{}
	for _, c := range (recordingCore{e: e}).CalendarItems(recordingwire.CalendarMeetings) {
		folded[string(c.ID)] = c.Folded
	}
	if !folded["p-1"] || !folded["q-1"] || folded["p-2"] || folded["q-2"] || folded["other"] {
		t.Fatalf("calendar items' folded %v", folded)
	}
	if it, ok := e.Store.Item(KindMeeting, "q-1"); !ok || it.Title != "Planning" {
		t.Fatalf("the folded entry by its id: %+v", it)
	}
	if got := e.RecordingsAt(KindMeeting, "q-1"); len(got) != 0 {
		t.Fatalf("no recording stands for q-1: %v", got)
	}
}

// When a recording carries an entry of a meeting its connector names, the recording's row stands for every other
// entry of that meeting, also one outside the recording's window (joined again long after), and not for another
// meeting of the same title outside it; two recordings that each carry an entry keep a row each.
func TestMeetingNamedEntriesFoldIntoTheRecording(t *testing.T) {
	e := foldEngine(t)
	at := func(h, m int) time.Time { return time.Date(2026, 11, 20, h, m, 0, 0, goldenZone) }
	putMeetings(t, e,
		&Item{Source: "lark", ID: "r-1", Title: "Design review", At: at(10, 0), CanonicalKey: "feishu_meeting:" + weeklyMeeting, Aliases: []string{"feishu_meeting:" + weeklyMeeting}},
		&Item{Source: "lark", ID: "r-2", Title: "Design review", At: at(13, 0), CanonicalKey: "feishu_meeting:" + weeklyMeeting, Aliases: []string{"feishu_meeting:" + weeklyMeeting}},
		&Item{Source: "lark", ID: "r-other", Title: "Design review", At: at(15, 5), CanonicalKey: "feishu_meeting:" + weeklyAgain, Aliases: []string{"feishu_meeting:" + weeklyAgain}})
	const rec1, rec2 = "55555555-5555-4555-8555-555555555555", "66666666-6666-4666-8666-666666666666"
	carryMeeting(t, e, rec1, at(10, 1), at(10, 45), recordingwire.CalendarMeetings, "r-1")
	fold := e.meetingFold(e.Store.Items(KindMeeting))
	if !slices.Equal(foldedIDs(e), []string{"r-2"}) || !slices.Equal(fold["r-2"], []recordingwire.ID{rec1}) {
		t.Fatalf("fold %v, want r-2 into %s", fold, rec1)
	}
	if got := listedMeetings(e, ""); !slices.Equal(got, []string{"r-1", "r-other"}) {
		t.Fatalf("the meetings list %v", got)
	}
	if got := e.RecordingsAt(KindMeeting, "r-2"); len(got) != 1 || got[0].ID != rec1 {
		t.Fatalf("RecordingsAt(r-2) = %v, want %s", got, rec1)
	}
	carryMeeting(t, e, rec2, at(13, 1), at(13, 30), recordingwire.CalendarMeetings, "r-2")
	if got := foldedIDs(e); len(got) != 0 {
		t.Fatalf("each recording keeps its row: folded %v", got)
	}
}

// Names join transitively, and an entry that names no meeting is one only when another lists its id: a meeting's
// item that took in a join (its id among the item's aliases) and that join stored apart are one meeting.
func TestSameMeetingGroups(t *testing.T) {
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, goldenZone)
	key := "feishu_meeting:" + weeklyMeeting
	items := []*Item{
		{ID: "a", Title: "T", At: at, CanonicalKey: key, Aliases: []string{key, "c"}},
		{ID: "b", Title: "T", At: at.Add(time.Minute), Aliases: []string{key}},
		{ID: "c", Title: "T", At: at.Add(-time.Minute)},
		{ID: "d", Title: "T", At: at.Add(2 * time.Minute)},
		{ID: "e", Title: " ", At: at.Add(3 * time.Minute), Aliases: []string{key}},
		{ID: "f", Title: "T", At: at, Aliases: []string{"feishu_meeting:" + weeklyNext}},
		{ID: "g", Title: "T", At: at, Aliases: []string{"feishu_meeting:" + weeklyNext}},
	}
	var got [][]string
	for _, g := range sameMeeting(items) {
		var ids []string
		for _, it := range g {
			ids = append(ids, it.ID)
		}
		got = append(got, ids)
	}
	slices.SortFunc(got, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	if want := [][]string{{"b", "a", "c"}, {"f", "g"}}; !slices.EqualFunc(got, want, slices.Equal) {
		t.Fatalf("groups %v, want %v", got, want)
	}
	if sameMeeting(items[2:4]) != nil {
		t.Fatal("entries that name nothing are no group")
	}
}
