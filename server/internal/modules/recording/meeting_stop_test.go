package recording

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func stopPath(id string) string { return "/api/v1/recordings/" + id + "/stop" }

// stored is recording id's meta.json as the hub keeps it.
func (m *meetingFixture) stored(id string) recordingwire.Recording {
	m.t.Helper()
	_, rec, err := writersOf(m.engine()).MeetingRead(id)
	if err != nil {
		m.t.Fatal(err)
	}
	return rec
}

// nowIDs are the meetings GET …?now=1 says record now.
func (m *meetingFixture) nowIDs() []string {
	var out []string
	for _, r := range m.s.recordingsNow(writersOf(m.engine()), time.Now()) {
		out = append(out, r.ID)
	}
	return out
}

// With its socket up, the recorder is told to stop and ends as after its own Stop (end, the complete upload): the hub
// does not end it, and asking again answers ended.
func TestStopTellsTheRecorder(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(1)
	if out := h.do("POST", stopPath(meetingRec), "", nil, http.StatusOK); out["state"] != "stopping" {
		t.Fatalf("stop: %v", out)
	}
	p.wait("stop", 1)
	p.send(map[string]any{"type": "end", "at": 1.0})
	if st := p.waitClosed(); st != 1000 {
		t.Fatalf("closed %d after end", st)
	}
	out := h.hubUpload(meetingRec, 2, map[string]any{"complete": true, "duration": 1.0, "ended_at": time.Now().UTC().Format(time.RFC3339)})
	if out["stop"] != nil {
		t.Fatalf("a recorder that ended itself is not told to stop: %v", out)
	}
	if rec := h.stored(meetingRec); !rec.Complete || rec.Stopped() {
		t.Fatalf("ended by its recorder: complete %v, stopped %v", rec.Complete, rec.StoppedAt)
	}
	if out := h.do("POST", stopPath(meetingRec), "", nil, http.StatusOK); out["state"] != "ended" {
		t.Fatalf("stop again: %v", out)
	}
}

// A recorder that ignores the stop frame (an older client) is ended by the hub stopGrace later: its socket gets
// recording_stopped, the live job is closed (nothing more billed), the recording is complete with the audio held and
// no longer records now. A new socket is refused, a later upload lands as complete and says stop, and gap audio past
// the end is kept out.
func TestStopEndsARecorderThatIgnoresIt(t *testing.T) {
	h := newHubFixture(t)
	recTimings(h.s, map[string]time.Duration{"stopGrace": 200 * time.Millisecond}, nil)
	h.tr.set(func(f *fakeTranscriber) { f.live = jobScript{lines: mixedLines[:1]} })
	h.hubUpload(meetingRec, 1, nil)
	p, _ := h.open(meetingRec, 0, nil)
	p.audio(2)
	p.wait("line", 1)
	jobs := h.tr.jobsOf(extwire.TranscriptionLive)
	if len(jobs) != 1 {
		t.Fatalf("live jobs: %d", len(jobs))
	}
	if out := h.do("POST", stopPath(meetingRec), "", nil, http.StatusOK); out["state"] != "stopping" {
		t.Fatalf("stop: %v", out)
	}
	p.wait("stop", 1)
	if e := p.wait("error", 1); e["code"] != codeRecordingStopped || e["fatal"] != true {
		t.Fatalf("the socket's error: %v", e)
	}
	p.waitClosed()
	waitFor(t, "the live job closed", jobs[0].over)
	rec := h.stored(meetingRec)
	if !rec.Complete || !rec.Stopped() || rec.EndedAt == nil || rec.Duration < 2 {
		t.Fatalf("ended by the hub: complete %v, stopped %v, ended %v, duration %v", rec.Complete, rec.StoppedAt, rec.EndedAt, rec.Duration)
	}
	if m, _, err := writersOf(h.engine()).MeetingRead(meetingRec); err != nil || m.Transcription.CompleteAt.IsZero() || m.Transcription.End < 2 {
		t.Fatalf("the transcription is not complete for the final pass: %+v %v", m.Transcription, err)
	}
	if ids := h.nowIDs(); len(ids) != 0 {
		t.Fatalf("still recording now: %v", ids)
	}
	p2 := dialPhone(t, h.sockets, meetingRec)
	if e := p2.wait("error", 1); e["code"] != codeRecordingStopped {
		t.Fatalf("a new socket: %v", e)
	}
	if n := len(h.tr.jobsOf(extwire.TranscriptionLive)); n != 1 {
		t.Fatalf("a job was opened after the stop: %d", n)
	}
	out := h.hubUpload(meetingRec, 3, map[string]any{"title": "Retro"})
	if out["stop"] != true {
		t.Fatalf("an upload after the stop: %v", out)
	}
	if rec := h.stored(meetingRec); !rec.Complete || rec.EndedAt == nil || rec.Title != "Retro" {
		t.Fatalf("the upload after the stop: complete %v, ended %v, title %q", rec.Complete, rec.EndedAt, rec.Title)
	}
	pcm := make([]byte, recordingwire.AudioRate*2) // one second
	h.do("PUT", "/api/v1/recordings/"+meetingRec+"/audio?at=5", "", string(pcm), http.StatusConflict)
	h.do("PUT", "/api/v1/recordings/"+meetingRec+"/audio?at=1.5", "", string(pcm), http.StatusOK)
	held, err := writersOf(h.engine()).AudioHeld(meetingRec)
	if err != nil || len(held) == 0 || held[len(held)-1][1] > rec.Duration+0.01 {
		t.Fatalf("audio held past the end %v: %v %v", rec.Duration, held, err)
	}
	// The final pass runs over what the hub holds, as after a complete upload.
	h.tr.set(func(f *fakeTranscriber) { f.replay = jobScript{windows: []fakeWindow{{0, 2, true, nil}}} })
	h.finalState(meetingRec, "final")
}

