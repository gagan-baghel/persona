package recording

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// Full duplex during bot speech: while Persona is speaking, echo matching Persona's spoken text is
// marked Echo=true and suppressed, whereas distinct human speech during the same open Speaking window
// is transcribed, kept with Echo=false, delivered to live lines, and included in TranscriptOfRecord.
func TestCaptureFullDuplexTranscribesHumanSpeechDuringBotSpeaking(t *testing.T) {
	h := newHubFixture(t)
	const (
		botReply     = "I checked the schedule and next Monday morning is open."
		humanBargeIn = "Please explain the shared document on screen right now."
		afterSpeech  = "Got it, let us continue with the next topic."
	)
	h.tr.set(func(f *fakeTranscriber) {
		f.live = jobScript{
			lines: []fakeLine{
				{start: 1.0, end: 2.5, text: botReply},     // echo of bot's own speech
				{start: 2.8, end: 4.2, text: humanBargeIn}, // participant talking while bot is still speaking
				{start: 5.0, end: 6.0, text: afterSpeech},  // normal speech after bot stops
			},
		}
		f.replay = jobScript{windows: []fakeWindow{
			{0, 6.5, false, []fakeLine{
				{start: 1.0, end: 2.5, text: botReply},
				{start: 2.8, end: 4.2, text: humanBargeIn},
				{start: 5.0, end: 6.0, text: afterSpeech},
			}},
		}}
	})

	capPort := h.s.Capture()
	ctx := context.Background()
	started := time.Now().UTC().Add(-time.Minute)

	if _, err := capPort.Put(ctx, meetingRec, larkUpload(1, started, false)); err != nil {
		t.Fatalf("Capture.Put: %v", err)
	}
	col := &captureCollector{}
	feed, err := capPort.OpenFeed(ctx, meetingRec, col.callbacks())
	if err != nil {
		t.Fatalf("OpenFeed: %v", err)
	}
	defer feed.Close()

	if err := feed.Start(&recordingwire.Timeline{
		Roles: []recordingwire.TimelineRole{{At: 0, Attendance: recordingwire.AttendanceParticipant}},
	}); err != nil {
		t.Fatalf("feed.Start: %v", err)
	}
	waitFor(t, "feed ready", func() bool {
		col.mu.Lock()
		defer col.mu.Unlock()
		return len(col.ready) == 1
	})

	// Persona starts speaking at t=0.8s and keeps speaking until t=4.5s.
	if err := feed.Speaking(true, 0.8, botReply); err != nil {
		t.Fatalf("Speaking(true): %v", err)
	}
	sendPCMChunks(t, feed, pcmForSeconds(4.6))
	waitFor(t, "held lines during bot speech", func() bool {
		return h.runHas(meetingRec, func(r *hubRun) bool { return len(r.held) >= 2 })
	})
	if err := feed.Speaking(false, 4.5, botReply); err != nil {
		t.Fatalf("Speaking(false): %v", err)
	}
	sendPCMChunks(t, feed, pcmForSeconds(2.0))

	waitFor(t, "human barge-in and post-speech lines delivered without echo", func() bool {
		return slices.Equal(col.lineTexts(), []string{humanBargeIn, afterSpeech})
	})

	if err := feed.End(recordingwire.CaptureEndAtCursor); err != nil {
		t.Fatalf("feed.End: %v", err)
	}

	if got := h.hubEcho(meetingRec); !slices.Equal(got, []bool{true, false, false}) {
		t.Fatalf("hub echo marks = %v, want [true false false]", got)
	}

	// Complete upload with a lagged zero-length duplicate of humanBargeIn; TranscriptOfRecord must
	// keep the hub human speech once and avoid duplicating it.
	uDone := larkUpload(2, started, true, kbwire.RecordingSegment{Start: 42.0, End: 42.0, Text: humanBargeIn})
	uDone.Duration = 6.6
	if _, err := capPort.Put(ctx, meetingRec, uDone); err != nil {
		t.Fatalf("complete Capture.Put: %v", err)
	}
	recTimings(h.s, map[string]time.Duration{"finalGapWait": 0}, nil)
	h.finalState(meetingRec, "final")

	// RecordOf is the transcript of record (hub + device merge); the removed
	// MeetingStore.RecordingSegments wide port forwarded to the same read.
	segs, err := writersOf(h.engine()).RecordOf(meetingRec)
	if err != nil {
		t.Fatalf("RecordOf: %v", err)
	}
	var nonEcho []string
	for _, sg := range segs {
		if !sg.Echo {
			nonEcho = append(nonEcho, sg.Text)
		}
	}
	if !slices.Equal(nonEcho, []string{humanBargeIn, afterSpeech}) {
		t.Fatalf("non-echo TranscriptOfRecord = %#v, want [%q %q]", nonEcho, humanBargeIn, afterSpeech)
	}
	// Verify Persona's spoken text was captured on the timeline.
	_, rec, err := writersOf(h.engine()).MeetingRead(meetingRec)
	if err != nil {
		t.Fatalf("MeetingRead: %v", err)
	}
	if rec.Conv == nil || rec.Conv.Transcription == nil || len(rec.Conv.Transcription.Timeline.Speaking) != 1 ||
		!strings.Contains(rec.Conv.Transcription.Timeline.Speaking[0].Text, "next Monday morning") {
		t.Fatalf("timeline speaking = %+v", rec.Conv)
	}
}
