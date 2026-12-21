//go:build !persona_without_recording && !persona_core_only

package all

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The live routes have their own tests in recording. Only the knowledge base
// builds detail.meta, which includes room state but excludes live material.
func TestRecordingMeetingDetailAndRetention(t *testing.T) {
	r := newRecordingModule(t)
	r.roomUp(moduleMeetingID, "listener")
	r.do("PUT", "/api/v1/recordings/"+moduleMeetingID+"/private", "", map[string]bool{"private": true}, http.StatusOK)
	if _, err := r.writers().LiveUpdate(moduleMeetingID, func(l *recordingwire.Live, _ recordingwire.Recording) error {
		l.Segments = []recordingwire.LiveSegment{{Start: 5, End: 9, Text: "line 1"}}
		l.Topics = []recordingwire.LiveTopic{{Title: "Export", State: "current"}}
		l.Highlights = []recordingwire.LiveHighlight{{At: 5, End: 9, Text: "The export cap stays for this release."}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 16, 9))); err != nil {
		t.Fatal(err)
	}
	const photos = "/api/v1/recordings/" + moduleMeetingID + "/photos"
	photo := map[string]any{"id": "b0000000-0000-4000-8000-000000000001", "at": 5, "text": "Whiteboard",
		"mime": "image/png", "data": base64.StdEncoding.EncodeToString(img.Bytes())}
	r.do("POST", photos, "", photo, http.StatusOK)
	checkDetail := func() {
		t.Helper()
		d, err := r.engine().Get(recordingwire.KindRecording, moduleMeetingID, 0)
		if err != nil {
			t.Fatal(err)
		}
		var meta map[string]any
		if err := json.Unmarshal(d.Meta, &meta); err != nil {
			t.Fatal(err)
		}
		if meta["private"] != true || meta["attendance"] != "listener" || meta["room"].(map[string]any)["state"] != "ready" || meta["revs"] != nil {
			t.Fatalf("detail.meta %v", meta)
		}
		for _, word := range []string{"photo", "Whiteboard", "line 1", "topics", "lines", "highlights", "export cap stays"} {
			if strings.Contains(string(d.Meta), word) {
				t.Fatalf("detail.meta contains %q: %s", word, d.Meta)
			}
		}
	}
	checkDetail()
	r.do("DELETE", photos+"/1", "", nil, http.StatusOK)
	checkDetail()

	photo["id"] = "b0000000-0000-4000-8000-000000000002"
	r.do("POST", photos, "", photo, http.StatusOK)
	r.upload(moduleMeetingID, 2, map[string]any{"room": map[string]any{"attendance": "listener"}, "complete": true, "ended_at": time.Now().UTC(),
		"segments": []map[string]any{{"start": 0, "end": 9, "text": "We keep the cap."}}})
	if _, err := r.writers().MeetingUpdate(moduleMeetingID, func(m *recordingwire.Meeting, _ recordingwire.Recording) error {
		m.Room.State = recordingwire.RoomEnded
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.reply = `{"title":"Design review","decisions":[{"text":"Keep the budget","photo":2}]}`
	if n := r.writers().WriteMinutes(t.Context(), 1); n != 1 {
		t.Fatalf("wrote %d minutes", n)
	}
	for _, trimmed := range []bool{false, true} {
		if trimmed {
			r.engine().PruneRecordings(time.Now().AddDate(0, 0, 30))
		}
		m, rec, err := r.writers().MeetingRead(moduleMeetingID)
		if err != nil || rec.Trimmed() != trimmed || m.Room == nil || m.Room.State != recordingwire.RoomEnded {
			t.Fatalf("after trim=%t: room %+v, recording %+v, err %v", trimmed, m.Room, rec, err)
		}
		ps, _, err := r.engine().PhotosRead(moduleMeetingID)
		if err != nil || len(ps) != 1 || ps[0].N != 2 || !ps[0].Cited {
			t.Fatalf("cited photos after trim=%t: %v, %v", trimmed, ps, err)
		}
	}
	photo["id"] = "b0000000-0000-4000-8000-000000000003"
	wantRecordingCode(t, r.do("POST", photos, "", photo, http.StatusConflict), "transcript_expired")
}

func TestRecordingMinutesFailurePersistsAndResets(t *testing.T) {
	h := newRecordingModule(t)
	h.modelErr = aiwire.ErrTruncated
	h.upload(moduleMeetingID, 1, map[string]any{"title": "Quarterly Planning", "complete": true, "ended_at": time.Now().UTC(),
		"segments": []map[string]any{{"start": 0, "end": 10, "text": "Review Q4 roadmap."}}})
	for range recordingwire.MinutesTries {
		h.writers().WriteMinutes(t.Context(), 1)
	}
	h.reopen(false)
	r, ok := h.engine().Store.Recording(moduleMeetingID)
	if !ok || r.MinutesState != recordingwire.MinutesFailed || r.MinutesFailReason != recordingwire.MinutesFailTruncated ||
		r.MinutesFailRev != r.Revision || r.MinutesFails != recordingwire.MinutesTries {
		t.Fatalf("failure after reopening: %+v", r)
	}
	if len(h.pushes) != 1 || h.channels != 1 || h.pushes[0].RecordingID != moduleMeetingID ||
		h.pushes[0].Title != i18n.T(i18n.En, "assistant-minutes.failed_title") ||
		!strings.Contains(h.pushes[0].Body, "Quarterly Planning") ||
		!strings.Contains(h.pushes[0].Body, i18n.T(i18n.En, "assistant-minutes.failed_reason_truncated")) {
		t.Fatalf("notifications: %+v, channels: %d", h.pushes, h.channels)
	}
	out := h.do("POST", "/api/v1/recordings/"+moduleMeetingID+"/minutes", "", nil, http.StatusAccepted)
	h.reopen(true)
	r, ok = h.engine().Store.Recording(moduleMeetingID)
	if out["state"] != "pending" || !ok || r.MinutesState != recordingwire.MinutesPending ||
		r.MinutesFails != 0 || r.MinutesFailReason != "" || r.MinutesFailRev != 0 {
		t.Fatalf("regeneration: %v, stored: %+v", out, r)
	}
}

func TestRecordingTranscriptionModeInDetail(t *testing.T) {
	h := newRecordingHub(t)
	h.hubUpload(moduleMeetingID, 1, nil)
	h.upload(moduleMeetingID, 2, map[string]any{"transcription": "device"})
	assertHubDetail := func() recordingwire.TranscriptionView {
		t.Helper()
		d, err := h.engine().Get(recordingwire.KindRecording, moduleMeetingID, 0)
		if err != nil {
			t.Fatal(err)
		}
		var meta struct {
			Transcription *recordingwire.TranscriptionView `json:"transcription"`
		}
		if err := json.Unmarshal(d.Meta, &meta); err != nil {
			t.Fatalf("detail.meta: %s %v", d.Meta, err)
		}
		tr := meta.Transcription
		if tr == nil || tr.Mode != "hub" || tr.State != "live" || tr.Gaps == nil || len(*tr.Gaps) != 0 {
			t.Fatalf("detail.meta: %s", d.Meta)
		}
		return *tr
	}
	assertHubDetail()
	waitForRecording(t, "fallback in detail", func() bool { return assertHubDetail().Fallback })
}

func TestRecordingFinalPassDetail(t *testing.T) {
	h := newRecordingHub(t)
	h.meetingAudio(false)
	w := h.request("PUT", "/api/v1/recordings/"+moduleMeetingID+"/audio?at=2", "", make([]byte, 4*recordingwire.AudioRate))
	if w.Code != http.StatusOK {
		t.Fatalf("gap upload: %d %s", w.Code, w.Body)
	}
	h.startPasses(transcriptionScript{windows: []replayWindow{
		{0, 3, false, []replayLine{{0.5, 1.5, "Replay one."}, {2.2, 2.8, "Replay in the gap."}}}, {3, 6, true, nil}}})
	h.waitFinal()
	d, err := h.engine().Get(recordingwire.KindRecording, moduleMeetingID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, sg := range d.Segments {
		texts = append(texts, sg.Text+"/"+sg.Source)
	}
	if !slices.Equal(texts, []string{"Replay one./hub", "Replay in the gap./hub", "Live two./hub"}) {
		t.Fatalf("detail.segments %q", texts)
	}
	audioDir := filepath.Join(h.dir, recordingwire.KindRecording, moduleMeetingID, "attachments", "audio")
	if _, err := os.Stat(audioDir); err != nil {
		t.Fatalf("audio before minutes: %v", err)
	}
	h.reply = `{"title":"Design review","decisions":[{"text":"Keep the cap","line":1}]}`
	if n := h.writers().WriteMinutes(t.Context(), 1); n != 1 {
		t.Fatalf("wrote %d minutes", n)
	}
	if _, err := os.Stat(audioDir); !os.IsNotExist(err) {
		t.Fatalf("audio after minutes: %v", err)
	}
}

func TestRecordingFinalPassEchoInDetail(t *testing.T) {
	h := newRecordingHub(t)
	h.meetingAudio(false)
	h.hubUpload(moduleMeetingID, 3, map[string]any{"complete": true, "duration": 6, "ended_at": time.Now().UTC(), "segments": recordingPhoneSegments(),
		"timeline": map[string]any{"speaking": []map[string]any{{"start": 4, "end": 5.2, "text": "Bo owns the regression test."}}}})
	h.startPasses(transcriptionScript{windows: []replayWindow{
		{0, 6, false, []replayLine{{0.5, 1.5, "Replay one."},
			{4.2, 5.0, "Bo owns the regression test."}, {4.4, 4.9, "Wait, who owns the docs?"}}}}})
	h.waitFinal()
	d, err := h.engine().Get(recordingwire.KindRecording, moduleMeetingID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var marked []string
	for _, sg := range d.Segments {
		if sg.Echo {
			marked = append(marked, sg.Text)
		}
	}
	if !slices.Equal(marked, []string{"Bo owns the regression test."}) {
		t.Fatalf("detail.segments %+v", d.Segments)
	}
	md, err := os.ReadFile(filepath.Join(h.dir, recordingwire.KindRecording, moduleMeetingID, "transcript.md"))
	if err != nil || !strings.Contains(string(md), "[Persona 回声] Bo owns the regression test.") { // i18n-ignore: stored transcript marker
		t.Fatalf("transcript.md %s %v", md, err)
	}
	r, ok := h.engine().Store.Recording(moduleMeetingID)
	if want := len("Replay one.") + len("Wait, who owns the docs?") + len("Phone in the gap."); !ok || r.Chars != want {
		t.Fatalf("recording %+v, want %d characters without echo", r, want)
	}
}
