//go:build !linux && !darwin

package hub

import (
	"context"

	"github.com/nwverse/persona/server/internal/update"
)

// Other platforms' managed nodes converge over their resident update RPC.
// There is no resident exec and no SIGHUP to repeat.
func syncLocalNode(context.Context, string, serviceFinder, *update.Manifest) error { return nil }

func retryLocalNode(context.Context, string, serviceFinder, *update.Manifest) (residentHandover, error) {
	return residentHandover{}, nil
}

func startResidentHandoverWatchLoop(context.Context, string, int64, func(string, ...any)) {}
