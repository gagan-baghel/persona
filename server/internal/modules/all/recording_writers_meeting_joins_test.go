//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// A meeting the connected app lists once per join (#28748): the round links the entry starting closest as the
// recording's imported meeting, the Meetings list leaves the meeting's other entries out, also one imported after the
// link, and the recordings list names the one it carries, so the meeting is one row; last week's occurrence of the
// same meeting stays a row of its own. An all-day recording's meetings leave the other entries out too.
func TestMeetingJoinsFoldIntoTheRecordingsRow(t *testing.T) {
	e := goldenEngine(t, nil) // no model: the round matches, no minutes are written
	at := func(h, m, s int) time.Time { return time.Date(2026, 11, 10, h, m, s, 0, goldenZone) }
	now := at(10, 30, 0)
	e.SetClock(func() time.Time { return now })
	const first, again, device, lastWeek = "7000000000000000001", "7000000000000000002", "7000000000000000003", "7000000000000000000"
	put := func(items ...*kb.Item) {
		t.Helper()
		for _, it := range items {
			if err := e.Store.PutItem(it); err != nil {
				t.Fatal(err)
			}
		}
	}
	put(&kb.Item{Kind: recordingwire.KindEvent, ID: "e1", Title: "Design review", At: at(10, 0, 0)},
		&kb.Item{Kind: recordingwire.KindMeeting, Source: "lark", ID: first, Title: "Design review", At: at(9, 59, 50)},
		&kb.Item{Kind: recordingwire.KindMeeting, Source: "lark", ID: again, Title: "Design review", At: at(10, 3, 30)}, // left and joined again
		&kb.Item{Kind: recordingwire.KindMeeting, Source: "lark", ID: lastWeek, Title: "Design review", At: at(9, 59, 50).AddDate(0, 0, -7)})
	lines := strings.Split(strings.Repeat("we keep the cap ", 60), " ")[:60] // 600 s: 10:00 to 10:10
	putRecording(t, e, recID, meetingUpload(1, at(10, 0, 0), lines...), now)
	e.WriteMinutes(context.Background(), 2)
	r := recordingNow(t, e, recID)
	if r.Meeting == nil || r.Meeting.ID != "e1" || r.ImportedMeeting == nil || r.ImportedMeeting.ID != first {
		t.Fatalf("matched %+v, imported %+v", r.Meeting, r.ImportedMeeting)
	}
	meetingsRows := func() []string {
		t.Helper()
		var ids []string
		for _, en := range e.List(recordingwire.KindMeeting, "") {
			ids = append(ids, en.ID)
		}
		slices.Sort(ids)
		return ids
	}
	if got := meetingsRows(); !slices.Equal(got, []string{lastWeek, first}) {
		t.Fatalf("the meetings list %v, want last week's and the one the recording carries", got)
	}
	if got := listedMeetingID(t, e, recID); got != first {
		t.Errorf("the recordings list's meeting_id %q, want %q", got, first)
	}
	// Joined from a second device too, imported after the link: folded as well, the link left as it was.
	now = at(12, 0, 0)
	put(&kb.Item{Kind: recordingwire.KindMeeting, Source: "lark", ID: device, Title: "Design review", At: at(10, 8, 0)})
	e.WriteMinutes(context.Background(), 2)
	if r := recordingNow(t, e, recID); r.ImportedMeeting == nil || r.ImportedMeeting.ID != first {
		t.Fatalf("later: imported %+v", r.ImportedMeeting)
	}
	if got := meetingsRows(); !slices.Equal(got, []string{lastWeek, first}) {
		t.Fatalf("later: the meetings list %v", got)
	}
	// An all-day recording's meetings that day: the recording and the entry it carries, not the meeting's other joins.
	var refs []string
	for _, m := range writers.DayMeetingRefsForTest(e.Writers, &recordingwire.Recording{ID: "day", Kind: recordingwire.RecordingDay, Day: "2026-11-10", StartedAt: at(0, 0, 0)}, now) {
		refs = append(refs, string(m.Kind)+"/"+string(m.ID))
	}
	if want := []string{recordingwire.KindEvent + "/e1", recordingwire.KindMeeting + "/" + first, recordingwire.KindRecording + "/" + recID}; !slices.Equal(slices.Sorted(slices.Values(refs)), want) {
		t.Errorf("the day's meetings %v, want %v", refs, want)
	}
}
