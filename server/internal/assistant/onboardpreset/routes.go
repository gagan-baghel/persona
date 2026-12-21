package onboardpreset

import (
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const bodyLimit = 16 << 10

// Routes binds the catalog, preview and explicit apply handlers. The assistant
// root is not changed; its composition root can mount these when appropriate.
func Routes(bind func(string, http.HandlerFunc), store Store) {
	bind(assistantwire.RouteOnboardPresets, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		if err := available(r.Context(), store); err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, Catalog())
	})
	bind(assistantwire.RouteOnboardPresetPreview, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		request, ok := decodeRequest(w, r, store)
		if !ok {
			return
		}
		preview, err := Preview(r.Context(), store, request)
		if err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, preview)
	})
	bind(assistantwire.RouteOnboardPresetApply, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.OwnFullDevice(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		request, ok := decodeRequest(w, r, store)
		if !ok {
			return
		}
		response, err := Apply(r.Context(), store, request)
		if err != nil {
			writeError(w, err)
			return
		}
		apierr.WriteJSON(w, response)
	})
}

func decodeRequest(w http.ResponseWriter, r *http.Request, store Store) (assistantwire.OnboardPresetRequest, bool) {
	if err := available(r.Context(), store); err != nil {
		writeError(w, err)
		return assistantwire.OnboardPresetRequest{}, false
	}
	var request assistantwire.OnboardPresetRequest
	if err := reqbody.Decode(w, r, &request, bodyLimit); err != nil {
		reqbody.WriteErr(w, err, errors.New("invalid onboard preset request"))
		return assistantwire.OnboardPresetRequest{}, false
	}
	return request, true
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	if errors.Is(err, ErrInvalid) {
		status = http.StatusBadRequest
	}
	apierr.Write(w, status, err)
}
