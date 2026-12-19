package voice

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestDerivePipelineURLs(t *testing.T) {
	chatCases := []struct {
		raw        string
		wantChat   string
		wantModels string
		wantOK     bool
	}{
		{"http://127.0.0.1:11434", "http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/models", true},
		{"http://127.0.0.1:11434/", "http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/models", true},
		{"http://127.0.0.1:11434/v1", "http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/models", true},
		{"http://127.0.0.1:11434/v1/", "http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/models", true},
		{"http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/chat/completions", "http://127.0.0.1:11434/v1/models", true},
		{"https://api.example.com/openai/v1", "https://api.example.com/openai/v1/chat/completions", "https://api.example.com/openai/v1/models", true},
		{"https://api.example.com/chat/completions", "https://api.example.com/chat/completions", "https://api.example.com/models", true},
		{"HTTPS://[::1]:8000/v1", "https://[::1]:8000/v1/chat/completions", "https://[::1]:8000/v1/models", true},
		{"", "", "", false},
		{"wss://api.example.com/v1/live", "", "", false},
		{"https://user:pass@api.example.com/v1", "", "", false},
		{"https://api.example.com/v1?k=1", "", "", false},
		{"https://api.example.com/v1#frag", "", "", false},
	}
	for _, tc := range chatCases {
		gotChat, gotModels, ok := DerivePipelineChatURL(tc.raw)
		if ok != tc.wantOK || gotChat != tc.wantChat || gotModels != tc.wantModels {
			t.Errorf("DerivePipelineChatURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, gotChat, gotModels, ok, tc.wantChat, tc.wantModels, tc.wantOK)
		}
	}

	sttCases := []struct {
		raw     string
		wantSTT string
		wantOK  bool
	}{
		{"http://127.0.0.1:8000", "http://127.0.0.1:8000/v1/audio/transcriptions", true},
		{"http://127.0.0.1:8000/v1", "http://127.0.0.1:8000/v1/audio/transcriptions", true},
		{"http://127.0.0.1:8000/v1/", "http://127.0.0.1:8000/v1/audio/transcriptions", true},
		{"http://127.0.0.1:8000/v1/audio/transcriptions", "http://127.0.0.1:8000/v1/audio/transcriptions", true},
		{"https://stt.example.com/whisper", "https://stt.example.com/whisper/v1/audio/transcriptions", true},
		{"https://stt.example.com/audio/transcriptions", "https://stt.example.com/audio/transcriptions", true},
		{"ws://127.0.0.1:8000", "", false},
		{"http://user:pass@127.0.0.1:8000", "", false},
		{"http://127.0.0.1:8000?a=1", "", false},
	}
	for _, tc := range sttCases {
		got, ok := DeriveSTTURL(tc.raw)
		if ok != tc.wantOK || got != tc.wantSTT {
			t.Errorf("DeriveSTTURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.wantSTT, tc.wantOK)
		}
	}
}

func TestMergePipelineAndKeylessLocalConfig(t *testing.T) {
	// Keyless pipeline with valid chat URL + STT + TTS activates cleanly.
	cfg, err := Merge(Sources{
		Form: json.RawMessage(`{
			"dialect": "pipeline",
			"url": "http://127.0.0.1:11434/v1",
			"default_model": "qwen2.5:7b",
			"stt_url": "http://127.0.0.1:8000/v1",
			"stt_model": "Systran/faster-whisper-small",
			"tts_url": "http://127.0.0.1:8880"
		}`),
		STTKey: "sk-stt",
		TTSKey: "sk-tts",
	})
	if err != nil {
		t.Fatalf("Merge keyless pipeline: %v", err)
	}
	if cfg.Setup != "" || len(cfg.Warnings) != 0 || len(cfg.Providers) != 1 {
		t.Fatalf("Merge keyless pipeline = %+v", cfg)
	}
	p := cfg.Providers[0]
	if p.ID != FormProvider || p.Dialect != DialectPipeline ||
		p.URL != "http://127.0.0.1:11434/v1/chat/completions" ||
		p.Key != "" ||
		p.STTURL != "http://127.0.0.1:8000/v1/audio/transcriptions" ||
		p.STTModel != "Systran/faster-whisper-small" ||
		p.STTKey != "sk-stt" {
		t.Fatalf("pipeline provider = %+v", p)
	}

	// Keyless loopback and private ws:// endpoints activate without a key.
	privateLAN1 := netip.AddrFrom4([4]byte{192, 168, 1, 20}).String()
	privateLAN2 := netip.AddrFrom4([4]byte{10, 0, 0, 5}).String()
	for _, rawURL := range []string{
		"ws://127.0.0.1:8080/v1/live",
		"ws://localhost:8080/v1/live",
		"ws://[::1]:8080/v1/live",
		"ws://" + privateLAN1 + ":8080/v1/live",
		"ws://" + privateLAN2 + ":8080/v1/live",
		"ws://voice.local:8080/v1/live",
	} {
		c, err := Merge(Sources{Form: json.RawMessage(`{"url":"` + rawURL + `"}`)})
		if err != nil || c.Setup != "" || len(c.Providers) != 1 || c.Providers[0].Key != "" {
			t.Errorf("keyless local %s: cfg=%+v err=%v", rawURL, c, err)
		}
	}

	// Public ws:// or wss:// without a key still requires a key.
	for _, rawURL := range []string{
		"wss://live.example.com/v1/live",
		"ws://live.example.com/v1/live",
	} {
		c, err := Merge(Sources{Form: json.RawMessage(`{"url":"` + rawURL + `"}`)})
		if err != nil || len(c.Providers) != 0 || c.Setup != SetupKey {
			t.Errorf("remote keyless %s: cfg=%+v err=%v", rawURL, c, err)
		}
	}

	// Pipeline requirements: missing STT and/or TTS report clear setup states when alone,
	// and warnings when hub.json already supplies a provider.
	missingCases := []struct {
		name      string
		form      string
		wantSetup string
		wantWarn  []string
	}{
		{
			name:      "missing stt and tts",
			form:      `{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1"}`,
			wantSetup: SetupPipelineSTTAndTTS,
		},
		{
			name:      "missing stt only",
			form:      `{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1","tts_url":"http://127.0.0.1:8880"}`,
			wantSetup: SetupPipelineSTT,
		},
		{
			name:      "missing tts only",
			form:      `{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1","stt_url":"http://127.0.0.1:8000/v1"}`,
			wantSetup: SetupPipelineTTS,
		},
		{
			name:      "missing url only",
			form:      `{"dialect":"pipeline","stt_url":"http://127.0.0.1:8000/v1","tts_url":"http://127.0.0.1:8880"}`,
			wantSetup: SetupURL,
		},
		{
			name:      "bad stt_url disables stt with warning",
			form:      `{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1","stt_url":"ftp://bad","tts_url":"http://127.0.0.1:8880"}`,
			wantSetup: SetupPipelineSTT,
			wantWarn:  []string{WarnSTTURL},
		},
	}
	for _, tc := range missingCases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Merge(Sources{Form: json.RawMessage(tc.form)})
			if err != nil || len(c.Providers) != 0 || c.Setup != tc.wantSetup || !slices.Equal(c.Warnings, tc.wantWarn) {
				t.Fatalf("got cfg={providers:%d setup:%q warnings:%v} err=%v, want setup=%q warn=%v",
					len(c.Providers), c.Setup, c.Warnings, err, tc.wantSetup, tc.wantWarn)
			}
		})
	}

	// With hub.json upstream present, incomplete pipeline emits warnings without blocking hub.json.
	withHub, err := Merge(Sources{
		HubJSON: json.RawMessage(`{"providers":[{"id":"rt","url":"wss://rt.example.com/v1/live"}]}`),
		Form:    json.RawMessage(`{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1"}`),
	})
	if err != nil || withHub.Setup != "" || len(withHub.Providers) != 1 ||
		!slices.Equal(withHub.Warnings, []string{WarnPipelineNoSTT, WarnPipelineNoTTS}) {
		t.Fatalf("with hub.json: cfg=%+v err=%v", withHub, err)
	}

	// Bad stt_model warns and falls back to DefaultSTTModel.
	badModel, err := Merge(Sources{
		Form: json.RawMessage(`{"dialect":"pipeline","url":"http://127.0.0.1:11434/v1","stt_url":"http://127.0.0.1:8000","stt_model":"has space","tts_url":"http://127.0.0.1:8880"}`),
	})
	if err != nil || len(badModel.Providers) != 1 || badModel.Providers[0].STTModel != DefaultSTTModel ||
		!slices.Equal(badModel.Warnings, []string{WarnSTTModel}) {
		t.Fatalf("bad stt_model: cfg=%+v err=%v", badModel, err)
	}

	// Wrong scheme for pipeline dialect is refused.
	if _, err := Merge(Sources{
		Form: json.RawMessage(`{"dialect":"pipeline","url":"wss://live.example.com/v1/live","stt_url":"http://127.0.0.1:8000","tts_url":"http://127.0.0.1:8880"}`),
	}); err == nil {
		t.Fatal("pipeline dialect with wss:// URL should fail validation")
	}
}

