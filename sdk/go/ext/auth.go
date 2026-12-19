package ext

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/wire"
)

type authCallbackURLKey struct{}

// AuthCallbackURL returns the optional host-provided OAuth callback URL attached to ctx during an auth.step call,
// or "" when the client did not offer one.
func AuthCallbackURL(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	v, _ := ctx.Value(authCallbackURLKey{}).(string)
	return v
}

// Auth is an extension's sign-in (manifest.auth): the hub calls auth.status, auth.step and auth.logout. Keep what
// signing in yields in the data directory (Env().Data), never in a log or an answer.
type Auth interface {
	// Status is the sign-in now, from local state only: the hub waits at most 10 seconds.
	Status(ctx context.Context) (wire.AuthStatus, error)
	// Step goes on with signing in: step "" starts over, values are the fields of the step before. A device code or
	// QR step is asked again (no values) every Interval seconds until another step or Done comes back. Extensions
	// supporting loopback_oauth may read the client's optional callback URL via AuthCallbackURL(ctx) or implement
	// AuthWithParams.
	Step(ctx context.Context, step string, values map[string]string) (wire.AuthPrompt, error)
	// Logout forgets the credentials and answers the status after.
	Logout(ctx context.Context) (wire.AuthStatus, error)
}

// AuthWithParams is an optional extension of Auth for handlers that prefer receiving the full wire.AuthStepParams
// (including CallbackURL) directly.
type AuthWithParams interface {
	Auth
	StepParams(ctx context.Context, params wire.AuthStepParams) (wire.AuthPrompt, error)
}

// AuthHandler is a's namespace: put it at Program.Namespaces["auth"].
func AuthHandler(a Auth) Handler {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "status":
			return a.Status(ctx)
		case "step":
			var p wire.AuthStepParams
			if len(params) > 0 {
				if err := json.Unmarshal(params, &p); err != nil {
					return nil, &Error{Code: "invalid", Message: err.Error()}
				}
			}
			if p.CallbackURL != "" {
				ctx = context.WithValue(ctx, authCallbackURLKey{}, p.CallbackURL)
			}
			if ap, ok := a.(AuthWithParams); ok {
				return ap.StepParams(ctx, p)
			}
			return a.Step(ctx, p.Step, p.Values)
		case "logout":
			return a.Logout(ctx)
		}
		return nil, UnknownMethod("auth." + method)
	}
}

// AuthChanged tells the hub the sign-in changed by itself (expired, signed out elsewhere): it asks Status again.
func (h *Hub) AuthChanged() error { return h.Notify("auth.changed", map[string]any{}) }
