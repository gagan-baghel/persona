package hub

import (
	"net/http"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// This literal owner route takes precedence over the generic extension relay.
func (h *Hub) forwardHealthCatalogMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	if p := principalOf(r.Context()); p.Role != roleFull || p.Extension != "" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	owner, err := h.defaultOwnerOrErr(r.Context())
	if err != nil {
		writeErrCode(w, http.StatusServiceUnavailable, assistantwire.CodeAssistantOffline, errAssistantOffline)
		return
	}
	if named := namedManager(r); named != "" && named != owner {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h.forwardHTTP(w, r, owner)
}
