// Package nativearchive is the native archive (#88, docs/integrations/codex.md, docs/protocol/protocol.md
// "session.archive"): an archive or restore the user makes in Persona is asked of the tool that owns the session too,
// what the tool answered is kept per session under the sessions.archived.native setting, a pending one is tried again
// with a backoff when its machine's session list comes in, a refusal is asked again when the node lists new evidence
// about the session, and a restore Persona makes by itself on new activity is followed. It moved out of the root
// package as one component (docs/server/architecture.md "The assistant root package"): it reaches the rest of the
// assistant only through its Host, and the root reaches it only through its exported names.
//
//persona:layer application
package nativearchive

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the native archive takes from the rest of the assistant: the store it keeps the records in, the log,
// the call to a node, the node's own listing of a session, the read receipt, and Persona's own archive records
// (docs/server/architecture.md "The assistant root package"). The root's agent_archive_native.go implements it. It
// names the platform.Base methods it uses (Store, Logf) rather than embedding the whole base.
type Host interface {
	// Store is the assistant's durable state; nil when it runs without a database.
	Store() platform.Store
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// NodeCall calls machine's node directly, its answer read into out.
	NodeCall(ctx context.Context, machine, method string, params, out any) error
	// PhysicalSession is machine's session as its node last listed it, without the manager's archive or logical
	// overlays; false when the node lists none.
	PhysicalSession(machine, session string) (proto.Session, bool)
	// RecordSessionSeenAt moves machine's session's read receipt up to at.
	RecordSessionSeenAt(ctx context.Context, machine, session string, at time.Time)
	// PersonaArchives is Persona's own archive records as they are now, read once for a whole session list.
	PersonaArchives() PersonaArchives
}

// PersonaArchives is one read of Persona's own archive records (the root's agent_archives.go), by session key
// (archiveread.RuntimeListID).
type PersonaArchives interface {
	// Lookup is key's record: the session as Persona keeps it, whether it is archived, and whether the archive is
	// Persona's alone (an automatic one, or a read-only Codex row), which its tool does not follow. ok is false when
	// Persona has no record of key.
	Lookup(key string) (s proto.Session, archived, personaOnly, ok bool)
}

// Component is the native archive on one Book. It keeps no state of its own: the root makes one on each use, on the
// Book its Service holds.
type Component struct {
	host Host
	book *Book
}

// New is the native archive on h, reading and writing b.
func New(h Host, b *Book) *Component { return &Component{host: h, book: b} }
