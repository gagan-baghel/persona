//persona:layer library
package openaispeech

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

// The built-in OpenAI-compatible speech extension, `personad openai-speech`
// (docs/extensions/openai-speech.md): supports any OpenAI-compatible or local
// speech server (such as Whisper, Speaches, Kokoro, or OpenAI) for hub meeting
// transcription, dictation, and reading meeting answers aloud. An API key is
// optional so keyless local servers work out of the box.

const (
	ExtensionID               = "openai-speech"
	TranscriptionContribution = "openai"
	SpeechContribution        = "openai"
	SecretKey                 = "key"
)

const (
	defaultSTTModel      = "whisper-1"
	defaultTTSModel      = "tts-1"
	defaultTTSVoice      = "alloy"
	defaultTTSSampleRate = 24000
	minTTSSampleRate     = 8000
	maxTTSSampleRate     = 48000
	defaultVADSilenceMS  = 700
	minVADSilenceMS      = 200
	maxVADSilenceMS      = 3000
	defaultLiveWindowS   = 15
	minLiveWindowS       = 3
	maxLiveWindowS       = 60
)

type settingsForm struct {
	STTURL        string           `json:"stt_url"`
	STTModel      string           `json:"stt_model"`
	TTSURL        string           `json:"tts_url"`
	TTSModel      string           `json:"tts_model"`
	TTSVoice      string           `json:"tts_voice"`
	TTSSampleRate int              `json:"tts_sample_rate"`
	ReadAnswers   *bool            `json:"read_answers"`
	Advanced      advancedSettings `json:"advanced"`
}

type advancedSettings struct {
	Language     string `json:"language"`
	VADSilenceMS int    `json:"vad_silence_ms"`
	LiveWindowS  int    `json:"live_window_s"`
}

func parseForm(raw json.RawMessage) settingsForm {
	var f settingsForm
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &f)
	}
	return f
}

func (f settingsForm) readAnswers() bool { return f.ReadAnswers == nil || *f.ReadAnswers }

func (f settingsForm) sttModel() string {
	if m := strings.TrimSpace(f.STTModel); m != "" {
		return m
	}
	return defaultSTTModel
}

func (f settingsForm) ttsModel() string {
	if m := strings.TrimSpace(f.TTSModel); m != "" {
		return m
	}
	return defaultTTSModel
}

func (f settingsForm) ttsVoice() string {
	if v := strings.TrimSpace(f.TTSVoice); v != "" {
		return v
	}
	return defaultTTSVoice
}

func (f settingsForm) ttsSampleRate() int {
	if f.TTSSampleRate >= minTTSSampleRate && f.TTSSampleRate <= maxTTSSampleRate {
		return f.TTSSampleRate
	}
	return defaultTTSSampleRate
}

func (f settingsForm) languageHint() string { return strings.TrimSpace(f.Advanced.Language) }

func (f settingsForm) vadSilence() time.Duration {
	ms := f.Advanced.VADSilenceMS
	if ms < minVADSilenceMS || ms > maxVADSilenceMS {
		ms = defaultVADSilenceMS
	}
	return time.Duration(ms) * time.Millisecond
}

func (f settingsForm) liveWindow() time.Duration {
	s := f.Advanced.LiveWindowS
	if s < minLiveWindowS || s > maxLiveWindowS {
		s = defaultLiveWindowS
	}
	return time.Duration(s) * time.Second
}

func (f settingsForm) sttEndpoint() (string, error) { return resolveSTTURL(f.STTURL) }

func (f settingsForm) ttsEndpoint() (endpoint string, explicit bool, err error) {
	return resolveTTSURL(f.TTSURL, f.STTURL)
}

func parseEndpointURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Opaque != "" {
		return nil, errors.New("invalid URL")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return nil, errors.New("URL must use http or https")
	}
	return u, nil
}

// resolveSTTURL normalizes either a base URL (http://127.0.0.1:8000 or .../v1) or a
// full transcription endpoint URL (.../v1/audio/transcriptions).
func resolveSTTURL(raw string) (string, error) {
	u, err := parseEndpointURL(raw)
	if err != nil || u == nil {
		return "", err
	}
	p := strings.TrimRight(u.Path, "/")
	low := strings.ToLower(p)
	switch {
	case strings.HasSuffix(low, "/audio/transcriptions"):
		u.Path = p
	case strings.HasSuffix(low, "/audio"):
		u.Path = p + "/transcriptions"
	case p == "":
		u.Path = "/v1/audio/transcriptions"
	default:
		u.Path = p + "/audio/transcriptions"
	}
	return u.String(), nil
}

