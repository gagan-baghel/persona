// Package larkagentmodel is an existing Lark /agent conversation following its purpose's model: before each new input
// it applies the Lark /agent purpose's binding (models.PurposeLarkAgent) when the conversation's execution stays the
// same, and otherwise queues one durable conversation switch onto the purpose's launcher, behind which the input
// waits, as every other cross-engine conversation move does. It moved out of the root package as one component
// (#7891): it reaches the rest of the assistant only through its Host, and the root reaches it only through its
// exported names. It holds no state of its own: its batches are the conversation switch book's, and which
// conversations are Lark /agent ones stays in the root, read from the origin book (larkagentmodel_wire.go).
//
//persona:layer application
package larkagentmodel

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the component takes from the rest of the assistant: the platform's base, the books it works with (the
// models, the conversation switches), and what it asks of the conversations' origins and the logical switch, each in
// its own words (docs/server/architecture.md "The assistant root package"). The root's larkagentmodel_wire.go
// implements it.
type Host interface {
	platform.Base

	// ConversationExecutionNow is what a conversation runs on now: its logical conversation's active segment once it
	// switched, else what its row says (on machine when the row names none).
	ConversationExecutionNow(machine string, row proto.Session, c *db.LogicalConversation) models.ConversationExecution
	// ConversationSwitchResolver finds a conversation on a batch item's machine (defaultMachine when it names none),
	// for a batch the manager makes itself.
	ConversationSwitchResolver(defaultMachine string) convswitch.Resolver
	// Convswitch is the conversation switch book, which holds and runs the switch this component queues.
	Convswitch() *convswitch.Component
	// HistoryWake asks the durable history's loop for a sweep now rather than at its next tick.
	HistoryWake()
	// LarkAgentConversation says whether conversation sid on machine is a Lark /agent one: its origin is the explicit
	// lark_agent origin, or the unified larkx channel's.
	LarkAgentConversation(ctx context.Context, machine string, sid string) bool
	// LarkxChannelOrigin says whether conversation sid on machine has the unified larkx channel's ordinary origin
	// (not the older explicit lark_agent one).
	LarkxChannelOrigin(ctx context.Context, machine string, sid string) bool
	// LogicalChanged drops the logical conversations' cached index after a change, so the next read loads it again.
	LogicalChanged()
	// LogicalEngine is the execution identity the node on machine resolves for launcher; ok when the launcher is
	// registered there and prepares a segment.
	LogicalEngine(ctx context.Context, machine string, launcher string) (string, bool, error)
	// LogicalSendModel keeps a switched conversation on its active segment's execution choice for a send's params p;
	// true when it handled them.
	LogicalSendModel(ctx context.Context, machine string, session string, p map[string]any) (bool, error)
	// Models is the models, which keep the purposes' bindings, the conversations' own picks and the launchers.
	Models() *models.Component
	// SegmentsEnabled says whether logical segments are switched on (PUT /api/v1/assistant/segments).
	SegmentsEnabled(ctx context.Context) bool
	// SessionEngineAgent is the agent a session row runs: an empty agent outside a runtime is Claude Code.
	SessionEngineAgent(row proto.Session) string
}

// Component is an existing Lark /agent conversation following its purpose's model, on its Host. It holds no state.
type Component struct {
	host Host
}

// New is the component on h.
func New(h Host) *Component { return &Component{host: h} }
