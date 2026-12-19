package extmgr

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Speech setup (#23457, docs/extensions/volcengine-speech.md "Recommending it"): whether the hub can do the speech
// meetings and calls need, and, when it cannot, the service it recommends with a few steps, so the web and the phone
// say so where speech is turned on without deciding it themselves; and the offer's one button, which sets it up here.
// Meetings: the assistant's readiness (meeting_transcription_ready); the offer is the built-in Volcengine extension,
// which needs one key. Calls: a voice extension runs with an upstream; the same extension's key gives the built-in voice
// extension its Volcengine upstream (#1229), so it is offered for calls too.

// Volcengine's console pages the steps open (docs/extensions/volcengine-speech.md "Setting it up").
const (
	volcSpeechID   = "volc"
	volcConsoleURL = "https://console.volcengine.com/speech/new"
	volcKeysURL    = "https://console.volcengine.com/speech/new/setting/apikeys?projectName=default"
)

func trustedVolcSpeech(provider *extension.Extension) bool {
	return provider != nil && provider.Record.ID == volcSpeechID && provider.Problem == "" && provider.PendingBuiltin == nil &&
		provider.SpeechProvider() != nil && provider.SpeechProvider().MeetingTranscription != "" &&
		(provider.Record.Source == extension.SourceBuiltin && provider.Record.UsesPublicRuntime() || provider.Record.TrustedBuiltin())
}

// How long the meetings setup waits for the program it just turned on (its key is checked by the running program), and
// then for the assistant to find the hub ready with it.
var (
	speechSetupStartWait = 30 * time.Second
	speechSetupReadyWait = 5 * time.Second
)

// speechSetupRoutes registers the routes on the manager's API mux. The patterns are literals so the hub's route-scope
// scan reads them; their scope is "-" (full credentials only). Neither is a kept route: while the manager is away,
// clients show what they showed before (no offer).
func (h *Manager) speechSetupRoutes(api *http.ServeMux) {
	api.HandleFunc("GET /api/v1/extensions/-/speech-setup", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, h.speechSetup(r.Context(), h.requestLang(r)))
	})
	api.HandleFunc("POST /api/v1/extensions/-/speech-setup/meetings", h.setUpMeetingsSpeech)
	api.HandleFunc("POST /api/v1/extensions/-/speech-setup/calls", h.setUpCallsSpeech)
}

// speechSetup is the answer in language l.
func (h *Manager) speechSetup(ctx context.Context, l i18n.Lang) extwire.SpeechSetup {
	out := extwire.SpeechSetup{}
	ps := h.extensions
	if ps == nil || ps.reg == nil {
		return out
	}
	ctx = i18n.With(ctx, l)
	for _, p := range ps.reg.List() {
		if !p.Record.Enabled || p.Full == nil {
			continue
		}
		if v := ps.summaryView(ctx, p); v.Kind == "voice" && (v.Status == host.StateRunning || v.Status == host.StateStopped) {
			out.Calls.Ready = true
			break
		}
	}
	if !out.Calls.Ready {
		out.Calls.Offer = h.volcCallsOffer(ctx, l)
	}
	choice, known := h.meetingChoice(ctx)
	out.Meetings.Ready = known && choice.Ready
	if !out.Meetings.Ready && known {
		out.Meetings.Offer = h.volcMeetingsOffer(ctx, choice, l)
	}
	return out
}

// meetingChoice is the assistant's meeting transcription choice and whether it transcribes now; not known while the
// assistant does not answer.
func (h *Manager) meetingChoice(ctx context.Context) (assistantwire.MeetingTranscriptionChoice, bool) {
	res, err := buswire.Call(ctx, assistantCaller(h.callAssistant), assistantwire.MeetingTranscriptionChoiceMethod, assistantwire.MeetingTranscriptionChoose{})
	return res, err == nil
}

