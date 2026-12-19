package urgentcall

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// The urgent calls' test hooks (#7891): the entry points only the root's integration tests take of the component,
// because they still ring through the whole Service. Each goes when the last root test that uses it moves into this
// package (docs/server/architecture.md "The assistant root package"). The names are the component's own: a hook
// production code could name by accident can never be deleted.

// RunDueSteps runs the calls' steps due by now, as one pass of Loop does, and returns when the next one is (zero: none
// known): the root's urgent-call and review-call tests move the time on without waiting for the loop.
func (c *Component) RunDueSteps(ctx context.Context, now time.Time) time.Time { return c.due(ctx, now) }

// DefaultCallSettings are the settings before the owner changed them (off), which the root's tests start from.
func DefaultCallSettings() CallSettings { return defaultSettings() }

// CountedMatters is how many of calls count toward the day's cap, which the review-call test reads.
func CountedMatters(calls []db.UrgentCall) int { return countedMatters(calls) }
