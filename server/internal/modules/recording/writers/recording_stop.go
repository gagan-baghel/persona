package writers

import (
	"time"
)

// A meeting the hub ends itself (#22551, docs/assistant/meeting-minutes.md "Stopping a meeting from anywhere"): the
// owner asked to stop it through the hub and its recorder is away, or did not end when told. The hub makes it complete
// with what it holds, as a complete upload would, and marks it stopped: a later upload still lands (a title, bookmarks,
// the recorder's own text) but counts as complete (putRecording), and the hub takes no more live audio for it (the
// module refuses its audio socket).

// StopRecording ends meeting recording id at now as the hub has it: complete, its duration the longer of the last
// upload's and the audio held, ended that long after its start, StoppedAt now. In hub mode its transcription is complete
// from now (the final pass and the minutes follow, as after a complete upload) and its end set when the socket said
// none. over reports a recording that was over already (complete, ended by its recorder or stopped before): nothing is
// written then. Errors: ErrReadOnly, ErrNotFound (none, or an id that is no UUID), ErrRecordingDeleted, ErrNotMeeting,
// ErrTranscriptExpired (trimmed).
func (e *engine) StopRecording(rawID string, now time.Time) (r *Recording, over bool, err error) {
	if e.Store.ReadOnly() {
		return nil, false, ErrReadOnly
	}
	id, ok := RecordingID(rawID)
	if !ok {
		return nil, false, ErrNotFound
	}
	st := e.Store
	var parts []string
	defer func() {
		if len(parts) > 0 {
			e.meetingChanged(id, parts)
		}
	}()
	st.recMu.Lock()
	defer st.recMu.Unlock()
	if st.tombstoned(id) {
		return nil, false, ErrRecordingDeleted
	}
	r, ok = st.Recording(id)
	switch {
	case !ok:
		return nil, false, ErrNotFound
	case !r.IsMeeting():
		return r, false, ErrNotMeeting
	case r.Trimmed():
		return r, false, ErrTranscriptExpired
	case r.Complete || r.EndedAt != nil || r.Stopped():
		return r, true, nil
	}
	dur := r.Duration
	if r.HubTranscribed() {
		dur = max(dur, e.audioHeldEnd(id))
		st.meetMu.Lock()
		m, ps, err := e.meetingUpdateLocked(id, func(m *Meeting, _ Recording) error {
			t := m.Transcription
			if !t.Hub() {
				return nil
			}
			if t.CompleteAt.IsZero() {
				t.CompleteAt = now.UTC()
			}
			if t.End == 0 {
				t.End = dur
			}
			settleTranscription(t, now)
			if !t.AudioClosed() {
				t.Gaps = e.audioGaps(id, t.End)
			}
			return nil
		})
		st.meetMu.Unlock()
		if err != nil {
			return r, false, err
		}
		parts, r.Conv = ps, &m
	}
	end := r.StartedAt.Add(time.Duration(dur * float64(time.Second))).UTC()
	r.Complete, r.Duration, r.EndedAt, r.StoppedAt = true, dur, &end, now.UTC()
	planMinutes(r)
	r.Updated = now.UTC()
	if err := st.putEntity(KindRecording, id, r, &r.Tagging, false); err != nil {
		return r, false, err
	}
	st.notify(KindRecording, id, "metadata")
	e.index(KindRecording, id, r.Name, r.Tagging, r.OneLine, r.StartedAt)
	// The end batch of an attended meeting is timed from here, as for an upload with ended_at (live.go).
	if err := st.liveEnded(id, r.Attending() || r.RoomMeeting(), now); err != nil {
		e.logf("recording %s: live end: %v", id, err)
	}
	return r, false, nil
}

// stoppedUpload makes upload u of recording r, which the hub stopped (StopRecording), a complete one: ended when the
// hub ended it unless the upload says when. The caller holds recMu.
func stoppedUpload(r *Recording, u *RecordingUpload) {
	u.Complete = true
	if u.EndedAt == nil && r.EndedAt != nil {
		end := *r.EndedAt
		u.EndedAt = &end
	}
}
