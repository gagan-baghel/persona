package models

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// An inherited default is not permission to resume another adapter's transcript.
// Explicit segment choices have already returned from logicalSendModel.
func (c *Component) MainDefaultExecution(ctx context.Context, machine, session string, params map[string]any) error {
	record, err := c.ModelRecord(ctx, PurposeMain)
	if err != nil {
		return err
	}
	if record.Binding == (assistantwire.ModelBinding{}) {
		return nil
	}
	launcher, _ := params["launcher"].(string)
	if launcher == "" {
		return nil
	}
	source, known := c.host.Session(ctx, machine, session)
	if !known {
		return c.host.LogicalRefusal(ctx, "unavailable")
	}
	current := AssistantKind(source.Agent)
	target := AssistantKind(c.LauncherAgent(ctx, machine, launcher))
	if current != "" && target != "" && current != target {
		return c.host.LogicalRefusal(ctx, "explicit_switch_required")
	}
	return c.host.LogicalAdapterPick(ctx, machine, source, launcher)
}
