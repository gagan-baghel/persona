// Package availability is the assistant's availability metrics (docs/assistant/assistant.md "Availability metrics"):
// how long the owner waits for an assistant conversation's reply, what its rounds are spent on, how long system
// messages wait in its queue, who answers the cards, and what supervision costs per accepted task. It moved out of
// the root package as one component (#24055): it reaches the rest of the assistant only through its Host, and the
// root reaches it only through its exported methods. The weekly setup block's tier line reads its tier and counts its
// reviews here too (setup_suggest_tier.go, #5805).
//
//persona:layer application
package availability

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
)

// Host is what the metrics take from the rest of the assistant: the platform's base, and what they ask of the other
// parts, each the root Service's member or helper it names (docs/server/architecture.md "The assistant root
// package"). The root's availability_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes
	platform.SessionLookup

	// AssistantConversation is Service.assistantCwdConversation: machine's node lists session in the assistant's
	// directory (1 uses).
	AssistantConversation(machine string, session string) bool
	// CloseRound is Service.availRoundEnds: the round of machine's conversation session ends, and stays the
	// conversation's latest; who started it and when (1 uses).
	CloseRound(machine string, session string) (source string, started time.Time, ok bool)
	// ConversationMachine is Service.directionMachineNow (1 uses).
	ConversationMachine(ctx context.Context, id string) string
	// IsBackground is Service.isBackground (1 uses).
	IsBackground(ctx context.Context, id string) bool
	// IsLeader is Service.isLeader (1 uses).
	IsLeader(ctx context.Context, id string) bool
	// IsMain is Service.isMain (5 uses).
	IsMain(ctx context.Context, id string) bool
	// Models is Service.models (3 uses).
	Models() *models.Component
	// OpenRound is Service.availRoundOpen: the round under way in machine's conversation session, who started it and
	// when (2 uses).
	OpenRound(machine string, session string) (source string, started time.Time, open bool)
	// OpenTasks is Service.availOpenTasks: the open to-dos, -1 when they are not loaded (1 uses).
	OpenTasks() int
	// QueuedConversations is Service.availabilityQueued: the conversations with system messages waiting now (1 uses).
	QueuedConversations(ctx context.Context, now time.Time) []QueuedNow
	// RenameRound is Service.availRoundRenamed: the round of machine's new conversation session (the open one, else the
	// latest that ended) is to's when it is from's (1 uses).
	RenameRound(machine string, session string, from string, to string) bool
	// StartRound is Service.availRoundStarts (1 uses).
	StartRound(machine string, session string, source string, at time.Time)
	// TaskAsks is Service.availAsks: the acceptance book's answered task cards since a time (1 uses).
	TaskAsks(ctx context.Context, since time.Time) []TaskAsk
	// WorkEvent is Service.workEvent (6 uses).
	WorkEvent(machine string, session string, kind string, detail map[string]any)
	// WorkEvents is Service.availWorkEvents: the work events since a time; false when there is no database (1 uses).
	WorkEvents(ctx context.Context, since time.Time) ([]db.WorkEvent, bool, error)
}

// Component is the availability metrics on a Host, with the book the Service's avail field held before the move
// (#24055). A Service gets it at its first use (the root's availability_wire.go).
type Component struct {
	host Host

	book waitBook // availability.go: the inputs, the rounds' waits and the owner's messages seen
}

// New is the availability metrics on h, their book empty as the Service's was.
func New(h Host) *Component { return &Component{host: h} }
