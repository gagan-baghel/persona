package convswitch

import "context"

// The switch book's test hooks (#7891): what only the root's integration tests take of it, which run a batch
// through the whole Service and seed or read its saved state. Each goes when the last test that uses it moves into
// the component. The names are the component's own: a hook production code could name by accident can never be
// deleted.

// SwitchesKey is the persona_settings key the book's state is saved under.
const SwitchesKey = conversationSwitchesKey

// ValidateArgs trims a's fields and checks them, for a batch's status (status) or for a forward switch or a
// restore.
func ValidateArgs(a *ConversationsSwitchArgs, status bool) error { return a.validate(status) }

// SwitchSummary is what the owner confirms for items on the phone.
func SwitchSummary(items []ConversationSwitchItem, a ConversationsSwitchArgs) string {
	return conversationSwitchSummary(items, a)
}

// ExecuteSwitches plans a's batch, has confirm (nil: none) approve it, saves it in space and runs it, as the tool
// does.
func (c *Component) ExecuteSwitches(ctx context.Context, a ConversationsSwitchArgs, space string, resolve Resolver, confirm func(string) (bool, string, error)) (ConversationSwitchReport, string, error) {
	return c.executeConversationSwitches(ctx, a, space, resolve, confirm)
}

// RunSwitchItem moves item of batch one step on, as a pass of the book does.
func (c *Component) RunSwitchItem(ctx context.Context, state *ConversationSwitchState, batch *ConversationSwitchBatch, item *ConversationSwitchItem) bool {
	return c.runConversationSwitchItem(ctx, c.host.ConversationSwitch(), state, batch, item)
}

// BookIdle says whether the book settled idle: no item under way and no continuation to hand over.
func (c *Component) BookIdle() bool {
	c.conversationSwitches.mu.Lock()
	defer c.conversationSwitches.mu.Unlock()
	return c.conversationSwitches.idle
}
