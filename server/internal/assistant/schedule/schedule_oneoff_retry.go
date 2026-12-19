package schedule

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/scheduledrun"
)

// oneOffRetryWait is the durable payload of a one-off task's single confirmed-not-started retry
// (oneOffNotStarted). The failed run is kept so RetryStillDue can apply the same cancellation rules as the
// in-memory retry it replaces.
type oneOffRetryWait struct {
	Run ScheduleRun `json:"run"`
}

func (wait DelayedWait) scheduledRetry() *ScheduledLimitRetry {
	switch wait.Kind {
	case DelayedScheduledRetry:
		return wait.Retry
	case DelayedOneOffRetry:
		if wait.OneOff != nil {
			return &ScheduledLimitRetry{Run: wait.OneOff.Run, RunOf: wait.OneOff.Run.Of}
		}
	}
	return nil
}

func (c *Component) scheduleNotStartedRetry(run ScheduleRun) {
	delay := RunRetryDelay
	if custom := c.host.RunRetry(); custom > 0 {
		delay = custom
	}
	wait := DelayedWait{
		ID:     "oneoff_" + scheduledrun.DispatchWaitID(run.RefID, run.Due, run.At),
		Kind:   DelayedOneOffRetry,
		At:     time.Now().Add(delay).UTC(),
		OneOff: &oneOffRetryWait{Run: run},
	}
	ctx := c.host.RunCtx()
	persisted := false
	if c.store() != nil {
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.PersistScheduledRetry(writeCtx, wait)
		cancel()
		if err != nil {
			c.logf("persist scheduled retry %s: %v", run.RefID, err)
		}
		persisted = err == nil
	}
	go c.RunScheduledLimitRetry(ctx, wait, persisted)
}
