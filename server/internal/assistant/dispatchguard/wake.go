package dispatchguard

import (
	"context"

	"github.com/nwverse/persona/server/internal/codexwake"
)

// WakeBook is retained as the dispatch-side name for the shared wake state machine.
type WakeBook = codexwake.Book

// WakeRequired decides whether a send belongs to a park/structured-wake episode.
func WakeRequired(waiting, knownPark, goalPaused bool) bool {
	return codexwake.Required(waiting, knownPark, goalPaused)
}

// WithWakeBypass keeps goal-sync RPCs out of the send barrier.
func WithWakeBypass(ctx context.Context) context.Context {
	return context.WithValue(ctx, wakeBypassKey{}, true)
}

// WakeBypassed reports whether this call is the recovery RPC itself.
func WakeBypassed(ctx context.Context) bool {
	bypass, _ := ctx.Value(wakeBypassKey{}).(bool)
	return bypass
}

type wakeBypassKey struct{}
