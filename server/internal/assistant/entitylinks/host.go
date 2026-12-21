// Package entitylinks is the assistant's flat peer entity graph, the Peer Entity Graph of
// docs/assistant/execution-pools.md ("Network device topology and extensions"): the resources (a PR, an issue, a doc, a
// branch, a commit, a link or a note), the links between sessions, resources and extensions' nodes, with the parent
// links' cycle check, kept in persona_settings under one revision; its routes under /api/v1/entities/, which show a
// token that is not a full device's no session it is not shown; and the links a session start asks for, kept all
// together or not at all. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package entitylinks

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the entity graph takes from the rest of the assistant: the platform's base and its routes, and what it
// asks of the other parts in its own words (docs/server/architecture.md "The assistant root package"). The root's
// entitylinks_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// ExtensionReader is r with the reading extension's grant in its context, when an extension's token sent it; r
	// itself otherwise.
	ExtensionReader(r *http.Request) *http.Request
	// HidesSession says whether the extension reading in ctx (ExtensionReader) is not shown session c, as the session
	// and conversation lists decide it: an assistant conversation by its own categories, another session by the space
	// it works in.
	HidesSession(ctx context.Context, c proto.Session) bool
	// TodoWriter says whether r may change the graph: a full device, or an extension's token (the hub relays an
	// extension's request only to the routes its granted scopes open).
	TodoWriter(r *http.Request) bool
}

// Component is the entity graph. It holds no state of its own: the graph is in the store, so the root makes one on
// each use.
type Component struct {
	host Host
}

// New is the entity graph on h.
func New(h Host) *Component { return &Component{host: h} }
