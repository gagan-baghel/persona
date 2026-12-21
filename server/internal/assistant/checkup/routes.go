package checkup

import (
	"context"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	// Feature is the host's opt-in setting. An absent setting means false.
	Feature = "assistant.checkup"
	// Path is the read-only setup checkup route.
	Path = "/api/v1/assistant/checkup"
)

// Routes registers a GET handler on the authenticated Assistant router.
// enabled reads Feature for this request, so switching it off also hides an
// already registered route. A nil setting reader leaves the feature off.
func Routes(handle func(string, http.HandlerFunc), source Source, enabled func(context.Context, string) bool) {
	if source == nil || enabled == nil {
		return
	}
	handle("GET "+Path, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !enabled(r.Context(), Feature) {
			http.NotFound(w, r)
			return
		}
		device := strings.TrimSpace(r.Header.Get(assistantwire.DeviceIDHeader))
		if device == "" || r.Header.Get(assistantwire.RoleHeader) == "" || !requestrole.OwnFullDevice(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		apierr.WriteJSON(w, Assess(r.Context(), source, device, i18n.FromRequest(r)))
	})
}
