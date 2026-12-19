package source

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
)

// errNotOwners refuses owner_messages to a call that does not come from one of the owner's own conversations.
var errNotOwners = errors.New("owner_messages is only available in the owner's own assistant conversations")

// Tool is owner_messages as the assistant's kernel registers it (seam.Kernel.Tool): answered only for a call from
// one of the owner's own conversations (Host.OwnersOwn), never for a guest, a conversation that writes to other people
// or the hub's own run.
func (r *Reader) Tool() seam.Tool { return seam.NewTool(ToolName, r.answerOwners) }

// answerOwners answers a call of the tool from one of the owner's own conversations, and refuses any other.
func (r *Reader) answerOwners(ctx context.Context, args json.RawMessage) (string, error) {
	if !r.host.OwnersOwn(ctx) {
		return "", errNotOwners
	}
	return r.Answer(ctx, args)
}

// Module is owner_messages as a module of the assistant's kernel, "owner-words": it registers the tool over its host.
type Module struct{ host Host }

// NewModule is the kernel module of owner_messages over host.
func NewModule(host Host) Module { return Module{host: host} }

// Name is the module's name in the kernel.
func (Module) Name() seam.ModuleName { return seam.NewModuleName("owner-words") }

// Register registers owner_messages.
func (m Module) Register(k seam.Kernel) {
	r := New(m.host)
	k.Tool(r.Tool())
	k.Stopped(r.Close)
}
