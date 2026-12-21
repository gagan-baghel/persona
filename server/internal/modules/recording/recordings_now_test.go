package recording

import (
	"net/http"
	"testing"
	"time"
)

// GET /api/v1/recordings?now=1 lists the meetings some device records now: one with no end, of kind meeting, with its
// device's name; not a meeting that ended, not a note; and it leaves the reconciliation list as it was without now=1.
func TestRecordingsNowListsMeetingsRecording(t *testing.T) {
	m := newMeetingFixture(t)
	m.upload(meetingRec, 1, map[string]any{"title": "Weekly sync"})
	m.upload(meetingOther, 1, map[string]any{"complete": true, "ended_at": time.Now().UTC().Format(time.RFC3339)})
	m.upload("66666666-6666-4666-8666-666666666666", 1, map[string]any{"kind": "note"})
	out := m.do("GET", "/api/v1/recordings?now=1", "", nil, http.StatusOK)
	now, _ := out["now"].([]any)
	if len(now) != 1 || out["recordings"] != nil {
		t.Fatalf("now: %v", out)
	}
	row, _ := now[0].(map[string]any)
	if row["id"] != meetingRec || row["name"] != "Weekly sync" || row["device"] != "phone" || row["started_at"] == nil {
		t.Fatalf("the meeting recording now: %v", row)
	}
	if all := m.do("GET", "/api/v1/recordings", "", nil, http.StatusOK); all["now"] != nil || all["recordings"] == nil {
		t.Fatalf("the reconciliation list changed: %v", all)
	}
}

// A meeting whose device went quiet (no upload for nowQuiet) is no longer said to record now, unless its audio socket
// is open: hub transcription hears it there.
func TestRecordingsNowLeavesOutAQuietDevice(t *testing.T) {
	h := newHubFixture(t)
	h.upload(meetingOther, 1, nil)
	h.hubUpload(meetingRec, 1, nil)
	h.open(meetingRec, 0, nil) // closed with the test
	ids := func(at time.Time) []string {
		var out []string
		for _, r := range h.s.recordingsNow(writersOf(h.engine()), at) {
			out = append(out, r.ID)
		}
		return out
	}
	if got := ids(time.Now()); len(got) != 2 {
		t.Fatalf("both record now: %v", got)
	}
	if got := ids(time.Now().Add(nowQuiet + time.Minute)); len(got) != 1 || got[0] != meetingRec {
		t.Fatalf("after nowQuiet only the one with its socket open: %v", got)
	}
}
