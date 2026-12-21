package openaispeech

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestResolveSTTURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"http://127.0.0.1:8000", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"http://127.0.0.1:8000/", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"http://127.0.0.1:8000/v1", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"http://127.0.0.1:8000/v1/", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"http://127.0.0.1:8000/v1/audio", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"http://127.0.0.1:8000/v1/audio/transcriptions", "http://127.0.0.1:8000/v1/audio/transcriptions", false},
		{"https://api.openai.com/v1", "https://api.openai.com/v1/audio/transcriptions", false},
		{"https://speech.example.com/proxy/v1/", "https://speech.example.com/proxy/v1/audio/transcriptions", false},
		{"ftp://speech.example.com/v1", "", true},
		{"http://user:pass@127.0.0.1:8000/v1", "", true},
		{"not-a-url", "", true},
	}
	for _, tc := range cases {
		got, err := resolveSTTURL(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("resolveSTTURL(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("resolveSTTURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResolveTTSURL(t *testing.T) {
	cases := []struct {
		tts      string
		stt      string
		want     string
		explicit bool
		wantErr  bool
	}{
		{"", "", "", false, false},
		{"", "http://127.0.0.1:8000/v1", "http://127.0.0.1:8000/v1/audio/speech", false, false},
		{"", "http://127.0.0.1:8000/v1/audio/transcriptions", "http://127.0.0.1:8000/v1/audio/speech", false, false},
		{"", "http://127.0.0.1:8000", "http://127.0.0.1:8000/v1/audio/speech", false, false},
		{"http://127.0.0.1:8880/v1", "http://127.0.0.1:8000/v1", "http://127.0.0.1:8880/v1/audio/speech", true, false},
		{"http://127.0.0.1:8880", "", "http://127.0.0.1:8880/v1/audio/speech", true, false},
		{"http://127.0.0.1:8880/v1/audio/speech", "", "http://127.0.0.1:8880/v1/audio/speech", true, false},
		{"ws://127.0.0.1:8880/v1", "", "", true, true},
	}
	for _, tc := range cases {
		got, explicit, err := resolveTTSURL(tc.tts, tc.stt)
		if (err != nil) != tc.wantErr {
			t.Errorf("resolveTTSURL(%q, %q) err=%v, wantErr=%v", tc.tts, tc.stt, err, tc.wantErr)
			continue
		}
		if got != tc.want || explicit != tc.explicit {
			t.Errorf("resolveTTSURL(%q, %q) = (%q, %v), want (%q, %v)", tc.tts, tc.stt, got, explicit, tc.want, tc.explicit)
		}
	}
}

func TestFormDefaultsAndClamping(t *testing.T) {
	f := parseForm(nil)
	if f.sttModel() != "whisper-1" || f.ttsModel() != "tts-1" || f.ttsVoice() != "alloy" {
		t.Fatalf("unexpected defaults: %+v", f)
	}
	if f.ttsSampleRate() != 24000 || !f.readAnswers() || f.languageHint() != "" {
		t.Fatalf("unexpected defaults: rate=%d read=%v lang=%q", f.ttsSampleRate(), f.readAnswers(), f.languageHint())
	}
	if f.vadSilence() != 700*time.Millisecond || f.liveWindow() != 15*time.Second {
		t.Fatalf("unexpected vad defaults: %v %v", f.vadSilence(), f.liveWindow())
	}

	custom := parseForm(json.RawMessage(`{
		"stt_model": "Systran/faster-whisper-large-v3",
		"tts_model": "kokoro",
		"tts_voice": "af_heart",
		"tts_sample_rate": 16000,
		"read_answers": false,
		"advanced": {"language": "zh", "vad_silence_ms": 500, "live_window_s": 10}
	}`))
	if custom.sttModel() != "Systran/faster-whisper-large-v3" || custom.ttsModel() != "kokoro" || custom.ttsVoice() != "af_heart" {
		t.Fatalf("unexpected custom values: %+v", custom)
	}
	if custom.ttsSampleRate() != 16000 || custom.readAnswers() || custom.languageHint() != "zh" {
		t.Fatalf("unexpected custom values: rate=%d read=%v lang=%q", custom.ttsSampleRate(), custom.readAnswers(), custom.languageHint())
	}
	if custom.vadSilence() != 500*time.Millisecond || custom.liveWindow() != 10*time.Second {
		t.Fatalf("unexpected custom vad: %v %v", custom.vadSilence(), custom.liveWindow())
	}

	outOfRange := parseForm(json.RawMessage(`{"tts_sample_rate": 100, "advanced": {"vad_silence_ms": 50, "live_window_s": 500}}`))
	if outOfRange.ttsSampleRate() != 24000 || outOfRange.vadSilence() != 700*time.Millisecond || outOfRange.liveWindow() != 15*time.Second {
		t.Fatalf("out-of-range values did not fall back to defaults: rate=%d vad=%v win=%v",
			outOfRange.ttsSampleRate(), outOfRange.vadSilence(), outOfRange.liveWindow())
	}
}

func TestMessageCatalogsParity(t *testing.T) {
	en := messages["en"]
	if len(en) == 0 {
		t.Fatal("en message catalog is empty")
	}
	for _, lang := range []string{"zh-Hans", "ja"} {
		cat := messages[lang]
		for k := range en {
			if cat[k] == "" {
				t.Errorf("messages[%s] missing key %q", lang, k)
			}
		}
		for k := range cat {
			if en[k] == "" {
				t.Errorf("messages[%s] has extra key %q", lang, k)
			}
		}
	}
}

func TestRoleHeaderGuard(t *testing.T) {
	pl := newPlugin(settingsForm{}, "", "en", nil)
	h := pl.Handler()

	for _, tc := range []struct {
		name   string
		header map[string][]string
		want   int
	}{
		{"manager without role", nil, http.StatusOK},
		{"full device", map[string][]string{"X-Persona-Role": {"full"}}, http.StatusOK},
		{"answer-only device", map[string][]string{"X-Persona-Role": {"answer"}}, http.StatusForbidden},
		{"duplicate mixed role", map[string][]string{"X-Persona-Role": {"full", "answer"}}, http.StatusForbidden},
		{"non-canonical denied role", map[string][]string{"x-persona-role": {"answer"}}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/transcription/openai/info", nil)
			for k, vals := range tc.header {
				req.Header[k] = vals
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d, want %d (body=%s)", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}
