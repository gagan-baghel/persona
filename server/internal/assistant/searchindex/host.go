// Package searchindex is the assistant's chat search (#6282, docs/protocol/protocol.md "Assistant chat search"): the
// index of every assistant conversation's messages in the manager's database, the sweep that keeps it current, a
// deleted conversation's way out of it, and GET /api/v1/assistant/search, which answers from it. It moved out of the
// root package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported methods. Emptying the index from
// the command line (`personad assistant search-reindex`) is the root's SearchReindexCommand (owndb_wire.go, which
// reads hub.json) over internal/assistant/owndb's ResetChatSearch.
//
//persona:layer application
package searchindex

import (
	"context"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the chat search index takes from the rest of the assistant: the platform's base and routes, and what it
// asks of the conversations and the deletion ledger, each as narrow as the index needs it (docs/server/architecture.md
// "The assistant root package"). The root's searchindex_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// ConversationAvailable is the error a read or a write of a conversation meets: it was deleted, or its id is one
	// the assistant refuses; nil otherwise.
	ConversationAvailable(ctx context.Context, machine string, id string) error
	// ConversationDeleted says whether the deletion ledger holds a conversation.
	ConversationDeleted(ctx context.Context, machine string, id string) (bool, error)
	// Conversations are "All chats"' conversations, the archived ones too, and the main conversation's id.
	Conversations(ctx context.Context) ([]proto.Session, string)
	// DeletionFence is the read side of the lock a deletion takes: the index holds it across a write of a
	// conversation's rows and across an answer's deletion check, so that a deletion cannot land in between.
	DeletionFence() sync.Locker
	// DeletionLedger reads the deletion ledger once and answers from it whether a conversation is deleted under any
	// of its computer's names; nil when nothing is deleted or the ledger cannot be read.
	DeletionLedger(ctx context.Context) func(machine, session string) bool
	// MachineID is the assistant's own computer, which a conversation listed without one runs on.
	MachineID(ctx context.Context) string
	// OwnerLines hands the owner's words among the rows the index just wrote of conversation c to their queue
	// (ownerwords), under the same fence.
	OwnerLines(ctx context.Context, c proto.Session, rows []db.SearchItemRow, items []proto.Item)
	// StoreDurable says whether the store is a database the to-dos are kept in: only such a store keeps the index.
	StoreDurable() bool
}

// Component is the chat search index: its Host and the index's state. The zero search is empty and ready.
type Component struct {
	host   Host
	search searchIndex
}

// New is the chat search index on h, with nothing read yet: the first sweep reads the cursors from the database.
func New(h Host) *Component { return &Component{host: h} }
