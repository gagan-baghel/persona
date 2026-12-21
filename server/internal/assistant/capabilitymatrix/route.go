package capabilitymatrix

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Handler serves a matrix from state the caller already has. A nil or false enabled
// callback is the default-off behavior: the route is absent and snapshot is not called.
// The snapshot callback must only read known state; Handler never probes or repairs it.
func Handler(enabled func(context.Context) bool, snapshot func(context.Context) assistantwire.CapabilityMatrixSnapshot) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if enabled == nil || !enabled(r.Context()) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if snapshot == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		apierr.WriteJSON(w, Build(snapshot(r.Context())))
	}
}

// RegisterRoutes lets a future composition root expose the opt-in matrix without
// coupling this package to the assistant root or to pending state providers.
func RegisterRoutes(handle func(string, http.HandlerFunc), enabled func(context.Context) bool, snapshot func(context.Context) assistantwire.CapabilityMatrixSnapshot) {
	handle(assistantwire.RouteCapabilityMatrix, Handler(enabled, snapshot))
}
