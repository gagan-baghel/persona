package hub

import (
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func (h *Hub) forwardModelOverrideWrite(w http.ResponseWriter, r *http.Request) {
	h.forwardManagerModelWrite(w, r, assistantwire.CapabilityModelOverrideWrites)
}

// forwardModelSwitchAll relays Switch all models like the override commands: only to the Manager the request names,
// and only when that Manager says it answers it, so a client asking an older Manager gets 404 and hides the entry.
func (h *Hub) forwardModelSwitchAll(w http.ResponseWriter, r *http.Request) {
	h.forwardManagerModelWrite(w, r, assistantwire.CapabilityModelSwitchAll)
}

func (h *Hub) forwardManagerModelWrite(w http.ResponseWriter, r *http.Request, capability string) {
	if !userDeviceWrite(principalOf(r.Context())) && (!legacyAppOwner(r.Context()) || forwardedLocal(r)) {
		writeErr(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return
	}
	header := strings.TrimSpace(r.Header.Get(ManagerHeader))
	if header == "" {
		writeErr(w, http.StatusBadRequest, i18n.Err("assistant-profile.manager_required"))
		return
	}
	if query := strings.TrimSpace(r.URL.Query().Get(ManagerQuery)); query != "" && query != header {
		writeErr(w, http.StatusBadRequest, i18n.Err("assistant-profile.manager_conflict"))
		return
	}
	id, ok := h.owner(w, r, h.byRequest)
	if !ok {
		return
	}
	if h.busConnOf(id) != nil && h.busWithCapability(id, capability) == nil {
		writeErr(w, http.StatusNotFound, i18n.Err("http-status.not_found"))
		return
	}
	h.forwardSend(w, r, id)
}

// The model configuration is the assistant's (docs/assistant/model-config.md "Who owns models"): its records, the providers' keys, every
// model call, the routes of Settings › Model providers / Models and "New agent"'s pickers (assistantwire.Routes, relayed). The
// hub hands over what hub.json says about models (the hello) and what its plugins have (their providers, their voice
// models, which of them need info filtering), and asks the assistant only what its plugins need: whether info filtering can be
// called, which launchers have a gateway, and requests to a launcher's gateway sent with its key (models.usable,
// models.launchers, models.launcher_http).

// hubModels is what hub.json's machines say about models (their launchers), for the hello; the models themselves
// (ai, inbox's, kb's) are the manager's manager.json's.
func (h *Hub) hubModels() assistantwire.HubModels {
	var out assistantwire.HubModels
	for _, m := range h.machinesNow() {
		if len(m.cfg.Launchers) > 0 {
			if out.Launchers == nil {
				out.Launchers = map[string][]assistantwire.ConfiguredLauncher{}
			}
			out.Launchers[m.cfg.ID] = m.cfg.Launchers
		}
		if m.cfg.LauncherRecovery != nil {
			if out.LauncherRecovery == nil {
				out.LauncherRecovery = map[string]assistantwire.LauncherRecovery{}
			}
			out.LauncherRecovery[m.cfg.ID] = *m.cfg.LauncherRecovery
		}
	}
	return out
}
