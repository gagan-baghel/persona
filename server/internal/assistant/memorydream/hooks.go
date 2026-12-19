package memorydream

import "context"

// The memory dreaming's test hooks (#7891): what only the root's integration tests take of it, since they run its
// passes through the whole Service. Each goes when the last test that uses it moves into the component. The names are
// the component's own: a hook production code could name by accident can never be deleted.

const (
	// DreamStyleCheckpointKey is the setting the style pass keeps its checkpoint and watermarks under.
	DreamStyleCheckpointKey = memoryDreamStyleKey
	// DreamStyleMaxEntities is how many entities one style pass proposes a style for at most.
	DreamStyleMaxEntities = memoryDreamStyleMaxEntities
)

// DreamPreferencesNow runs one preferences pass over the main conversation, as the loop's tick does.
func (c *Component) DreamPreferencesNow(ctx context.Context) { c.memoryDream(ctx) }

// DreamStyleNow runs one style pass over the owner's edited sends, as the loop's tick does.
func (c *Component) DreamStyleNow(ctx context.Context) { c.memoryDreamStyle(ctx) }

// DreamTickNow runs one tick of the loop: the recovery, then the two passes.
func (c *Component) DreamTickNow(ctx context.Context) { c.memoryDreamTick(ctx) }

// RecoverDreamRunsNow settles the runs a restart or a lost reply left open, as the loop does.
func (c *Component) RecoverDreamRunsNow(ctx context.Context) { c.recoverMemoryDreamRuns(ctx) }

// PrepareDreamChangeNow records change as run's intent before it is applied, as an approval does.
func (c *Component) PrepareDreamChangeNow(ctx context.Context, run Run, change Change) error {
	return c.prepareMemoryDreamChange(ctx, run, change)
}
