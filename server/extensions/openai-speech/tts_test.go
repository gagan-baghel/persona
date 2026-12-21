package openaispeech

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestSpeechInfoAndSpeak(t *testing.T) {
	var (
		gotAuth string
		gotReq  ttsRequestBody
	)
	pcmPayload := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/speech" {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "audio/pcm")
		// Split across an odd-byte boundary to verify sample alignment.
		_, _ = w.Write(pcmPayload[:3])
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		_, _ = w.Write(pcmPayload[3:])
	}))
	defer srv.Close()

	// Configured via stt_url alone: tts_url derives sibling /v1/audio/speech.
	pl := newPlugin(settingsForm{STTURL: srv.URL + "/v1", TTSModel: "kokoro", TTSVoice: "af_heart", TTSSampleRate: 24000}, "", "en", nil)
	h := pl.Handler()

	// GET /speech/openai/info -> ready, rate 24000.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/speech/openai/info", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("info status=%d body=%s", rec.Code, rec.Body.String())
	}
	var info wire.SpeechInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Protocol != 1 || info.Rate != 24000 || info.Setup != "" {
		t.Fatalf("unexpected info: %+v", info)
	}

	// POST /speech/openai/speak (keyless, with speed).
	body := `{"text":"Hello from Persona","speed":1.25}`
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/speech/openai/speak", bytes.NewBufferString(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("speak status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "audio/pcm" || rec.Header().Get(headerAudioRate) != "24000" {
		t.Fatalf("unexpected headers: %+v", rec.Header())
	}
	if !bytes.Equal(rec.Body.Bytes(), pcmPayload) {
		t.Fatalf("pcm=%x, want %x", rec.Body.Bytes(), pcmPayload)
	}
	if gotAuth != "" {
		t.Fatalf("expected keyless request, got Authorization %q", gotAuth)
	}
	if gotReq.Model != "kokoro" || gotReq.Voice != "af_heart" || gotReq.Input != "Hello from Persona" || gotReq.ResponseFormat != "pcm" || gotReq.Speed == nil || *gotReq.Speed != 1.25 {
		t.Fatalf("unexpected upstream request: %+v", gotReq)
	}
}

func TestSpeakStripsWAVHeaderIfServerReturnsWAV(t *testing.T) {
	rawPCM := make([]byte, 64)
	for i := range rawPCM {
		rawPCM[i] = byte(i + 1)
	}
	wav := encodeWAV(rawPCM)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wav)
	}))
	defer srv.Close()

	pl := newPlugin(settingsForm{TTSURL: srv.URL + "/v1/audio/speech"}, "secret-k", "en", nil)
	rec := httptest.NewRecorder()
	pl.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/speech/openai/speak", bytes.NewBufferString(`{"text":"Hi"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(headerAudioRate) != "16000" {
		t.Fatalf("rate header=%q, want 16000 from WAV header", rec.Header().Get(headerAudioRate))
	}
	if !bytes.Equal(rec.Body.Bytes(), rawPCM) {
		t.Fatalf("stripped pcm mismatch: len=%d, want %d", rec.Body.Len(), len(rawPCM))
	}
}

func TestSpeechSetupAndErrors(t *testing.T) {
	// Unconfigured URL -> info.setup == "url", speak -> 503 no_upstream.
	pl := newPlugin(settingsForm{}, "", "en", nil)
	rec := httptest.NewRecorder()
	pl.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/speech/openai/info", nil))
	var info wire.SpeechInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Setup != setupURL {
		t.Fatalf("info.Setup=%q, want %q", info.Setup, setupURL)
	}
	rec = httptest.NewRecorder()
	pl.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/speech/openai/speak", bytes.NewBufferString(`{"text":"Hi"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured speak status=%d, want 503", rec.Code)
	}

	// ReadAnswers off -> info.setup == "off", speak -> 503 off.
	off := false
	plOff := newPlugin(settingsForm{TTSURL: "http://127.0.0.1:8000/v1", ReadAnswers: &off}, "", "en", nil)
	rec = httptest.NewRecorder()
	plOff.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/speech/openai/info", nil))
	info = wire.SpeechInfo{}
	_ = json.Unmarshal(rec.Body.Bytes(), &info)
	if info.Setup != setupOff {
		t.Fatalf("off info.Setup=%q, want %q", info.Setup, setupOff)
	}
	rec = httptest.NewRecorder()
	plOff.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/speech/openai/speak", bytes.NewBufferString(`{"text":"Hi"}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("off speak status=%d, want 503", rec.Code)
	}

	// Upstream 401 -> 502 upstream_forbidden; 429 -> 503 upstream_unavailable.
	for _, tc := range []struct {
		upStatus   int
		wantStatus int
		wantCode   string
	}{
		{http.StatusUnauthorized, http.StatusBadGateway, "upstream_forbidden"},
		{http.StatusTooManyRequests, http.StatusServiceUnavailable, "upstream_unavailable"},
		{http.StatusInternalServerError, http.StatusBadGateway, "upstream_failed"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.upStatus)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream problem"}}`))
		}))
		p := newPlugin(settingsForm{TTSURL: srv.URL + "/v1"}, "bad-key", "en", nil)
		rec := httptest.NewRecorder()
		p.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/speech/openai/speak", bytes.NewBufferString(`{"text":"Hello"}`)))
		srv.Close()
		var errBody map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &errBody)
		if rec.Code != tc.wantStatus || errBody["code"] != tc.wantCode {
			t.Errorf("upstream %d -> (%d, %q), want (%d, %q)", tc.upStatus, rec.Code, errBody["code"], tc.wantStatus, tc.wantCode)
		}
	}
}
