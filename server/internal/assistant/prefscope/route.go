package prefscope

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Routes binds the two read-only snapshot endpoints only when assistant.pref_scope is explicitly enabled. The host
// remains responsible for its ordinary owner authentication and authorization around handle.
func Routes(handle func(string, http.HandlerFunc), enabled bool) {
	if !enabled {
		return
	}
	handle(assistantwire.RouteSettingsPrefScopeResolve, handler(false))
	handle(assistantwire.RouteSettingsPrefScopeDrift, handler(true))
}

func handler(drift bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var request assistantwire.PrefScopeRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, assistantwire.PrefScopeBodyMax))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			apierr.Write(w, http.StatusBadRequest, errors.New("invalid preference scope request"))
			return
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			apierr.Write(w, http.StatusBadRequest, errors.New("expected one preference scope request"))
			return
		}
		if drift {
			items, err := Drift(true, request.Preferences)
			if err != nil {
				apierr.Write(w, http.StatusBadRequest, err)
				return
			}
			apierr.WriteJSON(w, assistantwire.PrefScopeDriftResponse{Items: items})
			return
		}
		items, err := ResolveAll(true, request.Preferences)
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		apierr.WriteJSON(w, assistantwire.PrefScopeResolveResponse{Items: items})
	}
}
