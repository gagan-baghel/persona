package machinehandoff

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The machine handoff's test hooks (#7891): what only the root's tests take of the component, because those tests
// still move agents through the whole Service (the to-do book, the owner's to-do handoff and the fake hub's starts).
// Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant
// root package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// EnqueueForTest queues request a as the route does after its checks of the role and the body: the job's feed item,
// or the status and error the route would answer.
func (c *Component) EnqueueForTest(ctx context.Context, a assistantwire.MachineHandoffRequest) (assistantwire.FeedItem, int, error) {
	return c.enqueueMachineHandoff(ctx, a)
}

// AdvanceForTest runs one of the loop's passes over job row, on st.
func (c *Component) AdvanceForTest(ctx context.Context, st Store, row db.FeedRow) {
	c.advanceMachineHandoff(ctx, st, row)
}

// SaveStepForTest saves job as row's next step on st, as a pass does, and tells the apps when it was saved.
func (c *Component) SaveStepForTest(ctx context.Context, st Store, row *db.FeedRow, job *assistantwire.MachineHandoffJob) bool {
	return c.saveMachineHandoffStep(ctx, st, row, job)
}
