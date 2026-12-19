// Package feed is a conversation feed as the manager hands it out a page at a time, and what an extension's token is
// shown of it (docs/assistant/agent-work.md "Feed windows"; #10941, #12216): the page a read covers (its window, the
// cursor that continues it, the clear floor it stops at), the cards from before the window that still ask something of
// the owner, and, for an extension's token, the assistant's conversations it is shown, whether it may read a feed at
// all, and which of the feed's items, the plans they name, their digests' rows and the task cards worked out from them
// it is shown, failing closed; and the cards' history (GET /api/v1/interactions/history) with what an extension's
// token is shown of the cards. It moved out of the root package as one component (docs/server/architecture.md "The
// assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it only
// through its exported names.
//
//persona:layer application
package feed

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the feed takes from the rest of the assistant: the platform's base, and what it asks of the other
// parts in its own words (docs/server/architecture.md "The assistant root package"). The root's feed_wire.go
// implements it.
type Host interface {
	platform.Base

	// ConversationMachine is where conversation sid runs: machine when the app named one, the main conversation's
	// machine for the main one, else the computer that lists it as the assistant's, else its direction's machine when
	// offline, else the assistant's own.
	ConversationMachine(ctx context.Context, sid string, machine string) string
	// ConversationSpace is the space of conversation id ("" the assistant's own) as its note, a task leader's agent or
	// the record of its deletion tells it, and whether it could be told.
	ConversationSpace(ctx context.Context, id string) (string, bool)
	// EnsureTodosLoaded reads the to-dos into memory once; an error when they cannot be read.
	EnsureTodosLoaded(ctx context.Context) error
	// ExtensionHides says whether the extension reading in ctx is not shown what comes from space.
	ExtensionHides(ctx context.Context, space string) bool
	// ExtensionHidesConversation says whether the extension reading in ctx is not shown conversation c, by its
	// categories as a whole.
	ExtensionHidesConversation(ctx context.Context, c proto.Session) bool
	// InteractionStore is the store the cards' history is read from, nil when the manager keeps none, and machine as
	// the fleet names it (an id another computer absorbed is that computer's), else as given.
	InteractionStore(machine string) (InteractionStore, string)
	// IsAssistantRow says whether c runs in one of the manager's assistant directories, or a meeting room.
	IsAssistantRow(c proto.Session) bool
	// IsLogicalOfflineRow says whether row is an offline logical conversation's placeholder, with no directory or
	// space of its own.
	IsLogicalOfflineRow(row proto.Session) bool
	// KeptFeed is the cards of the conversation's feed the assistant keeps without a database that keep takes, in the
	// feed's order. keep runs under the feed's lock with each card, the last change of the plan its ref names (nil: no
	// plan) and whether that plan is open.
	KeptFeed(conversation string, keep func(it assistantwire.FeedItem, planAt *time.Time, planOpen bool) bool) []assistantwire.FeedItem
	// LaterTodos is the to-do each ask put off for later was made for, by the ask's id; false when the later asks cannot
	// be read.
	LaterTodos(ctx context.Context) (map[string]string, bool)
	// LogicalRowSpace is the space of an offline logical conversation's placeholder; false when it cannot be told.
	LogicalRowSpace(ctx context.Context, row proto.Session) (string, bool)
	// MachineAllowed says whether the settings allow machine for conversation id's space.
	MachineAllowed(ctx context.Context, machine string, id string) bool
	// NotedSpaces is the space noted of each of the conversations ids, by id; one noted nowhere, or not read, is left
	// out.
	NotedSpaces(ctx context.Context, ids []string) map[string]string
	// PendingInteractions are the interactions pending now, every one of them.
	PendingInteractions() []proto.Interaction
	// RoutineSessions is each routine's conversation, by the routine's id; false while the schedule cannot be read.
	RoutineSessions(ctx context.Context) (map[string]string, bool)
	// SessionTodos is, for each Agent session in want (machine, session), the to-dos it works on.
	SessionTodos(want map[[2]string]bool) map[[2]string][]string
	// Shown is items as the apps read them: task notices and plan snapshots worked out, message cards settled and
	// filed, archived cards left out.
	Shown(ctx context.Context, conversation string, items []assistantwire.FeedItem) []assistantwire.FeedItem
	// TodoOpen says whether to-do id is in memory and not done.
	TodoOpen(id string) bool
	// TodosHidden is which of the to-dos ids (and others it had to decide too) an extension's token is not shown, by
	// id; one it leaves out it did not judge.
	TodosHidden(ctx context.Context, ids []string) map[string]bool
}

// InteractionStore is a store of the cards and how each ended (db.DB): the newest of a computer's, or of one of its
// conversations', up to limit. One that also pages them back by time (interactionPager) answers the history's since,
// before and kind.
type InteractionStore interface {
	Interactions(ctx context.Context, machine, session string, limit int) ([]db.InteractionRecord, error)
}

// Component is the feed's pages, the cards' history and their scope for an extension's token. It holds no state of
// its own: everything it reads is the Host's.
type Component struct {
	host Host
}

// New is the feed on h.
func New(h Host) *Component { return &Component{host: h} }
