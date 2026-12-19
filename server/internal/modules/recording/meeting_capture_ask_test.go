package recording

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// captionAsker is the capture port's caption question, as the meeting bot finds it (meetingbot captions_ask.go).
type captionAsker interface {
	AskFromCaptions(ctx context.Context, id, askID string, at float64) (recordingwire.LiveAsk, error)
}

func captionPort(t *testing.T, s *Recordings) captionAsker {
	t.Helper()
	asker, ok := recordingwire.Capture(capturePort{s: s}).(captionAsker)
	if !ok {
		t.Fatal("the capture port does not answer caption questions")
	}
	return asker
}

// A caption that called on Persona goes to the room as a caption question: the lines before it as context, and the
// caption instructions (answer only what speaks to Persona, never a question for the owner, NO_ANSWER otherwise). The
// answer comes back on the ask; asking again with the same id gives the stored question, not a second one.
func TestCaptureAskFromCaptions(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, "participant")
	r.do("POST", livePath(meetingRec), "", `{"from":0,"segments":[{"start":10,"end":14,"text":"Sam: Persona, who owns the test?"}]}`, http.StatusOK)
	r.f.mu.Lock()
	r.f.items = []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "heard", ClientMsgID: askMsgID(askOne, 1)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Bo owns the test."},
	}
	r.f.mu.Unlock()
	asker := captionPort(t, r.s.Recordings)
	a, err := asker.AskFromCaptions(context.Background(), meetingRec, askOne, 14.5)
	if err != nil || a.State != askAnswered || a.QuestionSource != askHeard || !a.Captions || a.Answer != "Bo owns the test." || len(a.Heard) != 1 {
		t.Fatalf("AskFromCaptions = %+v, %v", a, err)
	}
	once := r.sentOnce()
	text, _ := once[len(once)-1]["text"].(string)
	if !strings.Contains(text, `"kind":"meeting"`) || !strings.Contains(text, "Persona, who owns the test?") ||
		!strings.Contains(text, "anyone else, or a line that only mentions Persona") || !strings.Contains(text, prompts.MeetingNoAnswer) ||
		strings.Contains(text, "addressed to Persona or to") {
		t.Fatalf("the room got %v", once[len(once)-1])
	}
	again, err := asker.AskFromCaptions(context.Background(), meetingRec, askOne, 14.5)
	if err != nil || again.Answer != a.Answer || len(r.sentOnce()) != len(once) {
		t.Fatalf("asked again: %+v, %v; sent %d, want %d", again, err, len(r.sentOnce()), len(once))
	}
	if asks := m(r).asksOf(meetingRec); len(asks) != 1 || asks[0]["answer"] != "Bo owns the test." {
		t.Fatalf("the meeting page's questions = %v, want the answered caption question", asks)
	}
}

// A caption the room finds was not for Persona (it replies NO_ANSWER: a question for the owner, a mention) ends
// no_answer, and the meeting page does not list it.
func TestCaptureAskFromCaptionsNotForPersona(t *testing.T) {
	r := newRoomFixture(t)
	r.roomUp(meetingRec, "participant")
	r.do("POST", livePath(meetingRec), "", `{"from":0,"segments":[{"start":10,"end":14,"text":"Sam: Persona, Ada, can you send me the deck?"}]}`, http.StatusOK)
	r.f.mu.Lock()
	r.f.items = []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "heard", ClientMsgID: askMsgID(askOne, 1)},
		{ID: "a1", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: prompts.MeetingNoAnswer},
	}
	r.f.mu.Unlock()
	a, err := captionPort(t, r.s.Recordings).AskFromCaptions(context.Background(), meetingRec, askOne, 14.5)
	if err != nil || a.State != askFailed || a.Error != askNoAnswer || a.Answer != "" {
		t.Fatalf("AskFromCaptions = %+v, %v; want failed no_answer", a, err)
	}
	if asks := m(r).asksOf(meetingRec); len(asks) != 0 {
		t.Fatalf("the meeting page lists %v", asks)
	}
}

// Without a room, meeting.answer answers a caption question with the caption instructions; an empty answer (the
// caption was not for Persona) ends no_answer, not a model error.
func TestCaptionQuestionFromMaterial(t *testing.T) {
	mf := newMeetingFixture(t)
	mf.upload(meetingRec, 1, map[string]any{"attendance": "participant"})
	mf.do("POST", livePath(meetingRec), "", `{"from":0,"segments":[{"start":10,"end":14,"text":"Sam: Persona, Ada, can you send me the deck?"}]}`, http.StatusOK)
	mf.model.mu.Lock()
	mf.model.reply = `{"question":"","answer":"","sources":[]}`
	mf.model.mu.Unlock()
	a, err := captionPort(t, mf.s.Recordings).AskFromCaptions(context.Background(), meetingRec, askOne, 14.5)
	if err != nil || a.State != askFailed || a.Error != askNoAnswer {
		t.Fatalf("AskFromCaptions = %+v, %v; want failed no_answer", a, err)
	}
	calls := mf.model.called()
	if len(calls) != 1 || !strings.Contains(calls[0].System, "The question comes from the meeting's captions") ||
		!strings.Contains(calls[0].System, "anyone else, or a line that only mentions") {
		t.Fatalf("meeting.answer was not given the caption instructions: %d calls", len(calls))
	}
}

// The caption variants of the prompts, byte for byte; the tap's variants stay as they were (their goldens unchanged).
func TestGoldenCaptionQuestion(t *testing.T) {
	golden(t, "meeting_room.heard_captions", prompts.RenderMeetingRoomHeard(prompts.MeetingRoomHeard{Owner: "Ada", At: "30:34", Captions: true,
		Lines: []prompts.MeetingLine{{At: "30:02", Text: "Sam: Persona, what did we decide last time?"}}}))
	golden(t, "meeting_answer.system_captions", prompts.RenderMeetingAnswer(prompts.MeetingAnswer{Owner: "Ada",
		Today: "2026-11-10 (Tuesday)", Language: "en-US", Captions: true}))
}

// The owner's card for a meeting is kept in its capture: an upload after it does not wipe it, the first time stays,
// and a restart reads it back from ActiveCaptures (meetingbot owner_identity.go).
func TestCaptureOwnerAskedIsKept(t *testing.T) {
	mf := newMeetingFixture(t)
	port := capturePort{s: mf.s.Recordings}
	upload := func(rev int64) {
		t.Helper()
		if _, err := port.Put(context.Background(), meetingRec, recordingwire.RecordingUpload{Revision: rev, StartedAt: time.Now().Add(-time.Hour).UTC(),
			Language: "en-US", Device: recordingwire.DeviceLark, Kind: recordingwire.RecordingMeeting, Attendance: "participant",
			Capture: &recordingwire.MeetingCapture{Kind: recordingwire.CaptureKindLark, MeetingID: "7000999888777", MeetingNo: "123123123"}}); err != nil {
			t.Fatal(err)
		}
	}
	upload(1)
	first := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	if err := port.MarkCaptureOwnerAsked(context.Background(), meetingRec, first); err != nil {
		t.Fatal(err)
	}
	if err := port.MarkCaptureOwnerAsked(context.Background(), meetingRec, first.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	upload(2)
	actives, err := port.ActiveCaptures(context.Background(), recordingwire.CaptureKindLark)
	if err != nil || len(actives) != 1 || !actives[0].Capture.OwnerAskedAt.Equal(first) {
		t.Fatalf("ActiveCaptures = %+v, %v; want owner_asked_at %s kept", actives, err, first)
	}
}

func m(r *roomFixture) *meetingFixture { return r.meetingFixture }
