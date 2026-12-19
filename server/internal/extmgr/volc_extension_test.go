package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/volc/volctest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const volcHost = "openspeech.bytedance.com"

func TestVolcLegacyConsentAndLifecyclePostgres(t *testing.T) {
	needsVolcModule(t)
	if support := sandbox.Probe(); !support.Available() {
		t.Skip(support.Why)
	}
	for _, keep := range []bool{true, false} {
		t.Run(fmt.Sprintf("keep=%t", keep), func(t *testing.T) {
			ctx := t.Context()
			store := isolatedExtensionStore(t)
			manager := newTestManagerWithModules(t, moduleswitch.Off(modapi.OptInModules()...))
			manager.store, manager.opts.Store = store, store
			const id = volcSpeechID
			const key = "saved-speech-fixture"
			legacy := extension.NewRegistry(t.TempDir(), store, hubSealer{manager}, 0)
			manifest := volcLike("1.2.3", &extension.Runtime{Command: extension.Command{Path: "personad"}, Args: []string{id}, HTTP: true})
			if err := legacy.AddBuiltin(manifest, "", false); err != nil {
				t.Fatal(err)
			}
			if err := legacy.SetEnabled(ctx, id, true, "owner"); err != nil {
				t.Fatal(err)
			}
			if err := legacy.SetConfig(ctx, id, []byte(`{"read_answers":false}`), "owner"); err != nil {
				t.Fatal(err)
			}
			if err := legacy.SetSecret(ctx, id, "key", key, "owner"); err != nil {
				t.Fatal(err)
			}
			installed := legacy.SnapshotExact(id).Record.InstalledAt.UnixMicro()
			startTestExtensions(t, manager)
			manager.extensions.sandboxes.noDefault = false
			registry := manager.extensions.reg
			pending := registry.SnapshotExact(id)
			if pending.PendingBuiltin == nil || pending.SpeechAllowed() || trustedVolcSpeech(pending) {
				t.Fatal("legacy network consent must not authorize speech.provide")
			}
			if _, err := registry.Secrets(ctx, id); !errors.Is(err, extension.ErrPendingPermissions) {
				t.Fatalf("pending upgrade secrets error = %v, want ErrPendingPermissions", err)
			}
			if v := viewOf(manager, id); v.Status != extensionNeedsSetup || strings.Contains(v.Error, i18n.T(i18n.Default, "extension-status.settings_moved")) || !strings.Contains(v.Error, i18n.T(i18n.Default, "extension-status.pending_permissions")) {
				t.Fatalf("pending upgrade status = %q err = %q, want pending permissions guidance", v.Status, v.Error)
			}
			if code, body := call(t, manager.routes(), "PUT", "/api/v1/extensions/"+id+"/-/secrets/key", manager.cfg.Token, `{"value":"new-key"}`); code != http.StatusConflict || body["code"] != "pending_permissions" {
				t.Fatalf("PUT secret while pending = %d %v, want 409 pending_permissions", code, body)
			}
			if err := registry.ApproveBuiltinUpgrade(ctx, id, extension.Digest(pending.PendingBuiltin), "owner"); err != nil {
				t.Fatal(err)
			}
			checkActive := func() {
				t.Helper()
				provider := registry.SnapshotExact(id)
				if !provider.SpeechAllowed() || !trustedVolcSpeech(provider) || provider.Record.InstalledAt.UnixMicro() != installed || !sameValue(registry.SavedConfig(provider), []byte(`{"read_answers":false}`)) {
					t.Fatal("the provider lost its installation, grant or preferences")
				}
				waitLong(t, "speech with the original sealed key", func() bool {
					info, err := manager.TranscriptionInfo(ctx, "volc/volc")
					return err == nil && info.Setup == "" && info.Protocol == 1
				})
				if _, ok := builtinext.VoiceExtension(moduleswitch.Set{}); ok && !strings.Contains(string(manager.extensions.voiceVolcSpec(ctx, true)), key) {
					t.Fatal("Voice cannot reuse the approved provider")
				}
				for _, other := range registry.List() {
					if other.Record.ID == id || !other.Record.Enabled {
						continue
					}
					secrets, err := registry.Secrets(ctx, other.Record.ID)
					if err != nil {
						t.Fatal(err)
					}
					for _, value := range secrets {
						if value == key {
							t.Fatal("an unrelated extension received the speech credential")
						}
					}
				}
			}
			checkActive()
			if err := registry.SetEnabled(ctx, id, false, "owner"); err != nil {
				t.Fatal(err)
			}
			phone := deviceToken("dev_phone", roleFull)
			handoffVolc(t, manager, phone, officialVolcPackage(t, manager, phone), id)
			restart := func() {
				registry = restartExtensions(manager)
				manager.extensions.sandboxes.noDefault = false
				manager.startExtensions(ctx)
			}
			restart()
			disabled := registry.SnapshotExact(id)
			sealed, err := store.ExtensionSecrets(ctx, id)
			if err != nil || sealed["key"] == "" || strings.Contains(sealed["key"], key) || !disabled.Record.VerifiedBuiltinPredecessor() || disabled.Record.Enabled || manager.extensions.voiceVolcSpec(ctx, true) != nil {
				t.Fatal("disabled official package did not retain an isolated credential")
			}
			if err := registry.SetEnabled(ctx, id, true, "owner"); err != nil {
				t.Fatal(err)
			}
			checkActive()
			marker := filepath.Join(registry.DataDir(id), "fixture")
			mustWrite(t, marker, "saved")
			if err := registry.Uninstall(ctx, id, keep, "owner"); err != nil {
				t.Fatal(err)
			}
			restart()
			shell := registry.SnapshotExact(id)
			if shell == nil || shell.Record.Source != extension.SourceBuiltin || shell.Record.Enabled || !sameValue(registry.SavedConfig(shell), []byte(`{}`)) || manager.extensions.voiceVolcSpec(ctx, true) != nil {
				t.Fatal("uninstall resurrected the old installation")
			}
			if secrets, err := store.ExtensionSecrets(ctx, id); err != nil || len(secrets) != 0 {
				t.Fatal("uninstall retained a credential")
			}
			if _, err := manager.TranscriptionInfo(ctx, "volc/volc"); err == nil {
				t.Fatal("transcription survived uninstall")
			}
			if _, err := os.Stat(marker); keep && err != nil || !keep && !os.IsNotExist(err) {
				t.Fatalf("data retention after restart: %v", err)
			}
		})
	}
}

