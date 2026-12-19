// Package entrysources is what writes the memory ledger and reads it for a conversation (#7891,
// docs/assistant/health.md "Memory by scene"): the owner's answers to a question card written into the ledger as
// decisions, scoped to the card's to-do, project and direction and kept for a fixed time from the card's own, with the
// answer's behavior event; and the entries tool, decisions_query (the ledger's decisions as a recall takes them, with
// the memory extension's entries) and decision_record (a model's decision and the user quotes it cites, which enter as
// inferred). It moved out of the root package as one component (docs/server/architecture.md "The assistant root
// package"): it reaches the rest of the assistant only through its Host, and the root reaches it only through its
// exported names. The ledger's own API is internal/assistant/entries; the memory recall, the guests, the leaders'
// bound projects and the to-do book stay in the root, which answers the Host.
//
//persona:layer application
package entrysources

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the ledger's sources take from the rest of the assistant (docs/server/architecture.md "The assistant
// root package"): the platform.Base methods they use (Store, Logf, Session), named here rather than embedding the
// whole base, the owner's machine, the guests and the outward readers, a card's to-do, the leaders, the ledger's list
// and the memory recall. The root's entries.go implements it.
type Host interface {
	// Store is the assistant's durable state; nil when it runs without a database (platform.Base's).
	Store() platform.Store
	// Logf writes to the assistant's log (platform.Base's).
	Logf(format string, args ...any)
	// Session is one session as its machine lists it; false when there is none (platform.Base's).
	Session(ctx context.Context, machine, id string) (proto.Session, bool)

	// OwnerMachine is the id of the owner's machine as the settings name it; "" when they name none.
	OwnerMachine(ctx context.Context) string
	// Guest says whether machine's conversation session is a guest; an error when that cannot be told.
	Guest(ctx context.Context, machine, session string) (bool, error)
	// OutwardReader says whether ctx is that of a tool call from a conversation that writes to other people.
	OutwardReader(ctx context.Context) bool
	// CardTodoScope is the to-do a card is about: todo when the card names one, else the to-do active in machine's
	// conversation session, "" when there is none. When the to-do book has it, its project, its supervisor and its
	// direction come with it; "" each when the book does not.
	CardTodoScope(ctx context.Context, todo, machine, session string) (id, project, supervisor, direction string)
	// IsLeader says whether conversation is a direction's leader.
	IsLeader(ctx context.Context, conversation string) bool
	// LeaderBoundProject is the knowledge base project a leader conversation's direction is bound to, its slug and its
	// name; "" each when it has none.
	LeaderBoundProject(ctx context.Context, session string) (slug, name string)
	// ListEntries is a page of the ledger's entries as the ledger's API lists them (entries.Component.List), personal
	// entries only when personal.
	ListEntries(ctx context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error)
	// RecallMemory is entries, read on request in conversation session, as a recall takes them.
	RecallMemory(ctx context.Context, session string, entries []proto.AssistantEntry) []proto.AssistantEntry
	// RecallExtensionMemory is the memory extension's entries a recall in machine's conversation session returns for
	// tag, under the project it resolves from project (or, without one, from the conversation): each with its id, its
	// text and its extension.
	RecallExtensionMemory(ctx context.Context, machine, session, project string, q RecallQuery) []proto.AssistantEntry
	// JournalMemory records the memory extension's entries delivered to conversation session by role in scene.
	JournalMemory(ctx context.Context, session, role, scene string, entries []proto.AssistantEntry)
}

// Component is the ledger's sources on their Host. It holds no state.
type Component struct {
	host Host
}

// New is the ledger's sources on h.
func New(h Host) *Component { return &Component{host: h} }
