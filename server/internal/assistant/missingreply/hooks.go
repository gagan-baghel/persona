package missingreply

import "context"

// The recovery's test hooks (#7891): what only the root's tests take of the component, because those tests still drive
// the recovery through the whole Service (the fake hub's answer-again calls, the fleet's inventory and the settled
// turn). Each goes when the last root test that uses it moves into this package (docs/server/architecture.md "The
// assistant root package"). The component's own code and tests keep its unexported names; a hook production code
// could name by accident can never be deleted.

// RecheckSession runs at once the recheck of machine's conversation sid that Recheck schedules for after its turn
// settles, which the root's TestMissingReplyOnFirstInventoryAfterRestart runs on a manager that just came up.
func (c *Component) RecheckSession(ctx context.Context, machine, sid string) {
	c.recheckMissingReply(ctx, machine, sid)
}
