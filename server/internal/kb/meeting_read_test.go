package kb

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Recording detail metadata must never expose server-internal capture state such as the meeting number or participants.
func TestRecordingDetailMetaDoesNotCarryMeetingNumber(t *testing.T) {
	raw := []byte(`{"id":"rec_1","name":"Design review","started_at":"2026-12-01T09:00:00Z"}`)
	m := &recordingwire.Meeting{Capture: &recordingwire.MeetingCapture{
		Kind:         recordingwire.CaptureKindLark,
		MeetingNo:    "123456789",
		Participants: []string{"Alex Example"},
	}}
	out := string(metaWithMeeting(raw, m))
	if strings.Contains(out, "123456789") {
		t.Errorf("recording KB detail meta exposes capture meeting number: %s", out)
	}
	if strings.Contains(out, "Alex Example") {
		t.Errorf("recording KB detail meta exposes capture participants: %s", out)
	}
}

// RecordingMeetingNoMatch compares the server-internal capture meeting number without exposing it.
func TestRecordingMeetingNoMatch(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	id := "rec_match_1"
	if err := os.MkdirAll(st.path(KindRecording, id), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(recordingwire.Meeting{
		Capture: &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark, MeetingNo: "123-456-789"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.path(KindRecording, id, meetingFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if matched, conflict := st.RecordingMeetingNoMatch(id, "123 456 789"); !matched || conflict {
		t.Fatalf("same meeting_no: matched=%v conflict=%v, want true/false", matched, conflict)
	}
	if matched, conflict := st.RecordingMeetingNoMatch(id, "999888777"); matched || !conflict {
		t.Fatalf("different meeting_no: matched=%v conflict=%v, want false/true", matched, conflict)
	}
	if matched, conflict := st.RecordingMeetingNoMatch("rec_missing", "123456789"); matched || conflict {
		t.Fatalf("missing recording: matched=%v conflict=%v, want false/false", matched, conflict)
	}
}
