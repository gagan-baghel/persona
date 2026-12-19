package knowledge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The apps' Meetings list (GET /api/v1/kb/meetings) leaves out a recorded meeting's other join entries (#28748): the
// recording's row (meeting_id in the recordings list) stands for the meeting once on every client, with or without a
// tag; the tags offered are the folded list's, and the stats count what the list shows; another meeting stays.
func TestKBMeetingsListFoldsJoinEntries(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	start := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	for _, it := range []*kb.Item{
		{Kind: kb.KindMeeting, Source: "lark", ID: "join-1", Title: "Design review", At: start.Add(-10 * time.Second), Tagging: kb.Tagging{Tags: []string{"design"}}},
		{Kind: kb.KindMeeting, Source: "lark", ID: "join-2", Title: "Design review", At: start.Add(4 * time.Minute), Tagging: kb.Tagging{Tags: []string{"design", "only-on-a-join"}}},
		{Kind: kb.KindMeeting, Source: "lark", ID: "other", Title: "Budget sync", At: start.Add(2 * time.Hour), Tagging: kb.Tagging{Tags: []string{"design"}}},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	const rec = "55555555-5555-4555-8555-555555555555"
	w := kb.RecordingWrite{ID: recordingwire.ID(rec), Title: "Design review", StartedAt: start, EndedAt: start.Add(45 * time.Minute),
		Minutes: &recordingwire.RecordingWriteMinutes{Markdown: "# Design review\n\n- Kept the cap"},
		Meeting: &recordingwire.RecordingWriteMeeting{Kind: recordingwire.CalendarMeetings, ID: "join-1"}}
	if _, err := e.PutExtensionRecording(w, "minutes-ext", start.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	list := func(path string) (ids, tags []string, meetingIDs map[string]string) {
		t.Helper()
		rr := httptest.NewRecorder()
		serveHTTP(s, rr, httptest.NewRequest(http.MethodGet, path, nil))
		var out struct {
			Items []kb.Entry `json:"items"`
			Tags  []string   `json:"tags"`
		}
		if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &out) != nil {
			t.Fatalf("GET %s: %d %s", path, rr.Code, rr.Body)
		}
		meetingIDs = map[string]string{}
		for _, en := range out.Items {
			ids = append(ids, en.ID)
			meetingIDs[en.ID] = en.MeetingID
		}
		slices.Sort(ids)
		slices.Sort(out.Tags)
		return ids, out.Tags, meetingIDs
	}
	if ids, tags, _ := list("/api/v1/kb/meetings"); !slices.Equal(ids, []string{"join-1", "other"}) || !slices.Equal(tags, []string{"design"}) {
		t.Fatalf("meetings %v, tags %v", ids, tags)
	}
	if ids, _, _ := list("/api/v1/kb/meetings?tag=design"); !slices.Equal(ids, []string{"join-1", "other"}) {
		t.Fatalf("meetings tagged design %v", ids)
	}
	if ids, _, _ := list("/api/v1/kb/meetings?tag=only-on-a-join"); len(ids) != 0 {
		t.Fatalf("meetings tagged only on the folded join %v", ids)
	}
	if ids, _, named := list("/api/v1/kb/recordings"); !slices.Equal(ids, []string{rec}) || named[rec] != "join-1" {
		t.Fatalf("recordings %v, meeting_id %v", ids, named)
	}
	rr := httptest.NewRecorder()
	serveHTTP(s, rr, httptest.NewRequest(http.MethodGet, "/api/v1/kb/stats", nil))
	var stats assistantwire.KBStats
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &stats) != nil || stats.Entries.Meetings != 2 {
		t.Fatalf("stats: %d %s", rr.Code, rr.Body)
	}
}
