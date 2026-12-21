package setuproutes

import (
	"context"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/capabilitymatrix"
	"github.com/nwverse/persona/server/internal/assistant/onboarding"
	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Host is the existing assistant platform plus its route mux. Routes reads Store again for every request so replacing
// a store or changing a switch never leaves a stale adapter behind.
type Host interface {
	platform.Base
	platform.Routes
}

// Routes mounts every optional setup route once. Each feature still checks its own switch; keeping the patterns bound
// makes Service.Routes and the hub's assistantwire.Routes agree whether a feature is on or off.
func Routes(host Host, manager string, changed func(context.Context)) {
	store := &settingStore{host: host, changed: changed}
	onboardpreset.Routes(host.Handle, store)

	// prefscope's helper takes a startup bool. Bind its handlers through a per-request gate instead: false and an
	// unavailable store stay off, and changing assistant.pref_scope takes effect without rebuilding the service.
	prefscope.Routes(func(pattern string, next http.HandlerFunc) {
		host.Handle(pattern, full(func(w http.ResponseWriter, r *http.Request) {
			if !enabled(r.Context(), host.Store(), prefscope.Key) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			next(w, r)
		}))
	}, true)

	capabilitymatrix.RegisterRoutes(func(pattern string, next http.HandlerFunc) {
		host.Handle(pattern, full(next))
	}, func(ctx context.Context) bool {
		return enabled(ctx, host.Store(), capabilitymatrix.SettingKey)
	}, func(ctx context.Context) assistantwire.CapabilityMatrixSnapshot {
		return snapshot(ctx, host)
	})

	owner := assistantwire.OnboardingOwnerID(manager)
	onboarding.Routes(host.Handle, onboarding.New(store), func(*http.Request) (assistantwire.OnboardingOwnerID, bool) {
		return owner, owner != ""
	})
}

func full(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, requestrole.ErrAnswerOnly)
			return
		}
		next(w, r)
	}
}

func enabled(ctx context.Context, store platform.Store, key string) bool {
	if store == nil {
		return false
	}
	var configured bool
	found, err := store.Setting(ctx, key, &configured)
	return err == nil && found && configured
}

var errStoreUnavailable = errors.New("assistant settings store is unavailable")