// resolveTTSURL normalizes tts_url when provided, or derives the sibling /audio/speech
// endpoint from stt_url when tts_url is blank.
func resolveTTSURL(ttsRaw, sttRaw string) (endpoint string, explicit bool, err error) {
	if strings.TrimSpace(ttsRaw) != "" {
		u, err := parseEndpointURL(ttsRaw)
		if err != nil {
			return "", true, err
		}
		p := strings.TrimRight(u.Path, "/")
		low := strings.ToLower(p)
		switch {
		case strings.HasSuffix(low, "/audio/speech"):
			u.Path = p
		case strings.HasSuffix(low, "/audio"):
			u.Path = p + "/speech"
		case p == "":
			u.Path = "/v1/audio/speech"
		default:
			u.Path = p + "/audio/speech"
		}
		return u.String(), true, nil
	}
	stt, err := resolveSTTURL(sttRaw)
	if err != nil || stt == "" {
		return "", false, err
	}
	u, err := url.Parse(stt)
	if err != nil {
		return "", false, err
	}
	const suffix = "/audio/transcriptions"
	if len(u.Path) >= len(suffix) && strings.EqualFold(u.Path[len(u.Path)-len(suffix):], suffix) {
		u.Path = u.Path[:len(u.Path)-len(suffix)] + "/audio/speech"
	}
	return u.String(), false, nil
}

// Plugin is one run of the extension with fixed settings and optional API key.
type Plugin struct {
	form   settingsForm
	key    string
	lang   string
	logger *log.Logger
	client *http.Client
	active map[string][]string
	board  board
	jobs   atomic.Int64
	speaks atomic.Int64
	tests  atomic.Int64
}

func newPlugin(form settingsForm, key string, lang string, logger *log.Logger) *Plugin {
	if logger == nil {
		logger = log.New(io.Discard, "", 0)
	}
	return &Plugin{
		form:   form,
		key:    strings.TrimSpace(key),
		lang:   language(lang, "en"),
		logger: logger,
		client: &http.Client{},
	}
}

func (pl *Plugin) logf(format string, args ...any) { pl.logger.Printf(format, args...) }

func (pl *Plugin) on(point, cid string) bool {
	if pl.active == nil {
		return true
	}
	return slices.Contains(pl.active[point], cid)
}

func (pl *Plugin) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /transcription/{cid}/info", pl.serveTranscriptionInfo)
	mux.HandleFunc("GET /transcription/{cid}/ws", pl.serveTranscriptionWS)
	mux.HandleFunc("GET /speech/{cid}/info", pl.serveSpeechInfo)
	mux.HandleFunc("POST /speech/{cid}/speak", pl.serveSpeak)
	return mux
}

func roleHeaderValues(h http.Header) []string {
	roles := h.Values(wire.HeaderRole)
	var merged []string
	for k, vals := range h {
		if k == wire.HeaderRole || !strings.EqualFold(k, wire.HeaderRole) {
			continue
		}
		if merged == nil {
			merged = append([]string(nil), roles...)
		}
		merged = append(merged, vals...)
	}
	if merged != nil {
		return merged
	}
	return roles
}

func fullCaller(w http.ResponseWriter, r *http.Request) bool {
	roles := roleHeaderValues(r.Header)
	if len(roles) == 0 {
		return true
	}
	if len(roles) != 1 || strings.TrimSpace(roles[0]) != "full" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "only a full device or the manager", "code": "forbidden"})
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func Program() ext.Program {
	pl := newPlugin(settingsForm{}, "", "en", log.New(io.Discard, "", 0))
	return ext.Program{
		ID: ExtensionID, Version: "1.0.0", Manifest: Manifest,
		Init: func(ctx context.Context, init *ext.Init, hub *ext.Hub) (map[string]any, error) {
			pl.form = parseForm(init.InitializeParams.Config)
			pl.key = strings.TrimSpace(init.InitializeParams.Secrets[SecretKey])
			pl.lang = language(init.Hub.Locale, pl.lang)
			pl.active = init.InitializeParams.Active
			pl.board.load(ext.Env().Data, fingerprint(pl.key, pl.form))
			return nil, nil
		},
		Namespaces: map[string]ext.Handler{"settings": pl.settings},
		UI:         map[string]ext.Page{StatusPage: {Render: pl.renderStatus, Action: pl.statusAction}},
		HTTP:       pl.Handler(),
	}
}

func Run(_ context.Context, _ string) error {
	if len(os.Args) > 1 && os.Args[1] == "manifest" {
		_, err := os.Stdout.Write(Manifest)
		return err
	}
	if ext.Env().Socket == "" {
		return errors.New("missing extension HTTP socket")
	}
	ext.Main(Program())
	return nil
}

func (pl *Plugin) settings(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if method != "check" {
		return nil, ext.UnknownMethod("settings." + method)
	}
	var p wire.SettingsCheckParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, &ext.Error{Code: "invalid_params", Message: err.Error()}
	}
	ctx, cancel := context.WithTimeout(ctx, checkMost)
	defer cancel()
	client := pl.client
	if p.Proxy != "" {
		client = ext.SettingsCheckClient(p)
	}
	return pl.checkSettings(ctx, parseForm(p.Config), p.Secrets[SecretKey], client), nil
}

func since(t time.Time) time.Duration { return time.Since(t).Round(10 * time.Millisecond) }
