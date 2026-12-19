package commandgate

import (
	"context"

	"github.com/nwverse/persona/server/internal/proto"
)

// WriteBoundary returns the current operator configuration.
func (c *Component) WriteBoundary() proto.AssistantWriteBoundary {
	return c.Features().Boundary()
}

// MachineProfile projects the policy for the node that requested the configuration.
// Knowledge directories belong to the main assistant machine.
func (c *Component) MachineProfile(ctx context.Context, cfg proto.AssistantLark, local bool, extraDirs func(context.Context) []string) proto.AssistantLark {
	cfg.Policy = c.Policy()
	cfg.WriteBoundary = c.WriteBoundary()
	if !local {
		return ForOtherMachine(cfg)
	}
	if !cfg.WriteBoundary.IsZero() && extraDirs != nil {
		cfg.WriteBoundary.WritableRoots = append(cfg.WriteBoundary.WritableRoots, extraDirs(ctx)...)
	}
	return cfg
}
