package infotag

import "context"

// The tagging's test hooks: what only the root's tests take of the component, because those tests still run the
// tagging through the whole Service (the fake hub's sessions and transcripts, the models, the track registry, the
// sends that settle a wait). Each goes when the last root test that uses it moves into this package
// (docs/server/architecture.md "The assistant root package"). The component's own code keeps its unexported names; a
// hook production code could name by accident can never be deleted.

// TurnTagTimeout is the budget a turn's tagging at its end gets (a minute), which the root's tests pass on and
// compress.
var TurnTagTimeout = &turnTimeout

// TagConversation adds cats to conversation sid's categories as tagger by (model names the model, when one did), as
// the turn's tagging does: a category the user took away comes back only when by is the user.
func (c *Component) TagConversation(ctx context.Context, sid string, cats []string, by, model string) error {
	return c.tagConversation(ctx, sid, cats, by, model)
}