// volcMeetingsOffer is what the built-in Volcengine extension offers meetings the hub cannot transcribe now: the steps
// and a key while it has none, a button that turns it on for meetings while it has a key and meetings use another
// service, and nothing once meetings use it with a key (then it is set up but failing, and the meeting's own words say
// why) or without the extension in this build.
func (h *Manager) volcMeetingsOffer(ctx context.Context, choice assistantwire.MeetingTranscriptionChoice, l i18n.Lang) *extwire.SpeechSetupOffer {
	ps := h.extensions
	p := ps.reg.SnapshotExact(volcSpeechID)
	if !trustedVolcSpeech(p) {
		return nil
	}
	keyed := ps.reg.SecretsSet(ctx, p)[p.SpeechProvider().Credential]
	if keyed && p.Record.Enabled && choice.Extension == p.Record.ID+"/"+p.SpeechProvider().MeetingTranscription {
		return nil
	}
	t := func(key string) string { return i18n.T(l, "hub-volc_extension.setup_"+key) }
	offer := &extwire.SpeechSetupOffer{Extension: wireids.ExtensionID(p.Record.ID), Name: volcName(p, l), Title: t("meetings_title"),
		Note: t("meetings_note"), Steps: []extwire.SpeechSetupStep{}}
	if keyed {
		offer.Summary, offer.Action = t("meetings_use_summary"), t("action_use")
		return offer
	}
	offer.Summary, offer.Action, offer.AsksKey, offer.KeyTitle = t("meetings_summary"), t("action_key"), true, t("key")
	offer.Steps = []extwire.SpeechSetupStep{
		{Title: t("step_service_title"), Description: t("step_service_description"), URL: volcConsoleURL, LinkLabel: t("step_service_link")},
		{Title: t("step_key_title"), Description: t("step_key_description"), URL: volcKeysURL, LinkLabel: t("step_key_link")},
		{Title: t("step_paste_title"), Description: t("step_paste_description")},
	}
	return offer
}

// volcCallsOffer is what the built-in Volcengine extension offers calls while no voice extension can take one: the
// steps and a key while it has no new-console key, a button that turns it and the built-in voice extension on while it
// has one, and nothing once both are on with it (then it is set up but failing) or without either in this build.
func (h *Manager) volcCallsOffer(ctx context.Context, l i18n.Lang) *extwire.SpeechSetupOffer {
	ps := h.extensions
	p, vp := ps.reg.SnapshotExact(volcSpeechID), ps.reg.Get(ps.voiceID)
	if !trustedVolcSpeech(p) || !ps.isVoice(vp) || vp.Problem != "" {
		return nil
	}
	keyed := ps.reg.SecretsSet(ctx, p)[p.SpeechProvider().Credential] && !volcOldConsole(ps.reg.Config(p))
	if keyed && p.Record.Enabled && vp.Record.Enabled {
		return nil
	}
	t := func(key string) string { return i18n.T(l, "hub-volc_extension.setup_"+key) }
	offer := &extwire.SpeechSetupOffer{Extension: wireids.ExtensionID(p.Record.ID), Name: volcName(p, l), Title: t("calls_title"),
		Note: t("calls_note"), Steps: []extwire.SpeechSetupStep{}}
	if keyed {
		offer.Summary, offer.Action = t("calls_use_summary"), t("action_use")
		return offer
	}
	offer.Summary, offer.Action, offer.AsksKey, offer.KeyTitle = t("calls_summary"), t("action_key"), true, t("key")
	offer.Steps = []extwire.SpeechSetupStep{
		{Title: t("step_service_title"), Description: t("step_service_description"), URL: volcConsoleURL, LinkLabel: t("step_service_link")},
		{Title: t("step_key_title"), Description: t("step_key_description"), URL: volcKeysURL, LinkLabel: t("step_key_link")},
		{Title: t("step_paste_title"), Description: t("step_paste_calls_description")},
	}
	return offer
}

// volcName is the extension's name in l.
func volcName(p *extension.Extension, l i18n.Lang) string {
	return p.L10n.Name(l, p.Full.Name)
}

func (h *Manager) prepareSpeech(w http.ResponseWriter, r *http.Request, p *extension.Extension, key string) *extension.Extension {
	ctx, ps := r.Context(), h.extensions
	if key == "" && !ps.reg.SecretsSet(ctx, p)[p.SpeechProvider().Credential] {
		writeExtensionResponseError(w, r, http.StatusBadRequest, "needs_key", i18n.Err("hub-volc_extension.setup_needs_key"))
		return nil
	}
	if !p.Record.Enabled {
		if _, ok := h.switchExtension(w, r, p, true, false, actor(r)); !ok {
			return nil
		}
		current := ps.reg.SnapshotExact(p.Record.ID)
		if !trustedVolcSpeech(current) || current.Full != p.Full {
			writeExtensionResponseErr(w, r, http.StatusConflict, extension.ErrSettingsMoved)
			return nil
		}
		p = current
	}
	if key != "" {
		if !h.waitHealthy(ctx, p.Record.ID, speechSetupStartWait) {
			writeExtensionResponseError(w, r, http.StatusServiceUnavailable, "starting", i18n.Err("hub-volc_extension.setup_starting"))
			return nil
		}
		if err := ps.reg.SetSpeechCredential(ctx, p, key, actor(r)); err != nil {
			if writeSettingsCheckError(w, r, err) {
				return nil
			}
			writeExtensionResponseError(w, r, http.StatusBadRequest, "invalid_secret", err)
			return nil
		}
	}
	return p
}

