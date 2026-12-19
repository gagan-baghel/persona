package memorycontrols

import (
	"context"
	"errors"
	"net/http"
	"os"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

var errUnavailable = errors.New("memory quality settings are unavailable")

// Host is the narrow part of the assistant that serves and persists memory controls.
type Host interface {
	platform.Routes
	Store() platform.Store
	RunCtx() context.Context
	Logf(string, ...any)
}

// Serve loads the saved controls and registers their owner-only read and write routes.
func Serve(host Host) {
	if err := Load(host.RunCtx(), host.Store()); err != nil {
		host.Logf("memory quality controls: load settings: %v", err)
	}
	serveHTTP(host.Handle, func() Store { return host.Store() })
}

func serveHTTP(handle func(string, http.HandlerFunc), store func() Store) {
	handle(assistantwire.RouteGetMemoryQualitySettings, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		controls.Lock()
		defer controls.Unlock()
		if err := loadLocked(r.Context(), store()); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		if settings := controls.current.Load(); settings != nil {
			apierr.WriteJSON(w, *settings)
			return
		}
		// Echo the effective switches so a later full PUT preserves legacy opt-ins.
		apierr.WriteJSON(w, ParseLegacyEnv(os.Getenv).Settings())
	})
	handle(assistantwire.RoutePutMemoryQualitySettings, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		var settings assistantwire.MemoryQualitySettings
		if !apierr.ReadAdminJSON(w, r, &settings) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if err := save(r.Context(), store(), settings); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		apierr.WriteJSON(w, settings)
	})
}
