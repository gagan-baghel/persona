package notifygate

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
)

// The gate's test hooks: what only the root's tests take of the component, because those tests still run it through
// the whole Service (the schedule's live rounds, the conversations' origins, the low-distraction switch). Each goes
// when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code keeps its unexported names; a hook production code could name by accident can
// never be deleted.

// OwnerSubscribedTask is the owner-subscribed scheduled or watch task session on machine is running at now, as the
// gate tells it; false when it runs none.
func (c *Component) OwnerSubscribedTask(ctx context.Context, machine, session string, now time.Time) (schedule.Task, bool) {
	return c.ownerSubscribedScheduledTask(ctx, machine, session, now)
}

// ForceForTest makes QuietModeOn answer on (true) or off (false) whatever the hub's hello and the attention mode say;
// nil goes back to them. The root's tests set it on the Service's switch (testkit_inbox_test.go's setQuietForTest).
func (q *Quiet) ForceForTest(on *bool) {
	q.mu.Lock()
	q.force = on
	q.mu.Unlock()
}