func needsVolcModule(t *testing.T) builtinext.StandardExtension {
	t.Helper()
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module == volcSpeechID {
			return program
		}
	}
	t.Skip("the volc module is not in this build")
	return builtinext.StandardExtension{}
}

func init() {
	if len(os.Args) < 2 || os.Args[1] != volcSpeechID {
		return
	}
	socket := filepath.Join(filepath.Dir(ext.Env().Socket), "standin.sock")
	http.DefaultTransport = &http.Transport{DialTLSContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != volcHost+":443" {
			return nil, fmt.Errorf("unexpected speech host: %s", address)
		}
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
}

// Without its module, or with it switched off in the `modules` setting the manager started with, the extension is not
// there: nothing registers it, nothing names it a transcription, and the assistant's settings tool knows no meetings
// switch of it.
func TestNoVolcWithoutItsModule(t *testing.T) {
	h := newTestManager(t)
	if _, ok := builtinext.LookupProgram(volcSpeechID); ok { // built in: switched off at run time
		h.SyncModules(moduleswitch.Off("volc"))
	}
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	if p := h.extensions.reg.Get("volc"); p != nil {
		t.Fatalf("%+v", p.Record)
	}
	if h.IsTranscriptionContribution("volc/volc") || h.volcMeetingsOffer(t.Context(), assistantwire.MeetingTranscriptionChoice{}, i18n.En) != nil {
		t.Fatal("the extension is named without its module")
	}
}

// The manifest is one an installed extension could have: it validates, its form is in the subset, the key is a
// secret shown by its last four characters, it says the one host it reaches, and its text is in every language.
func TestVolcManifest(t *testing.T) {
	program := needsVolcModule(t)
	m, err := extension.Parse(program.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !m.SettingsCheck || !slices.Equal(m.Activation(), []string{extension.OnStartup}) || !slices.Equal(m.Permissions.Network, []string{volcHost}) ||
		!slices.Equal(m.Permissions.Hub, []string{extension.ScopeSpeechProvide}) || m.Permissions.FullHub() || !m.Runtime.SpeaksRPC() || !m.Runtime.HTTP {
		t.Fatalf("%+v", m)
	}
	if !slices.Equal(m.Items(transcriptionPoint), []string{"volc"}) || !slices.Equal(m.Items("speech"), []string{"volc"}) ||
		!slices.Equal(m.Items("ui"), []string{"status"}) {
		t.Fatalf("contributes %v", m.Contributions())
	}
	if len(m.Secrets) != 1 || m.Secrets[0].Name != "key" || m.Secrets[0].Required || m.Secrets[0].Hint != "last4" {
		t.Fatalf("secrets %+v", m.Secrets)
	}
	schema, err := extension.ParseSchema(m.Configuration)
	if err != nil {
		t.Fatal(err)
	}
	for _, ok := range []string{`{}`, `{"read_answers":false,"voice":"zh_male_m191_uranus_bigtts"}`,
		`{"advanced":{"asr_model":"volc.bigasr.sauc.concurrent","voice_id":"S_abc.12-x","app_id":"1234567"}}`} {
		if err := schema.Check(json.RawMessage(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{`{"voice":"alloy"}`, `{"advanced":{"asr_model":"volc.other"}}`, `{"advanced":{"voice_id":"has space"}}`,
		`{"meetings":true}`, `{"key":"in the config"}`} {
		if err := schema.Check(json.RawMessage(bad)); err == nil {
			t.Errorf("%s: taken", bad)
		}
	}
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	if err := newTestManager(t).addStandardBuiltin(registry, program); err != nil {
		t.Fatal(err)
	}
	provider := registry.GetExact(volcSpeechID)
	if !trustedVolcSpeech(provider) || provider.SpeechProvider().Credential != "key" || provider.SpeechProvider().MeetingTranscription != "volc" {
		t.Fatal("missing standard speech declaration")
	}
	unrelated := registry.SnapshotExact(volcSpeechID)
	unrelated.Record.Source = extension.SourceInstalled
	if trustedVolcSpeech(unrelated) {
		t.Fatal("an unrelated package with the same declaration inherited speech setup")
	}
	ts := provider.L10n
	for _, l := range i18n.Langs {
		f := ts[l].Configuration
		if ts[l].Name == "" || f["meetings"] != nil || f["advanced"].Properties["asr_model"].Choices["volc.seedasr.sauc.duration"] == "" ||
			f["voice"].Choices["zh_female_vv_uranus_bigtts"] == "" || ts.UITitle(l, "status", "") == "" {
			t.Errorf("%s: %+v", l, ts[l])
		}
	}
	if ts.Name(i18n.ZhHans, m.Name) != "火山语音" || ts.Name(i18n.En, m.Name) != "Volcengine Speech" { // i18n-ignore: the catalog's name
		t.Errorf("names %q %q", ts.Name(i18n.ZhHans, m.Name), ts.Name(i18n.En, m.Name))
	}
}

// volcHub is a hub with the built-in extension and a fake assistant that keeps the meeting transcription choice as
// the real one does; its program reaches the stand-in service.
func volcHub(t *testing.T) (*Manager, *volctest.Service, *assistantwire.MeetingTranscriptionChoice) {
	t.Helper()
	needsVolcModule(t)
	svc, handler := volctest.NewHandler(t)
	if support := sandbox.Probe(); !support.Available() {
		t.Skip(support.Why)
	}
	h := newTestManager(t)
	h.store = newExtensionStore()
	a := withAssistant(h)
	choice := &assistantwire.MeetingTranscriptionChoice{Default: "device"}
	a.on(assistantwire.MethodMeetingTranscriptionChoice, func(raw json.RawMessage) (any, error) {
		var p assistantwire.MeetingTranscriptionChoose
		_ = json.Unmarshal(raw, &p)
		switch {
		case p.Set && p.Use:
			choice.Extension, choice.Default = p.Extension, "hub"
		case p.Set && choice.Extension == p.Extension:
			choice.Extension, choice.Default = "", "device"
		}
		return *choice, nil
	})
	startTestExtensions(t, h)
	h.extensions.sandboxes.noDefault = false
	run := filepath.Join(h.extensions.root, "run", volcSpeechID)
	if err := os.MkdirAll(run, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(run, "standin.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	return h, svc, choice
}

// Off until turned on; on without a key it runs and says what it needs; a key is checked on the service before it is
// saved (a refused one is not saved, and the refusal says what to do without the key in it), then sealed and handed to
// the program; its transcription and speech answer through the hub.
func TestVolcSetup(t *testing.T) {
	h, svc, _ := volcHub(t)
	mux := h.routes()
	tok := h.cfg.Token
	base := "/api/v1/extensions/volc/-/"
	p := h.extensions.reg.Get(volcSpeechID)
	if p == nil || p.Record.Source != extension.SourceBuiltin || p.Record.Enabled {
		t.Fatalf("%+v", p)
	}
	if v := viewOf(h, volcSpeechID); v.Status != extensionDisabled {
		t.Fatalf("%+v", v)
	}
	if code, out := call(t, mux, "PUT", base+"enabled", tok, `{"enabled": true}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	v := waitVoiceStatus(t, h, volcSpeechID, extensionNeedsSetup)
	if !slices.Contains(v.NeedsSetup, p.L10n.Secret(h.userLang(), p.Full.Secrets[0]).Title) {
		t.Fatalf("%+v", v)
	}
	waitLong(t, "the program to run", func() bool {
		hp := h.extensions.get(volcSpeechID)
		return hp != nil && hp.proc != nil && hp.healthy(context.Background())
	})
	if !h.IsTranscriptionContribution("volc/volc") {
		t.Fatal("volc/volc is not a transcription contribution")
	}
	waitLong(t, "the transcription's info without a key", func() bool {
		info, err := h.TranscriptionInfo(context.Background(), "volc/volc")
		return err == nil && info.Setup == "key"
	})

	// A refused key: not saved; the words say what to do, without the key.
	svc.Set(func(s *volctest.Script) {
		s.RefuseASR, s.RefuseBody = 401, `{"code":45000010,"message":"invalid api key"}`
		s.TTSStatus, s.TTSBody = 401, `{"code":45000010,"message":"invalid api key"}`
	})
	code, out := call(t, mux, "PUT", base+"secrets/key", tok, `{"value": "wrong-key-0123456789"}`)
	msg, _ := out["error"].(string)
	if code != 400 || out["code"] != "check_failed" || !strings.Contains(msg, i18n.T(h.userLang(), "hub-extension_settings.check_failed_plain")) || strings.Contains(msg, "wrong-key") {
		t.Fatalf("%d %v", code, out)
	}
	if h.extensions.reg.SecretsSet(context.Background(), h.extensions.reg.Get(volcSpeechID))["key"] {
		t.Fatal("a refused key was saved")
	}

	svc.Set(func(s *volctest.Script) { s.RefuseASR, s.TTSStatus = 0, 0 })
	code, out = call(t, mux, "PUT", base+"secrets/key", tok, `{"value": "test-key-0123456789"}`)
	raw, _ := json.Marshal(out)
	if code != 200 || !secretSet(out, "key") || strings.Contains(string(raw), "test-key-0123456789") || !strings.Contains(string(raw), `"hint":"6789"`) {
		t.Fatalf("%d %s", code, raw)
	}
	if s := svc.Session(svc.Count() - 1); s == nil || s.Header.Get("X-Api-Key") != "test-key-0123456789" || len(svc.Syntheses()) == 0 {
		t.Fatalf("the check did not reach the service: %+v", s)
	}
	v = waitVoiceStatus(t, h, volcSpeechID, host.StateRunning)
	if len(v.NeedsSetup) != 0 {
		t.Fatalf("%+v", v)
	}
	waitLong(t, "the restarted program's transcription", func() bool {
		info, err := h.TranscriptionInfo(context.Background(), "volc/volc")
		return err == nil && info.Setup == "" && slices.Contains(info.Features, "interim")
	})

	// Speech through the apps' forward: the voice extension's read-aloud contract.
	code, info := call(t, mux, "GET", "/api/v1/extensions/volc/speech/volc/info", tok, "")
	if code != 200 || info["protocol"] != 1.0 || info["rate"] != 24000.0 || info["setup"] != nil {
		t.Fatalf("speech info %d %v", code, info)
	}
	req := httptest.NewRequest("POST", "/api/v1/extensions/volc/speech/volc/speak", strings.NewReader(`{"text":"好的"}`)) // i18n-ignore: test data
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/pcm" || w.Header().Get("X-Persona-Audio-Rate") != "24000" || w.Body.Len() != 2*480 {
		t.Fatalf("speak %d %v %d bytes", w.Code, w.Header(), w.Body.Len())
	}

	// The page, in the request's language.
	req = httptest.NewRequest("GET", "/api/v1/extensions/-/ui?placement=extension_page", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept-Language", "ja")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var places struct {
		UI []UIPlace `json:"ui"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &places)
	i := slices.IndexFunc(places.UI, func(u UIPlace) bool { return u.Extension == volcSpeechID })
	if i < 0 || places.UI[i].Title != p.L10n.UITitle(i18n.Ja, "status", "") || places.UI[i].ExtensionName != p.L10n.Name(i18n.Ja, "") {
		t.Fatalf("%s", w.Body.Bytes())
	}
}

// The meetings switch is the assistant's choice: turning it on chooses the extension (and new meetings on the hub),
// off goes back; it shows the choice as it is, also when Recording settings changed it; it is never saved with the
// extension's settings, a save that changes only it does not restart the program, and the assistant's own tool cannot
// set it.
func TestVolcMeetingsSwitch(t *testing.T) {
	h, _, choice := volcHub(t)
	mux := h.routes()
	tok := h.cfg.Token
	base := "/api/v1/extensions/volc/-/"
	if code, out := call(t, mux, "PUT", base+"enabled", tok, `{"enabled": true}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	waitLong(t, "the program to run", func() bool {
		hp := h.extensions.get(volcSpeechID)
		return hp != nil && hp.proc != nil && hp.healthy(context.Background())
	})
	config := func(out map[string]any) map[string]any { c, _ := out["config"].(map[string]any); return c }

	const on = `{"config": {"meetings": true, "voice": "zh_male_m191_uranus_bigtts"}}`
	code, out := call(t, mux, "PUT", base+"config", tok, on)
	if code != 200 || config(out)["meetings"] != true || choice.Extension != "volc/volc" || choice.Default != "hub" {
		t.Fatalf("legacy save: %d %v, choice %+v", code, out, choice)
	}
	saved := string(h.extensions.reg.SavedConfig(h.extensions.reg.Get(volcSpeechID)))
	if strings.Contains(saved, "meetings") || !strings.Contains(saved, "zh_male_m191_uranus_bigtts") {
		t.Fatalf("saved %s", saved)
	}

	// Recording settings choose another: the switch shows off.
	choice.Extension, choice.Default = "", "hub"
	if code, out := call(t, mux, "GET", base, tok, ""); code != 200 || config(out)["meetings"] != false {
		t.Fatalf("after another choice: %d %v", code, config(out))
	}
	// A save that changes only the switch (back on) restarts nothing.
	hp := h.extensions.get(volcSpeechID)
	proc := hp.proc
	code, out = call(t, mux, "PUT", base+"config", tok, on)
	if code != 200 || choice.Extension != "volc/volc" || h.extensions.get(volcSpeechID).proc != proc {
		t.Fatalf("switch only: %d %v, choice %+v", code, out, choice)
	}
	// Off: back to the built-in one and the phone.
	code, out = putTestExtensionConfig(t, mux, base+"config", tok, `{"config": {"meetings": false, "voice": "zh_male_m191_uranus_bigtts"}}`)
	if code != 200 || config(out)["meetings"] != false || choice.Extension != "" || choice.Default != "device" {
		t.Fatalf("off: %d %v, choice %+v", code, out, choice)
	}
	revision, _ := out["revision"].(string)
	if revision == "" {
		t.Fatal("editable config has no revision")
	}
	code, out = call(t, mux, "PUT", base+"config", tok,
		`{"config":{"meetings":true},"expected_revision":"stale"}`)
	if code != http.StatusConflict || out["code"] != "settings_moved" || choice.Extension != "" {
		t.Fatalf("a stale config changed the meeting choice: %d %v, choice %+v", code, out, choice)
	}
	code, out = call(t, mux, "PUT", base+"config", tok, fmt.Sprintf(
		`{"config":{"meetings":true,"voice":"zh_male_m191_uranus_bigtts"},"expected_revision":%q}`, revision))
	if code != http.StatusOK || out["revision"] != revision || choice.Extension != "volc/volc" ||
		h.extensions.get(volcSpeechID).proc != proc {
		t.Fatalf("versioned choice only: %d %v, choice %+v", code, out, choice)
	}

	// The assistant's settings tool: the switch is neither listed nor set.
	text, err := h.extensionSettingsText(volcSpeechID)
	if err != nil || strings.Contains(text, "- meetings") || !strings.Contains(text, "read_answers") {
		t.Fatalf("%v\n%s", err, text)
	}
	if _, err := h.setExtensionSettings(volcSpeechID, "x", json.RawMessage(`{"meetings": true}`)); err == nil {
		t.Fatal("the assistant's tool set the meetings switch")
	}
	// The row in the store never holds the switch either (#16263, plan §14-1): a package's schema has no meetings key,
	// so a row holding one could not be handed off or adopted.
	stored := h.store.(*extensionStore)
	stored.mu.Lock()
	row := stored.rows[volcSpeechID]
	stored.mu.Unlock()
	if row.Source != extension.SourceBuiltin || strings.Contains(string(row.Config), "meetings") || !strings.Contains(string(row.Config), "zh_male_m191_uranus_bigtts") {
		t.Fatalf("stored row %s %s", row.Source, row.Config)
	}
}

// With the built-in Volcengine Speech extension on and its key saved, the built-in voice extension gets that key's
// upstream (PERSONA_VOICE_VOLC_CONFIG, #1229) and needs no setup of its own, so one key covers meetings and calls; the
// old console's App ID gives none (its token is not a realtime key), nor does the extension switched off.
func TestVoiceGetsTheVolcengineUpstream(t *testing.T) {
	needsVoiceModule(t)
	h, _, _ := volcHub(t)
	mux, tok := h.routes(), h.cfg.Token
	ctx := context.Background()
	base := "/api/v1/extensions/volc/-/"
	vp := h.extensions.reg.Get(voiceExtensionID)
	if setup, _ := h.extensions.voiceState(ctx, vp); setup == "" {
		t.Fatal("the voice extension needs nothing before any key")
	}
	if code, out := call(t, mux, "PUT", base+"enabled", tok, `{"enabled": true}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	waitLong(t, "the program to run", func() bool {
		hp := h.extensions.get(volcSpeechID)
		return hp != nil && hp.proc != nil && hp.healthy(ctx)
	})
	if code, out := call(t, mux, "PUT", base+"secrets/key", tok, `{"value": "test-key-0123456789"}`); code != 200 {
		t.Fatalf("key: %d %v", code, out)
	}
	if setup, warns := h.extensions.voiceState(ctx, vp); setup != "" || len(warns) != 0 {
		t.Fatalf("with the Volcengine key: setup %q, warnings %v", setup, warns)
	}
	var up struct{ ID, URL, Dialect, Key string }
	env := envOf(t, h, voiceExtensionID)
	if err := json.Unmarshal([]byte(env["PERSONA_VOICE_VOLC_CONFIG"]), &up); err != nil || up.ID != "volc" || up.Dialect != "volc" ||
		up.Key != "test-key-0123456789" || !strings.HasPrefix(up.URL, "wss://openspeech.bytedance.com/") {
		t.Fatalf("PERSONA_VOICE_VOLC_CONFIG = %q (%v)", env["PERSONA_VOICE_VOLC_CONFIG"], err)
	}
	if strings.Contains(string(h.extensions.voiceVolcSpec(ctx, false)), "test-key") {
		t.Fatal("the state shows the key")
	}
	// Only the built-in is given that upstream: its official package is not offered over it.
	if !h.extensions.voiceStaysBuiltin(ctx, vp) {
		t.Fatal("the voice extension would move to its package and lose the Volcengine upstream")
	}

	// The old console: no upstream for calls.
	if code, out := putTestExtensionConfig(t, mux, base+"config", tok, `{"config": {"advanced": {"app_id": "1234567"}}}`); code != 200 {
		t.Fatalf("app id: %d %v", code, out)
	}
	if raw := h.extensions.voiceVolcSpec(ctx, true); raw != nil {
		t.Fatalf("with an App ID: %s", raw)
	}
	if code, out := putTestExtensionConfig(t, mux, base+"config", tok, `{"config": {"advanced": {"app_id": ""}}}`); code != 200 {
		t.Fatalf("no app id: %d %v", code, out)
	}
	// Off: none.
	if code, out := call(t, mux, "PUT", base+"enabled", tok, `{"enabled": false}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if raw := h.extensions.voiceVolcSpec(ctx, true); raw != nil {
		t.Fatalf("switched off: %s", raw)
	}
	if h.extensions.voiceStaysBuiltin(ctx, vp) {
		t.Fatal("kept built-in with nothing only it is given")
	}
}
