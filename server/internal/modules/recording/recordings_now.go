package recording

import (
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Meetings being recorded now (docs/protocol/protocol.md "Recording sync", `GET /api/v1/recordings?now=1`): what some
// device records at this moment, so a computer's Meetings page can show a phone's meeting and ask before it records a
// second copy (docs/web/web.md "Meetings", Recorded elsewhere). The hub says it, not each client: a meeting records now
// while it has no end, is not trimmed, and its device is still heard from.

// nowQuiet: a meeting with no end whose device has sent nothing for this long (no upload, no audio socket open) is not
// said to record now. A phone uploads each new revision while it records, hub transcription keeps its socket open; a
// device gone mid-meeting drops out of the list after this, while the hub still waits feedStale for its end.
const nowQuiet = 10 * time.Minute

// recordingNow is one meeting being recorded now, as GET /api/v1/recordings?now=1 lists it.
type recordingNow struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Device    string    `json:"device"`
	StartedAt time.Time `json:"started_at"`
}

type currentMeetingReader interface {
	RecordingStates() ([]recordingwire.RecordingState, []string)
	MeetingRead(rawID string) (recordingwire.Meeting, recordingwire.Recording, error)
}

// recordingsNow is the meetings recorded at now, newest first: of kind meeting, with no end, not trimmed, started
// within feedStale, and with their audio socket open or their last upload under nowQuiet old.
func (s *Recordings) recordingsNow(reader currentMeetingReader, now time.Time) []recordingNow {
	out := []recordingNow{}
	kept, _ := reader.RecordingStates() // newest first
	for _, st := range kept {
		if st.Complete || st.TrimmedAt != nil || now.Sub(st.StartedAt) > feedStale {
			continue
		}
		_, rec, err := reader.MeetingRead(string(st.ID))
		if err != nil || rec.Kind != recordingwire.RecordingMeeting || rec.EndedAt != nil || rec.Trimmed() {
			continue
		}
		run := s.hubRunOf(string(st.ID))
		if (run == nil || !run.socketOpen()) && now.Sub(rec.Updated) >= nowQuiet {
			continue
		}
		out = append(out, recordingNow{ID: string(rec.ID), Name: rec.Name, Device: rec.Device, StartedAt: rec.StartedAt})
	}
	return out
}
