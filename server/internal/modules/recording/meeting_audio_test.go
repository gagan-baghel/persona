package recording

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// The upload's 200 says the mode in effect: hub when asked and ready, device with unavailable when the contribution
// is not ready, device on a meeting naming none, not_meeting for hub asked of a note; the mode never changes after.
func TestTranscriptionModeOnUpload(t *testing.T) {
	h := newHubFixture(t)
	if out := h.hubUpload(meetingRec, 1, nil); out["transcription"] != "hub" || out["transcription_problem"] != nil {
		t.Fatalf("hub: %v", out)
	}
	if out := h.upload(meetingRec, 2, map[string]any{"transcription": "device"}); out["transcription"] != "hub" {
		t.Fatalf("a later upload changed the mode: %v", out)
	}
	if out := h.upload(meetingOther, 1, nil); out["transcription"] != "device" || out["transcription_problem"] != nil {
		t.Fatalf("a meeting naming none: %v", out)
	}
	note := "66666666-6666-4666-8666-666666666666"
	if out := h.upload(note, 1, map[string]any{"kind": "note", "transcription": "hub"}); out["transcription"] != "device" ||
		out["transcription_problem"] != "not_meeting" {
		t.Fatalf("a note: %v", out)
	}
	if out := h.upload("77777777-7777-4777-8777-777777777777", 1, map[string]any{"kind": "note"}); out["transcription"] != nil {
		t.Fatalf("a note naming none: %v", out)
	}
	h.tr.set(func(f *fakeTranscriber) { f.infoErr = errDial })
	h.s.transcriptionReadinessChanged()
	notReady := "88888888-8888-4888-8888-888888888888"
	if out := h.hubUpload(notReady, 1, nil); out["transcription"] != "device" || out["transcription_problem"] != "unavailable" {
		t.Fatalf("not ready: %v", out)
	}
	if tr := h.transcription(notReady); tr["mode"] != "device" || tr["state"] != nil {
		t.Fatalf("device mode's transcription: %v", tr)
	}
	if tr := h.transcription(meetingRec); tr["mode"] != "hub" || tr["state"] != "live" || tr["gaps"] == nil {
		t.Fatalf("hub mode's transcription: %v", tr)
	}
	// POST …/live of a device-mode meeting says its transcription too (once a mode was named).
	device := "14141414-1414-4414-8414-141414141414"
	h.upload(device, 1, map[string]any{"attendance": "listener", "transcription": "device"})
	out := h.do("POST", livePath(device), "", `{"from":0,"segments":[{"start":1,"end":2,"text":"Hello"}]}`, http.StatusOK)
	if tr, _ := out["transcription"].(map[string]any); tr["mode"] != "device" || out["revs"] != nil {
		t.Fatalf("POST …/live: %v", out)
	}
	// No audio socket connects in this test. Its normal fallback clock may have
	// elapsed already; fallback adds metadata without changing the chosen mode.
	run := h.s.hubRunFor(transcriptionOf(h.engine()), meetingRec)
	if run == nil {
		t.Fatal("missing hub transcription run")
	}
	run.mu.Lock()
	fallbackDue := run.downSince.Add(h.s.tmNow().fallbackAfter)
	run.mu.Unlock()
	run.tick(fallbackDue)
	if tr := h.transcription(meetingRec); tr["fallback"] != true {
		t.Fatalf("live view did not expose the legitimate fallback: %+v", tr)
	}
}

func TestAudioPutAndSeekOverflowReturnAudioFull(t *testing.T) {
	h := newHubFixture(t)
	h.hubUpload(meetingRec, 1, nil)

	// PUT /api/v1/recordings/{id}/audio?at=... with values near/above math.MaxInt64/AudioRate must fail 413 audio_full.
	chunk := make([]byte, 4096) // 2048 samples
	for _, atQuery := range []string{"576460752303423.4", "100000000000000000000"} {
		out := h.do("PUT", "/api/v1/recordings/"+meetingRec+"/audio?at="+atQuery, "", string(chunk), http.StatusRequestEntityTooLarge)
		if out["code"] != codeAudioFull {
			t.Fatalf("PUT at=%s code=%v, want %s", atQuery, out["code"], codeAudioFull)
		}
	}

	// WebSocket seek near/above math.MaxInt64/AudioRate followed by audio must fail with audio_full, never bad_frame.
	for i, seekAt := range []float64{576460752303423.4, 1e20} {
		recID := meetingRec
		if i == 1 {
			recID = meetingOther
			h.hubUpload(recID, 1, nil)
		}
		p, _ := h.open(recID, 0, nil)
		p.send(map[string]any{"type": "seek", "at": seekAt})
		if err := p.c.Write(context.Background(), websocket.MessageBinary, chunk); err != nil {
			t.Fatalf("write binary after seek(%g): %v", seekAt, err)
		}
		errFrame := p.wait("error", 1)
		if errFrame["code"] != codeAudioFull {
			t.Fatalf("seek(%g) error frame = %v, want code %s", seekAt, errFrame, codeAudioFull)
		}
		p.waitClosed()
	}

	// In-process captureFeed.Seek with huge timestamp must also surface ErrAudioFull on the next Audio write.
	const feedRec = "31313131-3131-4131-8131-313131313131"
	h.hubUpload(feedRec, 1, nil)
	feed, err := h.s.Capture().OpenFeed(context.Background(), feedRec, recordingwire.CaptureCallbacks{})
	if err != nil {
		t.Fatalf("OpenFeed: %v", err)
	}
	t.Cleanup(func() { _ = feed.Close() })
	if err := feed.Start(nil); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := feed.Seek(1e20); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if err := feed.Audio(chunk); !errors.Is(err, recordingwire.ErrAudioFull) {
		t.Fatalf("feed.Audio after Seek(1e20) = %v, want ErrAudioFull", err)
	}
}

func TestDayAudioPut(t *testing.T) {
	h := newHubFixture(t)
	h.upload(meetingRec, 1, map[string]any{"kind": "day", "day": "2026-11-11", "tz": "UTC"})
	route := "/api/v1/recordings/" + meetingRec + "/audio?from_sample="
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "")
	wantCode(t, h.do("PUT", route+"0", "", "abcd", http.StatusConflict), codeNotHub)
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	for _, bad := range []string{"", "-1", "1.5", "0&at=0", "0&from_sample=1"} {
		wantCode(t, h.do("PUT", route+bad, "", "abcd", http.StatusBadRequest), codeBadAudio)
	}
	wantCode(t, h.do("PUT", route+"1382399999", "", "abcd", http.StatusRequestEntityTooLarge), codeAudioFull)
	got := h.do("PUT", route+"1382399998", "", "abcd", http.StatusOK)
	if got["held"] == nil || got["gaps"] != nil {
		t.Fatalf("day response: %v", got)
	}
}
