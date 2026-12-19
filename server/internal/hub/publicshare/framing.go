package publicshare

import (
	"encoding/json"
	"net/http"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/publicpage"
)

// ShareCSP is the strict Content-Security-Policy for the conversation/agent
// share viewer and its 404 responses.
var ShareCSP = publicpage.ShareViewerCSP()

// ShareHeaders applies the public-share response framing: no-store, nosniff,
// no-referrer, noindex, the viewer CSP, same-origin cross-origin policy and
// DENY framing.
func ShareHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex, noarchive, nofollow")
	w.Header().Set("Content-Security-Policy", ShareCSP)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
}

// ShareNotFound writes the canonical anonymous JSON 404 for a share.
func ShareNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(404)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": "not_found", "error": i18n.T(i18n.En, "sharing.not_found")})
}

// ShareNotFoundResponse answers an invalid share route with JSON for API/content
// negotiation requests and the branded unavailable page otherwise, choosing the
// app-origin or dedicated share-host variant.
func ShareNotFoundResponse(w http.ResponseWriter, r *http.Request, apiPath, useAppIcons bool) {
	if publicpage.WantsJSON(r, apiPath) {
		ShareNotFound(w)
		return
	}
	if useAppIcons {
		publicpage.WriteAppOriginUnavailableHTML(w, r, http.StatusNotFound)
		return
	}
	publicpage.WriteUnavailableHTML(w, r, http.StatusNotFound)
}

// ShareErrorKey maps a manager/hub share error code to its localization key,
// failing closed to the generic unavailable message.
func ShareErrorKey(code string) string {
	switch code {
	case "owner_enrollment_required":
		return "sharing.enrollment_required"
	case "source_unsupported", "source_incomplete":
		return "sharing.source_unsupported"
	case proto.CodeNodeOutdated:
		return "sharing.node_outdated"
	case devicewire.CodeMachineOffline:
		return "sharing.machine_offline"
	case "mesh_machine_unsupported":
		return "sharing.mesh_machine_unsupported"
	case "manager_owner_unbound":
		return "sharing.manager_owner_unbound"
	case "empty_after_filter":
		return "sharing.empty_after_filter"
	case "conversation_cleared":
		return "sharing.conversation_cleared"
	case "conversation_archived":
		return "sharing.conversation_archived"
	case "not_found":
		return "sharing.not_found"
	default:
		return "sharing.unavailable"
	}
}
