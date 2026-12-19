package suggestnext

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// The next-message suggestion's test hooks (#7891): what only the root's tests take of it, because those tests still
// run the suggestion through the whole Service (the fleet's fake hub, its session lists and model, the settings).
// Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant
// root package"). The component's own code keeps its unexported names; a hook production code could name by accident
// can never be deleted.

// OnCallEndForTest makes f see every suggestion call end: the session and its suggestion, "" for none.
func (c *Component) OnCallEndForTest(f func(machine, sid, text string)) {
	b := &c.nextSug
	b.mu.Lock()
	b.done = f
	b.mu.Unlock()
}

// ReportedStepForTest is the next step the agent's latest answer among items, of session sid on machine, offers in
// its final work record; "" for none.
func (c *Component) ReportedStepForTest(ctx context.Context, machine, sid string, items []proto.Item) string {
	return c.reportedNextStep(ctx, machine, sid, items)
}
