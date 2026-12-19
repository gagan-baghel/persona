package mcpwaitreport

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// The hooks the root's MCP wait tests (mcp_wait_test.go) read the reporter through while they drive mcp.call and
// computer.elicit on a whole Service. They are methods of Calls so the tests reach them through the Service's field.

// PushWait pushes kind on ctx's live call, as a card the call raised does, and returns its restore.
func (c *Calls) PushWait(ctx context.Context, kind proto.MCPWaitKind) func() {
	return pushMCPWait(ctx, kind)
}

// HasReporter says whether ctx carries a live call's reporter.
func (c *Calls) HasReporter(ctx context.Context) bool { return mcpWaitFrom(ctx) != nil }

// HasCall says whether callID is still a live call.
func (c *Calls) HasCall(callID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.m[callID]
	return ok
}