// With no recorder to tell (no socket: a device-mode meeting, or a hub-mode one whose socket is down) the hub ends the
// meeting at once; the recorder learns it from its next upload's 200.
func TestStopWithoutASocketEndsAtOnce(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)
	h.upload(meetingOther, 1, map[string]any{"transcription": "device", "duration": 30.0})
	for _, id := range []string{meetingRec, meetingOther} {
		if out := h.do("POST", stopPath(id), "", nil, http.StatusOK); out["state"] != "ended" {
			t.Fatalf("stop %s: %v", id, out)
		}
		if rec := h.stored(id); !rec.Complete || !rec.Stopped() || rec.EndedAt == nil {
			t.Fatalf("%s: complete %v, stopped %v, ended %v", id, rec.Complete, rec.StoppedAt, rec.EndedAt)
		}
	}
	if ids := h.nowIDs(); len(ids) != 0 {
		t.Fatalf("still recording now: %v", ids)
	}
	out := h.upload(meetingOther, 2, map[string]any{"transcription": "device", "duration": 45.0,
		"segments": phoneSegs(fakeLine{1, 2, "Last words."})})
	if out["stop"] != true {
		t.Fatalf("the device-mode recorder's next upload: %v", out)
	}
	if rec := h.stored(meetingOther); !rec.Complete || rec.Duration != 45 || rec.Segments != 1 {
		t.Fatalf("its last state: complete %v, duration %v, segments %d", rec.Complete, rec.Duration, rec.Segments)
	}
}

// Who may stop, and what: full credentials only; an unknown or deleted recording, a note, a read-only knowledge base.
func TestStopRefusals(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)
	h.do("POST", stopPath(meetingRec), "answer", nil, http.StatusForbidden)
	h.do("POST", stopPath(meetingRec), roleExtension, nil, http.StatusForbidden)
	wantCode(t, h.do("POST", stopPath("99999999-9999-4999-8999-999999999999"), "", nil, http.StatusNotFound), codeRecordingNotFound)
	note := "66666666-6666-4666-8666-666666666666"
	h.upload(note, 1, map[string]any{"kind": "note"})
	wantCode(t, h.do("POST", stopPath(note), "", nil, http.StatusConflict), codeNotMeeting)
	h.upload(meetingOther, 1, nil)
	h.do("DELETE", "/api/v1/recordings/"+meetingOther, "", nil, http.StatusOK)
	wantCode(t, h.do("POST", stopPath(meetingOther), "", nil, http.StatusGone), codeRecordingDeleted)
	if rec := h.stored(meetingRec); rec.Complete || rec.Stopped() {
		t.Fatal("a refused stop changed the recording")
	}
}

// A recording a capture kind holds before writing it (the meeting bot's join waiting for its meeting to start) is
// stopped the way a meeting is: the kind ends its wait and the route answers ended; an id no kind holds stays 404.
func TestStopEndsAWaitACaptureKindHolds(t *testing.T) {
	h := newHubFixture(t)
	waiting := "0b7e3c52-9d1a-4f60-8e2b-6c5d4a3b2f10"
	var asked []string
	h.s.Capture().RegisterWaitStopper(recordingwire.CaptureKindLark, func(_ context.Context, id string) bool {
		asked = append(asked, id)
		return id == waiting
	})
	if out := h.do("POST", stopPath(waiting), "", nil, http.StatusOK); out["state"] != "ended" {
		t.Fatalf("stop of the waiting join: %v", out)
	}
	unknown := "99999999-9999-4999-8999-999999999999"
	wantCode(t, h.do("POST", stopPath(unknown), "", nil, http.StatusNotFound), codeRecordingNotFound)
	if len(asked) != 2 || asked[0] != waiting || asked[1] != unknown {
		t.Fatalf("the capture kind was asked %v", asked)
	}
	// A recording that exists is stopped as before, without asking the capture kinds.
	h.hubUpload(meetingRec, 1, nil)
	if out := h.do("POST", stopPath(meetingRec), "", nil, http.StatusOK); out["state"] != "ended" || len(asked) != 2 {
		t.Fatalf("stop of a recording: %v (asked %v)", out, asked)
	}
	// Only full credentials stop a wait too.
	h.do("POST", stopPath(waiting), "answer", nil, http.StatusForbidden)
	h.s.Capture().RegisterWaitStopper(recordingwire.CaptureKindLark, nil)
	wantCode(t, h.do("POST", stopPath(waiting), "", nil, http.StatusNotFound), codeRecordingNotFound)
}
