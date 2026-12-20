package recording

import (
	"context"
	"net/http"
	"testing"
)

func TestDayAudioUploadSettingSharedWithAssistant(t *testing.T) {
	// settings.RecordingDayAudioUploadKey is the same row; the recording package deliberately does not import the
	// assistant settings package (the module boundary), so keep the literal pinned here.
	if dayAudioUploadSettingKey != "assistant.recording_day_audio_upload" {
		t.Fatalf("setting key = %q", dayAudioUploadSettingKey)
	}

	h := newHubFixture(t)
	list := "/api/v1/recordings"
	put := "/api/v1/recordings/day-audio-upload"
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "")
	out := h.do("GET", list, "", nil, http.StatusOK)
	if _, ok := out["day_audio_staging"]; ok {
		t.Fatalf("staging flag present while disabled: %v", out)
	}
	if _, ok := out["day_audio_upload"]; ok {
		t.Fatalf("upload flag present while staging is disabled: %v", out)
	}

	h.do("PUT", put, roleExtension, `{"enabled":true}`, http.StatusForbidden)
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	out = h.do("GET", list, "", nil, http.StatusOK)
	if out["day_audio_staging"] != true || out["day_audio_upload"] != false {
		t.Fatalf("initial capability response: %v", out)
	}

	for _, body := range []string{``, `{}`, `true`, `{"enabled":"true"}`, `{"enabled":1}`, `{"enabled":null}`, `{"enabled":true,"extra":false}`} {
		h.do("PUT", put, "", body, http.StatusBadRequest)
	}

	h.f.mu.Lock()
	beforeEvents := len(h.f.events)
	h.f.mu.Unlock()
	out = h.do("PUT", put, "", `{"enabled":true}`, http.StatusOK)
	if out["day_audio_upload"] != true {
		t.Fatalf("enable response: %v", out)
	}
	var stored bool
	if found, err := h.s.h.Setting(context.Background(), dayAudioUploadSettingKey, &stored); err != nil || !found || !stored {
		t.Fatalf("stored setting: found=%v value=%v err=%v", found, stored, err)
	}
	h.f.mu.Lock()
	events := append([]string(nil), h.f.events[beforeEvents:]...)
	h.f.mu.Unlock()
	foundEvent := false
	for _, event := range events {
		foundEvent = foundEvent || event == "assistant_settings_changed"
	}
	if !foundEvent {
		t.Fatalf("no assistant_settings_changed event in %v", events)
	}
	if out = h.do("GET", list, "", nil, http.StatusOK); out["day_audio_upload"] != true {
		t.Fatalf("list after enable: %v", out)
	}

	out = h.do("PUT", put, "", `{"enabled":false}`, http.StatusOK)
	if out["day_audio_upload"] != false {
		t.Fatalf("disable response: %v", out)
	}
	if out = h.do("GET", list, "", nil, http.StatusOK); out["day_audio_upload"] != false {
		t.Fatalf("list after disable: %v", out)
	}
}

func TestDayAudioCompleteRouteIsIdempotentAndReopensAfterLateSample(t *testing.T) {
	h := newHubFixture(t)
	h.upload(meetingRec, 1, map[string]any{"kind": "day", "day": "2026-11-11", "tz": "UTC"})
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "")
	wantCode(t, h.do("POST", "/api/v1/recordings/"+meetingRec+"/audio/complete", "", nil, http.StatusConflict), codeNotHub)
	t.Setenv("PERSONA_DAY_AUDIO_STAGING", "1")
	route := "/api/v1/recordings/" + meetingRec + "/audio"
	complete := route + "/complete"

	wantCode(t, h.do("POST", complete, "", nil, http.StatusNotFound), codeNoDayAudio)
	h.do("PUT", route+"?from_sample=0", "", "abcd", http.StatusOK)
	first := h.do("POST", complete, "", nil, http.StatusOK)
	if first["audio_upload_complete"] != true || first["audio_sealed_at"] == "" || first["audio_until"] == "" {
		t.Fatalf("complete response: %v", first)
	}
	sealedAt := first["audio_sealed_at"]
	second := h.do("POST", complete, "", nil, http.StatusOK)
	if second["audio_sealed_at"] != sealedAt {
		t.Fatalf("idempotent seal changed time: %v then %v", sealedAt, second["audio_sealed_at"])
	}

	h.do("PUT", route+"?from_sample=2", "", "efgh", http.StatusOK)
	again := h.do("POST", complete, "", nil, http.StatusOK)
	if again["audio_upload_complete"] != true || again["audio_sealed_at"] == "" {
		t.Fatalf("reseal after a late sample: %v", again)
	}
}
