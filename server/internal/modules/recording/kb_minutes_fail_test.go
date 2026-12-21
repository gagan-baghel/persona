package recording

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestMinutesFailedNotifiesOwnerAndRegenerateResets(t *testing.T) {
	h := newHubFixture(t)
	h.f.hello.Locale = "en-US"

	start := time.Date(2026, 12, 8, 2, 30, 0, 0, time.UTC)
	ended := start.Add(45 * time.Minute)
	e := h.engine()
	if _, err := writersOf(e).PutRecording(meetingRec, recordingwire.RecordingUpload{
		Revision:  1,
		StartedAt: start,
		EndedAt:   &ended,
		Duration:  2700,
		Language:  "en",
		Device:    recordingwire.DeviceLark,
		Title:     "Quarterly Planning",
		Segments:  []kbwire.RecordingSegment{{Start: 0, End: 10, Text: "Review Q4 roadmap."}},
		Complete:  true,
		Kind:      recordingwire.RecordingMeeting,
	}, ended.Add(time.Minute)); err != nil {
		t.Fatalf("PutRecording: %v", err)
	}

	// Simulate reaching MinutesFailed with reason=truncated and trigger the module callback.
	rec := h.stored(meetingRec)
	rec.MinutesState = recordingwire.MinutesFailed
	rec.MinutesFails = recordingwire.MinutesTries
	rec.MinutesFailRev = rec.Revision
	rec.MinutesFailReason = recordingwire.MinutesFailTruncated
	if err := e.RecordingCore().PutMeta(&rec); err != nil {
		t.Fatalf("PutMeta: %v", err)
	}

	h.s.Recordings.minutesFailed(context.Background(), rec)

	h.f.mu.Lock()
	pushes := append([]Notification(nil), h.f.pushes...)
	h.f.mu.Unlock()
	if len(pushes) != 1 {
		t.Fatalf("pushes = %d, want 1", len(pushes))
	}
	if pushes[0].RecordingID != meetingRec {
		t.Fatalf("push RecordingID = %q, want %q", pushes[0].RecordingID, meetingRec)
	}
	lang := h.s.Lang(context.Background())
	wantTitle := i18n.T(lang, "assistant-minutes.failed_title")
	wantReason := i18n.T(lang, "assistant-minutes.failed_reason_truncated")
	if pushes[0].Title != wantTitle {
		t.Fatalf("push Title = %q, want %q", pushes[0].Title, wantTitle)
	}
	if !strings.Contains(pushes[0].Body, "Quarterly Planning") || !strings.Contains(pushes[0].Body, wantReason) {
		t.Fatalf("push Body = %q, expected recording name and failure reason %q", pushes[0].Body, wantReason)
	}
	h.s.mu.Lock()
	chPushed := h.s.channelsPushedCnt
	h.s.mu.Unlock()
	if chPushed != 1 {
		t.Fatalf("channelsPushedCnt = %d, want 1", chPushed)
	}

	// POST /api/v1/recordings/{id}/minutes resets failures/reason and returns 202 pending.
	out := h.do("POST", "/api/v1/recordings/"+meetingRec+"/minutes", "", nil, http.StatusAccepted)
	if out["state"] != string(recordingwire.MinutesPending) {
		t.Fatalf("regenerate response = %v, want state=pending", out)
	}
	after := h.stored(meetingRec)
	if after.MinutesState != recordingwire.MinutesPending {
		t.Fatalf("after regenerate MinutesState = %q, want pending", after.MinutesState)
	}
	if after.MinutesFails != 0 || after.MinutesFailReason != "" || after.MinutesFailRev != 0 {
		t.Fatalf("after regenerate failure fields not cleared: fails=%d rev=%d reason=%q",
			after.MinutesFails, after.MinutesFailRev, after.MinutesFailReason)
	}
}
