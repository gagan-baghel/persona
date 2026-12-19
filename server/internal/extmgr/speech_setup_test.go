package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/extensions/volc/volctest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const speechSetupPath = "/api/v1/extensions/-/speech-setup"

// speechSetupIn is GET /api/v1/extensions/-/speech-setup in language l, decoded strictly.
func speechSetupIn(t *testing.T, mux http.Handler, l i18n.Lang, token string) extwire.SpeechSetup {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, speechSetupPath, nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Accept-Language", string(l))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("speech setup: %d %s", w.Code, w.Body)
	}
	var out extwire.SpeechSetup
	dec := json.NewDecoder(strings.NewReader(w.Body.String()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("speech setup: %v in %s", err, w.Body)
	}
	return out
}

// The meetings offer follows the built-in Volcengine extension and the assistant's choice (#23457): the steps and a key
// while it has none, in the request's language; its button turns the extension on, checks and saves the key and uses
// it for meetings in one call (a refused key is not saved and changes nothing else); a button that only turns it on for
// meetings while it has a key and meetings use another service; nothing once meetings use it, or once the hub
// transcribes.
func TestSpeechSetupMeetingsOffer(t *testing.T) {
	h, svc, choice := volcHub(t)
	wait := speechSetupReadyWait
	speechSetupReadyWait = 0 // the fake assistant's readiness does not follow the choice
	t.Cleanup(func() { speechSetupReadyWait = wait })
	mux := h.routes()
	tok := h.cfg.Token
	const post = speechSetupPath + "/meetings"
	keyed := func() bool {
		return h.extensions.reg.SecretsSet(context.Background(), h.extensions.reg.Get(volcSpeechID))["key"]
	}

	// Off, no key: the three steps and a key; calls have no running voice extension.
	got := speechSetupIn(t, mux, i18n.En, tok)
	o := got.Meetings.Offer
	if got.Meetings.Ready || got.Calls.Ready || o == nil || string(o.Extension) != volcSpeechID || !o.AsksKey ||
		o.KeyTitle != i18n.T(i18n.En, "hub-volc_extension.setup_key") || o.Note == "" ||
		len(o.Steps) != 3 || o.Steps[0].URL != volcConsoleURL || o.Steps[1].URL != volcKeysURL || o.Steps[2].URL != "" ||
		o.Action != i18n.T(i18n.En, "hub-volc_extension.setup_action_key") || o.Name != "Volcengine Speech" {
		t.Fatalf("off, no key: %+v", got)
	}
	// In the request's language.
	ja := speechSetupIn(t, mux, i18n.Ja, tok).Meetings.Offer
	if ja == nil || ja.Title != i18n.T(i18n.Ja, "hub-volc_extension.setup_meetings_title") || ja.Title == o.Title ||
		ja.Steps[0].LinkLabel != i18n.T(i18n.Ja, "hub-volc_extension.setup_step_service_link") {
		t.Fatalf("ja: %+v", ja)
	}

	// The button without a key, while none is saved: refused, nothing turned on.
	if code, out := call(t, mux, "POST", post, tok, `{}`); code != http.StatusBadRequest || out["code"] != "needs_key" ||
		h.extensions.reg.Get(volcSpeechID).Record.Enabled {
		t.Fatalf("no key: %d %v", code, out)
	}
	// A refused key: the extension is on now, the key is not saved, meetings stay where they were; the words say what
	// to do without the key in them.
	svc.Set(func(s *volctest.Script) {
		s.RefuseASR, s.RefuseBody = 401, `{"code":45000010,"message":"invalid api key"}`
		s.TTSStatus, s.TTSBody = 401, `{"code":45000010,"message":"invalid api key"}`
	})
	req := httptest.NewRequest(http.MethodPost, post, strings.NewReader(`{"key": "wrong-key-0123456789"}`))
	req.Header.Set("Accept-Language", string(i18n.En))
	code, out := callReq(t, mux, req, tok)
	msg, _ := out["error"].(string)
	want := i18n.T(i18n.En, "hub-extension_settings.check_failed_plain")
	_, hasDetail := out["detail"]
	if code != http.StatusBadRequest || out["code"] != "check_failed" || msg != want || hasDetail ||
		strings.Contains(msg, "wrong-key") || keyed() || choice.Extension != "" || !h.extensions.reg.Get(volcSpeechID).Record.Enabled {
		t.Fatalf("refused key: HTTP %d %v, choice %+v, want error %q", code, out, choice, want)
	}
	// A good key: saved, and meetings transcribe with it on the hub.
	svc.Set(func(s *volctest.Script) { s.RefuseASR, s.TTSStatus = 0, 0 })
	r := httptest.NewRequest(http.MethodPost, post, strings.NewReader(`{"key": "test-key-0123456789"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+tok)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var after extwire.SpeechSetup
	if err := json.Unmarshal(w.Body.Bytes(), &after); w.Code != http.StatusOK || err != nil || strings.Contains(w.Body.String(), "test-key") ||
		!keyed() || choice.Extension != "volc/volc" || choice.Default != "hub" || after.Meetings.Offer != nil {
		t.Fatalf("key: %d %s, choice %+v", w.Code, w.Body, choice)
	}

	// Meetings on another service, a key saved: a button that only turns it on for meetings.
	choice.Extension, choice.Default = "", "device"
	o = speechSetupIn(t, mux, i18n.En, tok).Meetings.Offer
	if o == nil || o.AsksKey || len(o.Steps) != 0 || o.Action != i18n.T(i18n.En, "hub-volc_extension.setup_action_use") {
		t.Fatalf("keyed, not used: %+v", o)
	}
	if code, out := call(t, mux, "POST", post, tok, `{}`); code != http.StatusOK || choice.Extension != "volc/volc" {
		t.Fatalf("use: %d %v, choice %+v", code, out, choice)
	}

	// Meetings use it but the hub cannot transcribe now: set up, failing; the meeting's own words say why.
	if got := speechSetupIn(t, mux, i18n.En, tok); got.Meetings.Ready || got.Meetings.Offer != nil {
		t.Fatalf("used, not ready: %+v", got.Meetings)
	}
	// Ready: nothing to offer, also on another service.
	choice.Ready = true
	if got := speechSetupIn(t, mux, i18n.En, tok); !got.Meetings.Ready || got.Meetings.Offer != nil {
		t.Fatalf("ready: %+v", got.Meetings)
	}
	choice.Extension = ""
	if got := speechSetupIn(t, mux, i18n.En, tok); !got.Meetings.Ready || got.Meetings.Offer != nil {
		t.Fatalf("ready elsewhere: %+v", got.Meetings)
	}
}

// Without an assistant that answers, meetings are not known to be ready and nothing is offered; the route is for full
// credentials only, so an extension token is refused whatever it was granted, and so is the setup.
func TestSpeechSetupWithoutAssistantAndForExtensions(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	if got := speechSetupIn(t, mux, i18n.En, h.cfg.Token); got.Meetings.Ready || got.Meetings.Offer != nil || got.Calls.Ready {
		t.Fatalf("%+v", got)
	}
	for _, tok := range []string{
		h.extTokens.issue("speech-demo", "Speech Demo", []string{extension.ScopeNotify}),
		h.extTokens.issueAll("speech-demo", "Speech Demo"),
	} {
		if code, _ := call(t, mux, http.MethodGet, speechSetupPath, tok, ""); code != http.StatusForbidden && code != http.StatusUnauthorized {
			t.Fatalf("extension token: want it refused, got %d", code)
		}
		if code, _ := call(t, mux, http.MethodPost, speechSetupPath+"/meetings", tok, `{"key": "test-key-0123456789"}`); code != http.StatusForbidden && code != http.StatusUnauthorized {
			t.Fatalf("extension token, setup: want it refused, got %d", code)
		}
	}
}

// The calls offer (#23457 with #1229): while no voice extension can take a call, the Volcengine steps and a key; its
// button turns Volcengine Speech on, saves the key and turns the built-in voice extension on, which takes that key as
// its upstream; with a key saved and the voice extension off, a button that only turns it on; nothing once both are on.
func TestSpeechSetupCallsOffer(t *testing.T) {
	needsVoiceModule(t)
	h, _, _ := volcHub(t)
	wait := speechSetupReadyWait
	speechSetupReadyWait = 0 // whether the voice program runs here is not what this tests
	t.Cleanup(func() { speechSetupReadyWait = wait })
	mux, tok := h.routes(), h.cfg.Token
	const post = speechSetupPath + "/calls"
	enabled := func(id string) bool { return h.extensions.reg.Get(id).Record.Enabled }

	got := speechSetupIn(t, mux, i18n.En, tok)
	o := got.Calls.Offer
	if got.Calls.Ready || o == nil || !o.AsksKey || len(o.Steps) != 3 || o.Title != i18n.T(i18n.En, "hub-volc_extension.setup_calls_title") ||
		o.Steps[2].Description != i18n.T(i18n.En, "hub-volc_extension.setup_step_paste_calls_description") || o.Note == "" {
		t.Fatalf("calls, nothing set up: %+v", got.Calls)
	}
	if code, out := call(t, mux, "POST", post, tok, `{}`); code != http.StatusBadRequest || out["code"] != "needs_key" || enabled(volcSpeechID) {
		t.Fatalf("no key: %d %v", code, out)
	}
	if code, out := call(t, mux, "POST", post, tok, `{"key": "test-key-0123456789"}`); code != http.StatusOK ||
		!enabled(volcSpeechID) || !enabled(voiceExtensionID) {
		t.Fatalf("key: %d %v", code, out)
	}
	if o := speechSetupIn(t, mux, i18n.En, tok).Calls.Offer; o != nil {
		t.Fatalf("both on with the key: %+v", o)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/voice/-/enabled", tok, `{"enabled": false}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if o := speechSetupIn(t, mux, i18n.En, tok).Calls.Offer; o == nil || o.AsksKey || len(o.Steps) != 0 {
		t.Fatalf("voice off, key saved: %+v", o)
	}
	if code, out := call(t, mux, "POST", post, tok, `{}`); code != http.StatusOK || !enabled(voiceExtensionID) {
		t.Fatalf("use: %d %v", code, out)
	}
	// The old console's App ID: its token is no realtime key, so the button says to clear it first and sets nothing up.
	if code, out := putTestExtensionConfig(t, mux, "/api/v1/extensions/volc/-/config", tok, `{"config": {"advanced": {"app_id": "1234567"}}}`); code != 200 {
		t.Fatalf("app id: %d %v", code, out)
	}
	if o := speechSetupIn(t, mux, i18n.En, tok).Calls.Offer; o == nil || !o.AsksKey {
		t.Fatalf("old console: %+v", o)
	}
	if code, out := call(t, mux, "POST", post, tok, `{"key": "test-key-0123456789"}`); code != http.StatusConflict || out["code"] != "old_console" {
		t.Fatalf("old console: %d %v", code, out)
	}
}
