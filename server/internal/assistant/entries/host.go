// Package entries is the memory ledger's API (#7891, docs/assistant/health.md "Memory by scene"): the owner's list of
// the ledger's entries and an extension's list, filtered by its trust and category grants (scene 6, #13548), on GET
// /api/v1/assistant/entries and in the assistant.entries.list RPC answer; the owner's wrong mark on POST
// /api/v1/assistant/entries/{id}/wrong and its change notice to the hub; an extension's memory deliveries
// (assistant.memory_deliveries.list); the hub's live read grant; and the same-machine proof a personal read takes. It
// moved out of the root package as one component (docs/server/architecture.md "The assistant root package"): it
// reaches the rest of the assistant only through its Host, and the root reaches it only through its exported names.
// The extension trust and its rules stay in the root (extension_trust.go); the card decisions and the entries tool
// are internal/assistant/entrysources.
//
//persona:layer application
package entries

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the ledger's API takes from the rest of the assistant (docs/server/architecture.md "The assistant root
// package"): the routes, the platform.Base methods it uses (Store, Logf), named here rather than embedding the whole
// base, the owner's machine, the hub, the reading extension's context and its filter. The root's entries.go
// implements it.
type Host interface {
	// Handle binds an HTTP route on the assistant's mux.
	Handle(pattern string, fn http.HandlerFunc)
	// Store is the assistant's durable state; nil when it runs without a database (platform.Base's).
	Store() platform.Store
	// Logf writes to the assistant's log (platform.Base's).
	Logf(format string, args ...any)

	// OwnerMachine is the id of the owner's machine as the settings name it; "" when they name none.
	OwnerMachine(ctx context.Context) string
	// Hub is the hub the assistant reports to, as it is now.
	Hub() ports.Hub
	// WithExtensionReader is ctx naming ext as the extension that reads.
	WithExtensionReader(ctx context.Context, ext string) context.Context
	// ExtensionHidesEntry is the filter of one listing for the extension ctx names (none: a third party's with no
	// grant): true for an entry its trust and category grants keep from it. It reads the grant when it is made and
	// each origin space's track use once, at the first entry from that space.
	ExtensionHidesEntry(ctx context.Context) func(proto.AssistantEntry) bool
}

// Component is the ledger's API on its Host.
type Component struct {
	host Host
	// dial reaches the node on this machine through the same user's socket; nil is nodeclient.DialInterruptible.
	dial func(context.Context, any) ([]byte, error)
}

// New is the ledger's API on h.
func New(h Host) *Component { return &Component{host: h} }