// mockTTSPCMServer returns an httptest.Server serving /v1/audio/voices and /v1/audio/speech with synthetic 24 kHz PCM16LE audio.
func mockTTSPCMServer(t *testing.T, framesPerCall int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/audio/voices", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"voices":[{"id":"af_heart","name":"Heart"}],"default":"af_heart"}`)
	})
	mux.HandleFunc("POST /v1/audio/speech", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "audio/pcm")
		w.Header().Set("X-Audio-Sample-Rate", "24000")
		w.WriteHeader(http.StatusOK)
		// 20 ms at 24 kHz = 480 samples = 960 bytes per frame.
		chunk := pcmTone(480, 2000)
		flusher, _ := w.(http.Flusher)
		for range framesPerCall {
			if r.Context().Err() != nil {
				return
			}
			_, _ = w.Write(chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func writeSSEData(w http.ResponseWriter, flusher http.Flusher, payload any) {
	b, _ := json.Marshal(payload)
	_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
	if flusher != nil {
		flusher.Flush()
	}
}

// TestPipelineEndToEndSpeechToTTS feeds voiced PCM + trailing silence into a pipeline call and verifies:
// VAD utterance segmentation -> WAV multipart POST to STT -> SSE streaming Chat Completions -> ttsBridge 20 ms PCM16LE output.
func TestPipelineEndToEndSpeechToTTS(t *testing.T) {
	hub := agentHub(t)
	ttsSrv := mockTTSPCMServer(t, 12)

	type sttCapture struct {
		auth           string
		model          string
		responseFormat string
		wav            []byte
	}
	sttCh := make(chan sttCapture, 4)
	sttSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/audio/transcriptions" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		wav, _ := io.ReadAll(f)
		_ = f.Close()
		sttCh <- sttCapture{
			auth:           r.Header.Get("Authorization"),
			model:          r.FormValue("model"),
			responseFormat: r.FormValue("response_format"),
			wav:            wav,
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"Hello local pipeline"}`)
	}))
	t.Cleanup(sttSrv.Close)

	type chatCapture struct {
		auth string
		req  pipelineChatRequest
	}
	chatCh := make(chan chatCapture, 4)
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req pipelineChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		chatCh <- chatCapture{auth: r.Header.Get("Authorization"), req: req}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "Hi there! "}}},
		})
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": "Pipeline voice works."}}},
		})
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(chatSrv.Close)

	cfg, err := Merge(Sources{
		Form: json.RawMessage(fmt.Sprintf(`{
			"dialect": "pipeline",
			"url": %q,
			"default_model": "qwen2.5:7b",
			"stt_url": %q,
			"stt_model": "faster-whisper",
			"tts_url": %q,
			"tts_default_voice": "af_heart"
		}`, chatSrv.URL+"/v1", sttSrv.URL+"/v1", ttsSrv.URL)),
		Key:    "sk-llm",
		STTKey: "sk-stt",
	})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	pl := testPlugin(t, cfg, hub.server(t))
	a := dialApp(t, pl, boundStart("a1", map[string]any{"voice": "af_heart"}))

	ready := a.until(ofType("ready"))
	if ready["streaming_tts"] != true || ready["input_rate"] != float64(16000) || ready["output_rate"] != float64(24000) {
		t.Fatalf("ready = %v", ready)
	}

	// Feed 400 ms voiced 16 kHz PCM (20 frames * 320 samples) + 760 ms silence (38 frames).
	voiced := pcmTone(320, 3000)
	silent := make([]byte, 640)
	for range 20 {
		if err := a.c.Write(context.Background(), websocket.MessageBinary, voiced); err != nil {
			t.Fatalf("write voiced: %v", err)
		}
	}
	for range 38 {
		if err := a.c.Write(context.Background(), websocket.MessageBinary, silent); err != nil {
			t.Fatalf("write silence: %v", err)
		}
	}

	// Verify STT received a valid 16 kHz mono WAV upload with the STT secret.
	select {
	case got := <-sttCh:
		if got.auth != "Bearer sk-stt" || got.model != "faster-whisper" || got.responseFormat != "json" {
			t.Fatalf("stt request = auth:%q model:%q fmt:%q", got.auth, got.model, got.responseFormat)
		}
		if len(got.wav) <= 44 || string(got.wav[0:4]) != "RIFF" || string(got.wav[8:12]) != "WAVE" {
			t.Fatalf("stt did not receive valid WAV header (len=%d)", len(got.wav))
		}
		if sr := binary.LittleEndian.Uint32(got.wav[24:28]); sr != 16000 {
			t.Fatalf("WAV sample rate = %d, want 16000", sr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for STT request")
	}

	// Verify Chat Completions received streamed request with system instructions, user text, and OpenAI tools.
	select {
	case got := <-chatCh:
		if got.auth != "Bearer sk-llm" || !got.req.Stream || got.req.Model != "qwen2.5:7b" {
			t.Fatalf("chat request = auth:%q stream:%v model:%q", got.auth, got.req.Stream, got.req.Model)
		}
		if len(got.req.Messages) < 2 || got.req.Messages[0].Role != "system" ||
			got.req.Messages[len(got.req.Messages)-1].Role != "user" ||
			got.req.Messages[len(got.req.Messages)-1].Content != "Hello local pipeline" {
			t.Fatalf("chat messages = %+v", got.req.Messages)
		}
		if len(got.req.Tools) == 0 || got.req.Tools[0].Type != "function" || got.req.Tools[0].Function.Name == "" {
			t.Fatalf("chat tools = %+v", got.req.Tools)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for chat request")
	}

	// Verify app receives user caption, reply start, assistant caption, reply end, and 20 ms TTS PCM frames.
	var (
		sawUser, sawAsst, sawStart, sawEnd bool
		pcmFrames                          int
	)
	deadline := time.After(10 * time.Second)
	for !(sawUser && sawAsst && sawStart && sawEnd && pcmFrames > 0) {
		select {
		case f, ok := <-a.frames:
			if !ok {
				t.Fatalf("app closed early: user=%v asst=%v start=%v end=%v pcm=%d", sawUser, sawAsst, sawStart, sawEnd, pcmFrames)
			}
			switch f["type"] {
			case "transcript":
				if f["role"] == "user" && f["final"] == true && f["text"] == "Hello local pipeline" {
					sawUser = true
				}
				if f["role"] == "assistant" && f["final"] == true && f["text"] == "Hi there! Pipeline voice works." {
					sawAsst = true
				}
			case "reply":
				switch f["state"] {
				case "start":
					sawStart = true
				case "end":
					sawEnd = true
				}
			}
		case pcm := <-a.audio:
			if len(pcm) != 960 {
				t.Fatalf("TTS PCM frame len = %d, want 960 (20 ms @ 24 kHz)", len(pcm))
			}
			pcmFrames++
		case <-deadline:
			t.Fatalf("timed out: user=%v asst=%v start=%v end=%v pcm=%d", sawUser, sawAsst, sawStart, sawEnd, pcmFrames)
		}
	}
}

// TestPipelineToolCallRoundTrip verifies streaming tool_calls from Chat Completions run Persona's hub tool,
// inject the role:"tool" result back into message history, and stream the follow-up answer through TTS.
func TestPipelineToolCallRoundTrip(t *testing.T) {
	hub := agentHub(t)
	ttsSrv := mockTTSPCMServer(t, 8)
	sttSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":""}`)
	}))
	t.Cleanup(sttSrv.Close)

	var (
		mu       sync.Mutex
		requests []pipelineChatRequest
	)
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req pipelineChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		requests = append(requests, req)
		turn := len(requests)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		if turn == 1 {
			// Emit streaming tool call for list_agents split across chunks.
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"role": "assistant",
						"tool_calls": []any{map[string]any{
							"index": 0,
							"id":    "call_agents_1",
							"type":  "function",
							"function": map[string]any{
								"name":      "list_agents",
								"arguments": "{",
							},
						}},
					},
				}},
			})
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{
					"index": 0,
					"delta": map[string]any{
						"tool_calls": []any{map[string]any{
							"index": 0,
							"function": map[string]any{
								"arguments": "}",
							},
						}},
					},
				}},
			})
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "tool_calls"}},
			})
		} else {
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "One Claude session is idle."}}},
			})
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
			})
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(chatSrv.Close)

	cfg, err := Merge(Sources{
		Form: json.RawMessage(fmt.Sprintf(`{
			"dialect": "pipeline",
			"url": %q,
			"default_model": "gpt-4o-mini",
			"stt_url": %q,
			"tts_url": %q,
			"tts_default_voice": "af_heart"
		}`, chatSrv.URL+"/v1", sttSrv.URL+"/v1", ttsSrv.URL)),
	})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	pl := testPlugin(t, cfg, hub.server(t))
	a := dialApp(t, pl, boundStart("a1", map[string]any{"voice": "af_heart"}))
	a.until(ofType("ready"))

	a.send(map[string]any{"type": "text", "text": "Which agents are running?"})

	// Wait for the final spoken follow-up answer and TTS PCM output.
	var sawFinal, sawReplyEnd, sawAudio bool
	deadline := time.After(10 * time.Second)
	for !(sawFinal && sawReplyEnd && sawAudio) {
		select {
		case f, ok := <-a.frames:
			if !ok {
				t.Fatalf("app closed early: final=%v end=%v audio=%v", sawFinal, sawReplyEnd, sawAudio)
			}
			if f["type"] == "transcript" && f["role"] == "assistant" && f["final"] == true && f["text"] == "One Claude session is idle." {
				sawFinal = true
			}
			if f["type"] == "reply" && f["state"] == "end" {
				sawReplyEnd = true
			}
		case <-a.audio:
			sawAudio = true
		case <-deadline:
			t.Fatalf("timed out: final=%v end=%v audio=%v", sawFinal, sawReplyEnd, sawAudio)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("expected 2 chat requests (tool call + follow-up), got %d", len(requests))
	}
	// Verify second request contains assistant tool_call followed by matching role:"tool" result.
	msgs := requests[1].Messages
	var foundAsstTool, foundToolResp bool
	for i, m := range msgs {
		if m.Role == "assistant" && len(m.ToolCalls) == 1 && m.ToolCalls[0].ID == "call_agents_1" && m.ToolCalls[0].Function.Name == "list_agents" {
			foundAsstTool = true
			if i+1 < len(msgs) && msgs[i+1].Role == "tool" && msgs[i+1].ToolCallID == "call_agents_1" && strings.Contains(msgs[i+1].Content, "m/a1") {
				foundToolResp = true
			}
		}
	}
	if !foundAsstTool || !foundToolResp {
		t.Fatalf("second chat request missing assistant tool_call + tool result: %+v", msgs)
	}
}

