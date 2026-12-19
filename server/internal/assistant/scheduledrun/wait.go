package scheduledrun

import (
	"context"
	"time"
)

// WaitForDeadline waits until at, or reports false when the manager's context ends first.
func WaitForDeadline(ctx context.Context, at time.Time) bool {
	timer := time.NewTimer(max(time.Until(at), 0))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
