package extmgr

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const openAISpeechID = "openai-speech"

func needsOpenAISpeechModule(t *testing.T) builtinext.StandardExtension {
	t.Helper()
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module == openAISpeechID {
			return program
		}
	}
	t.Skip("the openai-speech module is not in this build")
	return builtinext.StandardExtension{}
}

func TestNoOpenAISpeechWithoutItsModule(t *testing.T) {
	h := newTestManager(t)
	if _, ok := builtinext.LookupProgram(openAISpeechID); ok {
		h.SyncModules(moduleswitch.Off(openAISpeechID))
	}
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	if p := h.extensions.reg.Get(openAISpeechID); p != nil {
		t.Fatalf("unexpected registration when module off: %+v", p.Record)
	}
	if h.IsTranscriptionContribution(openAISpeechID + "/openai") {
		t.Fatal("transcription contribution exposed while module off")
	}
}

func TestOpenAISpeechManifestAndLocales(t *testing.T) {
	program := needsOpenAISpeechModule(t)
	m, err := extension.Parse(program.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != openAISpeechID {
		t.Fatalf("manifest ID=%q, want %q", m.ID, openAISpeechID)
	}
	if !m.SettingsCheck || !slices.Equal(m.Activation(), []string{extension.OnStartup}) {
		t.Fatalf("unexpected settings_check/activation: %+v", m)
	}
	if !slices.Equal(m.Permissions.Network, []string{"config:stt_url:http", "config:tts_url:http"}) {
		t.Fatalf("network permissions=%v", m.Permissions.Network)
	}
	if len(m.Permissions.Hub) != 0 || m.Permissions.FullHub() {
		t.Fatalf("hub permissions=%v full=%v, want none", m.Permissions.Hub, m.Permissions.FullHub())
	}
	if !m.Runtime.SpeaksRPC() || !m.Runtime.HTTP {
		t.Fatalf("runtime=%+v", m.Runtime)
	}
	if !slices.Equal(m.Items(transcriptionPoint), []string{"openai"}) ||
		!slices.Equal(m.Items("speech"), []string{"openai"}) ||
		!slices.Equal(m.Items("ui"), []string{"status"}) {
		t.Fatalf("contributes=%v", m.Contributions())
	}
	schema, err := extension.ParseSchema(m.Configuration)
	if err != nil {
		t.Fatal(err)
	}
	if schema == nil || len(schema.Fields) == 0 {
		t.Fatal("missing configuration schema")
	}
	if len(m.Secrets) != 1 || m.Secrets[0].Name != "key" || m.Secrets[0].Required || m.Secrets[0].Hint != extension.HintLast4 {
		t.Fatalf("unexpected secrets spec: %+v", m.Secrets)
	}
	for _, lang := range i18n.Langs {
		raw, ok := program.Locales[string(lang)]
		if !ok {
			t.Fatalf("missing locale %s", lang)
		}
		tr, err := extension.ParseTranslation(raw)
		if err != nil {
			t.Fatalf("parse locale %s: %v", lang, err)
		}
		if tr.Name == "" || tr.Description == "" || tr.UI["status"] == "" {
			t.Fatalf("incomplete locale %s: %+v", lang, tr)
		}
	}
}

func TestOpenAISpeechSetupAndSpeechRelay(t *testing.T) {
	needsOpenAISpeechModule(t)

	pcm := []byte{11, 22, 33, 44, 55, 66}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":""}`))
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/pcm")
			_, _ = w.Write(pcm)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	h.extensions.sandboxes.noDefault = true

	p := h.extensions.reg.SnapshotExact(openAISpeechID)
	if p == nil {
		t.Fatal("openai-speech not registered")
	}
	if p.Record.Enabled {
		t.Fatal("openai-speech must be off by default")
	}
	if p.SpeechProvider() != nil {
		t.Fatal("openai-speech must not set x-speech-provider")
	}
	if !p.SpeechAllowed() {
		t.Fatal("openai-speech should satisfy SpeechAllowed without x-speech-provider")
	}

	// Verify localized names in en, zh-Hans, ja.
	for lang, want := range map[i18n.Lang]string{
		i18n.En:     "OpenAI-Compatible Speech",
		i18n.ZhHans: "OpenAI 兼容语音",
		i18n.Ja:     "OpenAI 互換音声",
	} {
		names, _ := builtinListNames(t, h, lang)
		if names[openAISpeechID] != want {
			t.Errorf("%s name = %q, want %q", lang, names[openAISpeechID], want)
		}
	}

	// Enable extension, configure keyless local URL (triggers settings.check), and verify
	// transcription info and speech relay.
	ctx := t.Context()
	if err := h.extensions.reg.SetEnabled(ctx, openAISpeechID, true, "test"); err != nil {
		t.Fatal(err)
	}
	waitLong(t, "openai-speech running", func() bool {
		info, err := h.TranscriptionInfo(ctx, openAISpeechID+"/openai")
		return err == nil && info.Protocol == 1 && info.Setup == "url"
	})

	cfg, _ := json.Marshal(map[string]any{"stt_url": upstream.URL + "/v1"})
	if err := h.extensions.reg.SetConfig(ctx, openAISpeechID, cfg, "test"); err != nil {
		t.Fatalf("SetConfig keyless local URL failed: %v", err)
	}
	waitLong(t, "openai-speech ready after config", func() bool {
		info, err := h.TranscriptionInfo(ctx, openAISpeechID+"/openai")
		return err == nil && info.Protocol == 1 && info.Setup == ""
	})

	mux := h.routes()
	phone := deviceToken("dev_phone", roleFull)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/extensions/"+openAISpeechID+"/speech/openai/speak", bytes.NewBufferString(`{"text":"hello"}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+phone)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("relayed speak status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !bytes.Equal(rec.Body.Bytes(), pcm) {
		t.Fatalf("relayed pcm=%x, want %x", rec.Body.Bytes(), pcm)
	}
}
