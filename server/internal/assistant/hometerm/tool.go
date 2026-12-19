package hometerm

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// ToolName is the tool this package answers.
const ToolName = "home_terminal_read"

// Host is what home_terminal_read reads through: the assistant's shared base (platform.Base: the computers, and the
// node calls panes.list and session.screen through Call) and the two answers only the assistant has about the call.
type Host interface {
	platform.Base
	// OwnersOwn says whether the tool call in ctx comes from one of the owner's own conversations: not a guest's, none
	// that writes to other people, never the hub's own run.
	OwnersOwn(ctx context.Context) bool
	// OwnerSentTurn says whether every message of the turn calling the tool in ctx is one the owner's own app sent
	// from a full device, as the hub vouched (a later message of pictures with no words too, and a new conversation's
	// first message when it has no pictures: the hub vouches only that message's words): never an Agent's or another
	// session's message, a wake, a relay, a schedule, a watch, an extension or a channel. What it cannot tell is no.
	OwnerSentTurn(ctx context.Context) bool
}

// errNotOwners refuses a call that does not come from one of the owner's own conversations.
var errNotOwners = errors.New(ToolName + " is only available in the owner's own conversations")

// errNotOwnerTurn refuses a turn the owner did not send from a full device, or could not be shown to have sent (a new
// conversation's first message with a picture). The model passes it on, so it says what to do in plain words: a new
// message carries the id the hub vouches for, so asking again works in each case.
var errNotOwnerTurn = errors.New(ToolName + " reads the owner's terminal only when the owner asks for it in this " +
	"turn from their phone or browser, and a new conversation's first message counts only when it has no pictures. " +
	"Nothing was read: ask the owner to send the request again as a new message from the Persona app or the web.")

// answer answers a call of the tool: refused unless the conversation is the owner's own and the owner sent this turn
// from a full device, so a refused call reads nothing from any computer.
func (r reader) answer(ctx context.Context, args json.RawMessage) (string, error) {
	if !r.host.OwnersOwn(ctx) {
		return "", errNotOwners
	}
	if !r.host.OwnerSentTurn(ctx) {
		return "", errNotOwnerTurn
	}
	return r.read(ctx, args)
}

// Module is home_terminal_read as a module of the assistant's kernel, "home-terminal": it registers the tool over its
// host.
type Module struct{ host Host }

// NewModule is the kernel module of home_terminal_read over host.
func NewModule(host Host) Module { return Module{host: host} }

// Name is the module's name in the kernel.
func (Module) Name() seam.ModuleName { return seam.NewModuleName("home-terminal") }

// Register registers home_terminal_read.
func (m Module) Register(k seam.Kernel) { k.Tool(seam.NewTool(ToolName, reader{host: m.host}.answer)) }
