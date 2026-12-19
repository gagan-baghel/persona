package recording

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestMeetingAttendanceRouteAndCanSpeak(t *testing.T) {
	h := newHubFixture(t)
	ctx := t.Context()

	// Seed an active hub-transcribed room meeting in listener mode.
	capPort := h.s.Capture()
	_, err := capPort.Put(ctx, meetingRec, recordingwire.RecordingUpload{
		Revision:      1,
		Kind:          recordingwire.RecordingMeeting,
		Device:        "lark",
		Title:         "Voice Sync",
		StartedAt:     time.Now().UTC(),
		Transcription: recordingwire.TranscriptionHub,
		Room:          &recordingwire.RoomUpload{Attendance: recordingwire.AttendanceListener},
	})
	if err != nil {
		t.Fatalf("Put: %v", err)
	}

	// Open an in-process capture feed and record OnAttendance deliveries.
	gotAtt := make(chan string, 4)
	feed, err := capPort.OpenFeed(ctx, meetingRec, recordingwire.CaptureCallbacks{
		OnAttendance: func(att string) { gotAtt <- att },
	})
	if err != nil {
		t.Fatalf("OpenFeed: %v", err)
	}
	if err := feed.Start(&recordingwire.Timeline{
		Roles: []recordingwire.TimelineRole{{At: 0, Attendance: recordingwire.AttendanceListener}},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = feed.Close() })

	// Before protocol 2 negotiates, can_speak is absent/false.
	view := h.do("GET", livePath(meetingRec), "", nil, http.StatusOK)
	if view["can_speak"] == true {
		t.Fatalf("can_speak before SetCanSpeak(true) = %v, want false/absent", view["can_speak"])
	}

	// Protocol 2 negotiates: SetCanSpeak(true) surfaces can_speak on both full live and ?parts=room.
	feed.SetCanSpeak(true)
	view = h.do("GET", livePath(meetingRec), "", nil, http.StatusOK)
	if view["can_speak"] != true || view["attendance"] != recordingwire.AttendanceListener {
		t.Fatalf("full live after SetCanSpeak(true) = %v", view)
	}
	roomOnly := h.do("GET", livePath(meetingRec)+"?parts=room", "", nil, http.StatusOK)
	if roomOnly["can_speak"] != true || roomOnly["attendance"] != recordingwire.AttendanceListener {
		t.Fatalf("?parts=room after SetCanSpeak(true) = %v", roomOnly)
	}

	// Invalid attendance value returns 400.
	h.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "host"}, http.StatusBadRequest)
	// Restricted role returns 403.
	h.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "readonly", map[string]any{"attendance": "participant"}, http.StatusForbidden)

	// Valid switch listener -> participant updates meeting.json, returns new state, and notifies capture feed.
	res := h.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "participant"}, http.StatusOK)
	if res["attendance"] != recordingwire.AttendanceParticipant || res["can_speak"] != true {
		t.Fatalf("PUT attendance response = %v", res)
	}
	select {
	case att := <-gotAtt:
		if att != recordingwire.AttendanceParticipant {
			t.Fatalf("OnAttendance = %q, want participant", att)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnAttendance callback")
	}

	// Capture.SetAttendance persists listener back to meeting.json.
	if err := capPort.SetAttendance(ctx, meetingRec, recordingwire.AttendanceListener); err != nil {
		t.Fatalf("Capture.SetAttendance: %v", err)
	}
	roomOnly = h.do("GET", livePath(meetingRec)+"?parts=room", "", nil, http.StatusOK)
	if roomOnly["attendance"] != recordingwire.AttendanceListener || roomOnly["can_speak"] != true {
		t.Fatalf("?parts=room after Capture.SetAttendance = %v", roomOnly)
	}

	// Closing the feed immediately clears can_speak back to false.
	_ = feed.Close()
	waitFor(t, "can_speak clears on feed close", func() bool {
		v := h.do("GET", livePath(meetingRec), "", nil, http.StatusOK)
		return v["can_speak"] != true
	})

	// Once stopped, PUT /attendance is refused with 409.
	if _, err := capPort.Stop(context.Background(), meetingRec); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	h.do("PUT", "/api/v1/recordings/"+meetingRec+"/attendance", "", map[string]any{"attendance": "participant"}, http.StatusConflict)
}
