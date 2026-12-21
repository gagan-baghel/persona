//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/modules/recording/writers"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// TestMinutesIncludePersonaSpokenAndExcludeEcho verifies that:
//  1. ASR echo of Persona's voice (matching Timeline.Speaking via EchoOf) is marked Echo: true and excluded
//     from human transcript lines and minutes input.
//  2. Authoritative spoken utterances from Timeline.Speaking enter the minutes input tagged 〔Persona〕 in time order.
//  3. Points citing Persona's line are attributed to Who: "Persona" (both when the model sets who="Persona" and when
//     who is omitted), Persona is not listed in human Attendees, and minutes.md renders Persona attribution.
func TestMinutesIncludePersonaSpokenAndExcludeEcho(t *testing.T) {
	const personaAnswer = "The Q3 beta rollout is scheduled for Friday at 2 PM."
	const replyJSON = `{
		"title": "Q3 Rollout Sync",
		"where": "",
		"attendees": ["Ada", "Persona"],
		"headline": "Confirmed Friday 2 PM beta rollout window.",
		"conclusions": [{"text": "Q3 beta rolls out Friday at 2 PM.", "line": 4}],
		"topics": [{
			"title": "Beta schedule",
			"group": "",
			"icon": "release",
			"points": [
				{"text": "Ada asked when the Q3 beta rollout starts.", "line": 1, "who": "Ada"},
				{"text": "Confirmed the Q3 beta rollout is scheduled for Friday at 2 PM.", "line": 4, "who": "Persona"},
				{"text": "Follow-up confirmation of Friday 2 PM slot.", "line": 4, "who": ""}
			],
			"decisions": [
				{"text": "Keep Friday at 2 PM for the beta rollout.", "line": 3}
			]
		}],
		"actions": [],
		"open": [],
		"debates": []
	}`

	e, m, clock, _ := hubMinutesEngine(t, replyJSON)
	start := clock.Add(-time.Hour)
	tl := &recordingwire.Timeline{
		Roles: []recordingwire.TimelineRole{{At: 0, Attendance: recordingwire.AttendanceParticipant}},
		Speaking: []recordingwire.SpokenSpan{
			{Start: 12, End: 18, Text: personaAnswer},
		},
	}

	u := hubUpload(1, start, true, nil)
	u.Device = recordingwire.DeviceLark
	u.Language = "en-US"
	u.Calendar = &recordingwire.RecordingCalendar{Title: "Q3 Rollout Sync", Attendees: []string{"Ada"}}
	u.Timeline = tl
	putRecording(t, e, recID, u, *clock)

	// Simulate hub ASR returning: human question, Persona's own echo (judged by EchoOf), and human confirmation.
	echoText := personaAnswer
	if !writers.EchoOf(*tl, 12.2, 17.8, echoText) {
		t.Fatal("EchoOf must detect ASR echo overlapping Timeline.Speaking")
	}
	hubSegs := []kbwire.RecordingSegment{
		hseg(2, 9, "Ada: Persona, when does the Q3 beta rollout start?"),
		{Start: 12.2, End: 17.8, Text: echoText, Echo: true},
		hseg(22, 28, "Ada: Great, let's keep Friday at 2 PM."),
	}
	if _, err := e.HubTranscriptPut(recID, recordingwire.HubPassLive, hubSegs); err != nil {
		t.Fatalf("HubTranscriptPut: %v", err)
	}
	finishTranscription(t, e, recID, recordingwire.TranscriptionFinal, nil)

	if n := e.WriteMinutes(context.Background(), 2); n != 1 {
		t.Fatalf("WriteMinutes wrote %d, want 1", n)
	}
	if len(m.calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(m.calls))
	}

	// System prompt carries PersonaSpoke guidance.
	sysPrompt, userPrompt := m.calls[0][0], m.calls[0][1]
	if !strings.Contains(sysPrompt, "〔Persona〕") {
		t.Fatalf("system prompt missing PersonaSpoke guidance:\n%s", sysPrompt)
	}

	// User prompt includes Persona's authoritative utterance tagged 〔Persona〕 exactly once,
	// and never includes the echo segment ([2]) as human speech.
	if strings.Count(userPrompt, personaAnswer) != 1 {
		t.Fatalf("persona answer count in user prompt = %d, want 1:\n%s", strings.Count(userPrompt, personaAnswer), userPrompt)
	}
	if !strings.Contains(userPrompt, "[4]") || !strings.Contains(userPrompt, "〔Persona〕 "+personaAnswer) {
		t.Fatalf("user prompt missing 〔Persona〕 line [4]:\n%s", userPrompt)
	}
	if strings.Contains(userPrompt, "[2]") {
		t.Fatalf("echo segment [2] leaked into minutes user prompt:\n%s", userPrompt)
	}

	// Generated minutes attribute both Persona points to "Persona", omit "Persona" from human Attendees,
	// and render Persona attribution in minutes.md.
	got, err := e.Store.ReadMinutes(recID)
	if err != nil {
		t.Fatalf("ReadMinutes: %v", err)
	}
	if slices.Contains(got.Attendees, "Persona") {
		t.Fatalf("Persona should not be added to human attendees: %v", got.Attendees)
	}
	if len(got.Points) != 3 {
		t.Fatalf("points = %+v, want 3", got.Points)
	}
	if got.Points[0].Who != "Ada" || got.Points[1].Who != "Persona" || got.Points[2].Who != "Persona" {
		t.Fatalf("point attributions = [%q, %q, %q], want [Ada, Persona, Persona]",
			got.Points[0].Who, got.Points[1].Who, got.Points[2].Who)
	}
	mdRaw, err := os.ReadFile(e.Store.Path(recordingwire.KindRecording, recID, "minutes.md"))
	if err != nil {
		t.Fatalf("read minutes.md: %v", err)
	}
	if !strings.Contains(string(mdRaw), "Persona") {
		t.Fatalf("minutes.md missing Persona attribution:\n%s", mdRaw)
	}
}
