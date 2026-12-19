package larkagentmodel

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
)

// The component's test hooks: what only the root's tests take of it, because those tests still run it through a whole
// Service (the conversation switch rig). Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code and tests keep its unexported
// names; a hook production code could name by accident can never be deleted.

// QueueSwitch queues the one automatic switch of conversation sid on machine onto target, as a new input that needs
// another execution does. It is a method so the root's test reaches it through the Service's component without
// importing this package.
func (c *Component) QueueSwitch(ctx context.Context, machine, sid string, target models.ConversationExecution) error {
	return c.larkAgentStartSwitch(ctx, machine, sid, target)
}
