package recording

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// A meeting bot whose meeting service refuses it the live audio (#28501): while its feed is open the reason is on the
// live view's room part and the attendance answer, the captions it uploads fill the live log at once (no fallback
// wait), being able to speak hides the reason, and closing the feed clears it.
func TestSpeakUnavailableRealtimeRefused(t *testing.T) {
	h := newHubFixture(t)
	// The fallback's usual wait is out of reach here: only the refusal can start it.
	recTimings(h.s, map[string]time.Duration{"fallbackAfter": time.Hour}, nil)
	ctx := t.Context()
	capPort := h.s.Capture()
	started := time.Now().UTC().Add(-time.Minute)
	if _, err := capPort.Put(ctx, meetingRec, larkUpload(1, started, false)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	feed, err := capPort.OpenFeed(ctx, meetingRec, recordingwire.CaptureCallbacks{})
	if err != nil {
		t.Fatalf("OpenFeed: %v", err)
	}
	if err := feed.Start(&recordingwire.Timeline{Roles: []recordingwire.TimelineRole{{At: 0, Attendance: recordingwire.AttendanceListener}}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = feed.Close() })

	room := func() map[string]any { return h.do("GET", livePath(meetingRec)+"?parts=room", "", nil, http.StatusOK) }
	if v := room(); v["speak_unavailable"] != nil || v["can_speak"] != nil {
		t.Fatalf("room before any reason = %v", v)
	}
	if tr := h.transcription(meetingRec); tr["fallback"] != nil {
		t.Fatalf("fallback before the refusal: %v", tr)
	}

	feed.SetSpeakUnavailable(recordingwire.SpeakRealtimeRefused)
	if v := room(); v["speak_unavailable"] != string(recordingwire.SpeakRealtimeRefused) || v["can_speak"] != nil ||
		v["attendance"] != recordingwire.AttendanceListener {
		t.Fatalf("room after the refusal = %v", v)
	}
	if v := h.do("GET", livePath(meetingRec), "", nil, http.StatusOK); v["speak_unavailable"] != string(recordingwire.SpeakRealtimeRefused) {
		t.Fatalf("full live after the refusal = %v", v)
	}
	res := h.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "listener"}, http.StatusOK)
	if res["can_speak"] != false || res["speak_unavailable"] != string(recordingwire.SpeakRealtimeRefused) {
		t.Fatalf("PUT attendance = %v", res)
	}

	// The captions fill the live log from the next upload on.
	waitFor(t, "the fallback", func() bool { return h.transcription(meetingRec)["fallback"] == true })
	if _, err := capPort.Put(ctx, meetingRec, larkUpload(2, started, false,
		kbwire.RecordingSegment{Start: 0.5, End: 1.5, Text: "Caption one."},
		kbwire.RecordingSegment{Start: 2, End: 3, Text: "Caption two."})); err != nil {
		t.Fatalf("Put captions: %v", err)
	}
	got := h.lines(meetingRec)
	if !slices.Equal(lineTexts(got), []string{"Caption one.", "Caption two."}) || got[0].Source != recordingwire.SourceDevice {
		t.Fatalf("live log %+v", got)
	}

	// Granted again: no reason. Refused again, then able to speak: can_speak wins.
	feed.SetSpeakUnavailable("")
	if v := room(); v["speak_unavailable"] != nil {
		t.Fatalf("room after the grant = %v", v)
	}
	feed.SetSpeakUnavailable(recordingwire.SpeakRealtimeRefused)
	feed.SetCanSpeak(true)
	if v := room(); v["can_speak"] != true || v["speak_unavailable"] != nil {
		t.Fatalf("room while it can speak = %v", v)
	}
	feed.SetCanSpeak(false)
	if v := room(); v["speak_unavailable"] != string(recordingwire.SpeakRealtimeRefused) {
		t.Fatalf("room after the uplink went = %v", v)
	}

	_ = feed.Close()
	waitFor(t, "the reason clears with the feed", func() bool {
		v := room()
		return v["speak_unavailable"] == nil && v["can_speak"] == nil
	})
}

// A meeting bot's speak state changing kicks the feeder (#28665), so the room hears whether it may be heard without
// waiting for the next lines: a new reason and being able to speak again each schedule a look; the same reason again
// does not.
func TestSpeakStateChangeKicksTheFeeder(t *testing.T) {
	h := newHubFixture(t)
	f := &h.s.attend.feed
	f.mu.Lock()
	f.after = func(time.Duration, func()) func() bool { return func() bool { return true } } // looks are kept, never run
	f.mu.Unlock()
	due := func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		_, ok := f.timers[meetingRec]
		delete(f.timers, meetingRec)
		return ok
	}
	ctx := t.Context()
	capPort := h.s.Capture()
	if _, err := capPort.Put(ctx, meetingRec, larkUpload(1, time.Now().UTC().Add(-time.Minute), false)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	feed, err := capPort.OpenFeed(ctx, meetingRec, recordingwire.CaptureCallbacks{})
	if err != nil {
		t.Fatalf("OpenFeed: %v", err)
	}
	if err := feed.Start(&recordingwire.Timeline{Roles: []recordingwire.TimelineRole{{At: 0, Attendance: recordingwire.AttendanceParticipant}}}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = feed.Close() })
	due() // whatever the upload and the feed's start scheduled

	feed.SetSpeakUnavailable(recordingwire.SpeakVoiceOutdated)
	if !due() {
		t.Fatal("a new reason scheduled no look")
	}
	feed.SetSpeakUnavailable(recordingwire.SpeakVoiceOutdated)
	if due() {
		t.Fatal("the same reason again scheduled a look")
	}
	feed.SetCanSpeak(true)
	if !due() {
		t.Fatal("being able to speak scheduled no look")
	}
}