// setUpMeetingsSpeech answers POST /api/v1/extensions/-/speech-setup/meetings {key?}: the offer's button. It turns the
// built-in Volcengine extension on when it is off, saves the key when one is given (checked on the service first, as
// Settings saves it: a refused key is not saved, and the words say what to do), and makes it the meeting transcription
// choice (new meetings transcribe on the hub). The offer said so in its note, so this asks nothing more; the
// extension's Use for Meeting Transcription switch turns it off again. It answers SpeechSetup as it then is.
func (h *Manager) setUpMeetingsSpeech(w http.ResponseWriter, r *http.Request) {
	if principalOf(r.Context()).Role != roleFull {
		writeExtensionResponseErr(w, r, http.StatusForbidden, i18n.ErrEnglish("extension-status.read_only_device"))
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if !readExtensionJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	ps := h.extensions
	var p *extension.Extension
	if ps != nil && ps.reg != nil {
		p = ps.reg.SnapshotExact(volcSpeechID)
	}
	if ps == nil || !trustedVolcSpeech(p) {
		writeExtensionResponseError(w, r, http.StatusNotFound, "not_found", i18n.Err("hub-volc_extension.setup_unavailable"))
		return
	}
	if p = h.prepareSpeech(w, r, p, in.Key); p == nil {
		return
	}
	on := true
	if _, err := ps.meetingTranscription(ctx, p, &on); err != nil {
		writeExtensionResponseError(w, r, http.StatusServiceUnavailable, "assistant_unavailable", err)
		return
	}
	h.logf("plugin %s: set up for meetings by %s", p.Record.ID, actor(r))
	for end := time.Now().Add(speechSetupReadyWait); time.Now().Before(end); {
		if c, ok := h.meetingChoice(ctx); ok && c.Ready || ctx.Err() != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	writeJSON(w, h.speechSetup(ctx, h.requestLang(r)))
}

// setUpCallsSpeech answers POST /api/v1/extensions/-/speech-setup/calls {key?}: the calls offer's button. It turns the
// built-in Volcengine extension on when it is off and saves the key when one is given (checked first, as Settings saves
// it), then turns the built-in voice extension on, which takes that key as its upstream (#1229). It waits a little for
// the voice extension to run, then answers SpeechSetup as it is.
func (h *Manager) setUpCallsSpeech(w http.ResponseWriter, r *http.Request) {
	if principalOf(r.Context()).Role != roleFull {
		writeExtensionResponseErr(w, r, http.StatusForbidden, i18n.ErrEnglish("extension-status.read_only_device"))
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if !readExtensionJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	ps := h.extensions
	var p, vp *extension.Extension
	if ps != nil && ps.reg != nil {
		p, vp = ps.reg.SnapshotExact(volcSpeechID), ps.reg.Get(ps.voiceID)
	}
	if ps == nil || !trustedVolcSpeech(p) || !ps.isVoice(vp) || vp.Problem != "" {
		writeExtensionResponseError(w, r, http.StatusNotFound, "not_found", i18n.Err("hub-volc_extension.setup_unavailable"))
		return
	}
	// The old console's App ID makes the key its Access Token, which the realtime dialogue does not take (#1229): the
	// owner clears it in the extension's settings first, which this route does not do for them.
	if volcOldConsole(ps.reg.Config(p)) {
		writeExtensionResponseError(w, r, http.StatusConflict, "old_console", i18n.Err("hub-volc_extension.setup_old_console"))
		return
	}
	if p = h.prepareSpeech(w, r, p, in.Key); p == nil {
		return
	}
	if vp = ps.reg.Get(ps.voiceID); !vp.Record.Enabled {
		if _, ok := h.switchExtension(w, r, vp, true, false, actor(r)); !ok {
			return
		}
	}
	h.logf("plugin %s: set up for calls by %s", p.Record.ID, actor(r))
	for end := time.Now().Add(speechSetupReadyWait); time.Now().Before(end) && ctx.Err() == nil; {
		if h.speechSetup(ctx, h.requestLang(r)).Calls.Ready {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	writeJSON(w, h.speechSetup(ctx, h.requestLang(r)))
}

// waitHealthy waits up to d for extension id's program to run and answer.
func (h *Manager) waitHealthy(ctx context.Context, id string, d time.Duration) bool {
	for end := time.Now().Add(d); ; {
		if hp := h.extensions.get(id); hp != nil && hp.proc != nil && hp.healthy(ctx) {
			return true
		}
		if time.Now().After(end) || ctx.Err() != nil {
			return false
		}
		time.Sleep(200 * time.Millisecond)
	}
}