// TestPipelineBargeInCancelsLLMAndTTS verifies that incoming user speech during an in-flight Chat Completions
// stream cancels the HTTP stream, interrupts TTS with a clear frame, and processes the new utterance cleanly.
func TestPipelineBargeInCancelsLLMAndTTS(t *testing.T) {
	setVar(t, &ttsEchoSettle, 0)
	hub := agentHub(t)
	ttsSrv := mockTTSPCMServer(t, 30)

	sttSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"text":"Stop and switch topic"}`)
	}))
	t.Cleanup(sttSrv.Close)

	firstChunkSent := make(chan struct{})
	firstCancelled := make(chan struct{})
	var turnCount atomic.Int32
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		turn := turnCount.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)

		if turn == 1 {
			// Emit an opening sentence so TTS begins playing, then stall until cancelled by barge-in.
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"role":    "assistant",
					"content": "First sentence of a very long reply that keeps streaming slowly. ",
				}}},
			})
			close(firstChunkSent)
			<-r.Context().Done()
			close(firstCancelled)
			return
		}
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
				"role":    "assistant",
				"content": "Switched to the new topic.",
			}}},
		})
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(chatSrv.Close)

	cfg, err := Merge(Sources{
		Form: json.RawMessage(fmt.Sprintf(`{
			"dialect": "pipeline",
			"url": %q,
			"default_model": "local-llm",
			"stt_url": %q,
			"tts_url": %q,
			"tts_default_voice": "af_heart"
		}`, chatSrv.URL+"/v1", sttSrv.URL+"/v1", ttsSrv.URL)),
	})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	pl := testPlugin(t, cfg, hub.server(t))
	a := dialApp(t, pl, boundStart("a1", map[string]any{"voice": "af_heart"}))
	a.until(ofType("ready"))

	// Trigger turn 1 via typed text and wait until first chunk & TTS audio arrive while turn 1 is still streaming.
	a.send(map[string]any{"type": "text", "text": "Tell me a long story"})
	select {
	case <-firstChunkSent:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for first SSE chunk")
	}
	select {
	case <-a.audio:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for initial TTS audio frame")
	}

	// User barges in: 400 ms voiced 16 kHz PCM + 760 ms silence.
	voiced := pcmTone(320, 3000)
	silent := make([]byte, 640)
	for range 20 {
		if err := a.c.Write(context.Background(), websocket.MessageBinary, voiced); err != nil {
			t.Fatalf("write barge-in voiced: %v", err)
		}
	}
	for range 38 {
		if err := a.c.Write(context.Background(), websocket.MessageBinary, silent); err != nil {
			t.Fatalf("write barge-in silence: %v", err)
		}
	}

	// Verify in-flight Chat Completions HTTP request was cancelled promptly.
	select {
	case <-firstCancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("in-flight Chat Completions stream was not cancelled on barge-in")
	}

	// Verify clear frame and the new reply arrive cleanly.
	var sawClear, sawSecondReply bool
	deadline := time.After(10 * time.Second)
	for !(sawClear && sawSecondReply) {
		select {
		case f, ok := <-a.frames:
			if !ok {
				t.Fatalf("app closed early: clear=%v second=%v", sawClear, sawSecondReply)
			}
			if f["type"] == "clear" {
				sawClear = true
			}
			if f["type"] == "transcript" && f["role"] == "assistant" && f["final"] == true && f["text"] == "Switched to the new topic." {
				sawSecondReply = true
			}
		case <-a.audio:
		case <-deadline:
			t.Fatalf("timed out waiting for barge-in recovery: clear=%v second=%v", sawClear, sawSecondReply)
		}
	}
}

// TestPipelineInstructionsQuietContextAndToolFallback verifies instructionsUpdater, quietContextWire,
// silent tool replies (final:false), pending-tool settlement on user interruption, and HTTP 400 tools fallback.
func TestPipelineInstructionsQuietContextAndToolFallback(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []pipelineChatRequest
	)
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req pipelineChatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		requests = append(requests, req)
		callNo := len(requests)
		mu.Unlock()

		// First call: reject tools with HTTP 400 to exercise automatic tools-free retry.
		if callNo == 1 && len(req.Tools) > 0 {
			http.Error(w, `{"error":{"message":"model does not support tools"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "content": "Acknowledged."}}},
		})
		writeSSEData(w, flusher, map[string]any{
			"choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(chatSrv.Close)

	p := &Provider{
		ID:      "pipe",
		Dialect: DialectPipeline,
		URL:     chatSrv.URL + "/v1",
		STTURL:  chatSrv.URL + "/v1/audio/transcriptions",
	}
	w := pipelineWire{}
	up, err := newPipelineLink(context.Background(), p, "ollama-lite")
	if err != nil {
		t.Fatalf("newPipelineLink: %v", err)
	}
	defer up.CloseNow()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start with tools and initial instructions.
	if err := writeJSON(ctx, up, w.start(session{
		Model:        "ollama-lite",
		Instructions: "initial instructions",
		InputRate:    16000,
		Tools:        []toolDecl{{Type: "function", Name: "list_agents", Description: "List agents"}},
		TextOnly:     true,
	})); err != nil {
		t.Fatal(err)
	}
	_, raw, err := up.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if evs := w.decode(raw); len(evs) != 1 || evs[0].kind != evStarted {
		t.Fatalf("start events = %+v", evs)
	}

	// Update instructions and append quiet context: neither should trigger an HTTP request.
	if err := writeJSON(ctx, up, w.newInstructions("updated instructions")); err != nil {
		t.Fatal(err)
	}
	for _, f := range w.quietContext("Shared slide deck: Roadmap.pdf") {
		if err := writeJSON(ctx, up, f); err != nil {
			t.Fatal(err)
		}
	}

	// Trigger a turn: first attempt sends tools, gets 400, retries without tools and succeeds.
	if err := writeJSON(ctx, up, w.text("Summarize the deck")); err != nil {
		t.Fatal(err)
	}
	var gotText string
	for {
		_, b, err := up.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		done := false
		for _, e := range w.decode(b) {
			if e.kind == evAssistant {
				gotText += e.text
			}
			if e.kind == evTurnEnd {
				done = true
			}
		}
		if done {
			break
		}
	}
	if gotText != "Acknowledged." {
		t.Fatalf("gotText = %q, want Acknowledged.", gotText)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("expected 2 requests (400 with tools + retry without tools), got %d", len(requests))
	}
	if len(requests[0].Tools) != 1 || len(requests[1].Tools) != 0 {
		t.Fatalf("tools fallback mismatch: req0=%d req1=%d", len(requests[0].Tools), len(requests[1].Tools))
	}
	msgs := requests[1].Messages
	if len(msgs) != 3 ||
		msgs[0].Role != "system" || msgs[0].Content != "updated instructions" ||
		msgs[1].Role != "user" || msgs[1].Content != "Shared slide deck: Roadmap.pdf" ||
		msgs[2].Role != "user" || msgs[2].Content != "Summarize the deck" {
		t.Fatalf("messages = %+v", msgs)
	}
}

// TestPipelinePendingToolSettlement verifies that when a user speaks before an async tool call (such as
// delegate_task) finishes, pipelineLink inserts a synthetic tool response so the OpenAI Chat Completions
// message sequence remains valid, and delivers the eventual late result as a follow-up user turn.
func TestPipelinePendingToolSettlement(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []pipelineChatRequest
	)
	chatSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.NotFound(w, r)
			return
		}
		var req pipelineChatRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		requests = append(requests, req)
		turn := len(requests)
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		switch turn {
		case 1:
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"role":    "assistant",
					"content": "Handing that over now.",
					"tool_calls": []any{map[string]any{
						"index":    0,
						"id":       "call_async_1",
						"type":     "function",
						"function": map[string]any{"name": "delegate_task", "arguments": `{"task":"run tests"}`},
					}},
				}}},
			})
		case 2:
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"role":    "assistant",
					"content": "It is noon.",
				}}},
			})
		default:
			writeSSEData(w, flusher, map[string]any{
				"choices": []any{map[string]any{"index": 0, "delta": map[string]any{
					"role":    "assistant",
					"content": "All tests passed.",
				}}},
			})
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	t.Cleanup(chatSrv.Close)

	p := &Provider{ID: "pipe", Dialect: DialectPipeline, URL: chatSrv.URL + "/v1", STTURL: chatSrv.URL + "/v1/audio/transcriptions"}
	w := pipelineWire{}
	up, err := newPipelineLink(context.Background(), p, "local-llm")
	if err != nil {
		t.Fatal(err)
	}
	defer up.CloseNow()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	drainTurn := func() (text string, toolCalls []event) {
		t.Helper()
		for {
			_, raw, err := up.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range w.decode(raw) {
				switch e.kind {
				case evAssistant:
					text += e.text
				case evToolCall:
					toolCalls = append(toolCalls, e)
				case evTurnEnd:
					return text, toolCalls
				}
			}
		}
	}

	if err := writeJSON(ctx, up, w.start(session{Model: "local-llm", Instructions: "sys", InputRate: 16000, TextOnly: true})); err != nil {
		t.Fatal(err)
	}
	if _, _, err := up.Read(ctx); err != nil { // pipeline.started
		t.Fatal(err)
	}

	// Turn 1: emits async tool call call_async_1 (still pending).
	if err := writeJSON(ctx, up, w.text("Run the test suite")); err != nil {
		t.Fatal(err)
	}
	_, calls := drainTurn()
	if len(calls) != 1 || calls[0].callID != "call_async_1" {
		t.Fatalf("turn 1 tool calls = %+v", calls)
	}

	// Turn 2: user asks a quick question BEFORE call_async_1 finishes.
	if err := writeJSON(ctx, up, w.text("What time is it?")); err != nil {
		t.Fatal(err)
	}
	got2, _ := drainTurn()
	if got2 != "It is noon." {
		t.Fatalf("turn 2 = %q", got2)
	}

	// Turn 3: late result for call_async_1 arrives and triggers a follow-up spoken summary.
	for _, f := range w.reply("call_async_1", "Tests finished: 42 passed", true, "") {
		if err := writeJSON(ctx, up, f); err != nil {
			t.Fatal(err)
		}
	}
	got3, _ := drainTurn()
	if got3 != "All tests passed." {
		t.Fatalf("turn 3 = %q", got3)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(requests))
	}
	// Verify turn 2 placed a tool message right after assistant(tool_calls) before the new user message.
	msgs2 := requests[1].Messages
	var settledOK bool
	for i := range msgs2 {
		if msgs2[i].Role == "assistant" && len(msgs2[i].ToolCalls) == 1 &&
			i+2 < len(msgs2) &&
			msgs2[i+1].Role == "tool" && msgs2[i+1].ToolCallID == "call_async_1" &&
			msgs2[i+2].Role == "user" && msgs2[i+2].Content == "What time is it?" {
			settledOK = true
		}
	}
	if !settledOK {
		t.Fatalf("turn 2 did not settle pending tool call before user message: %+v", msgs2)
	}
}
