// Package spaceclose closes a whole space (#19120, docs/protocol/protocol.md "Close a space"): a preview of what would
// happen to each of its Agents and to its herdr workspace, a confirmation that archives and closes each Agent the way
// "Archive and close" does one and then closes the workspace, and an undo that restores what the close archived. It
// moved out of the root package as one component (docs/server/architecture.md "The assistant root package"): it
// reaches the rest of the assistant only through its Host, and the root reaches it only through its exported names.
// The archive itself, its refusals and its archive-and-close stay in the root (agent_archives.go,
// agent_archive_close.go).
//
//persona:layer application
package spaceclose

import (
	"context"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what the space close takes from the rest of the assistant (docs/server/architecture.md "The assistant root
// package"): the route, the machine and its list as the archive sees it, the archive's own rules and operations, and
// the platform.Base methods it uses (Call, Logf), named here rather than embedding the whole base. The root's
// space_close.go implements it.
type Host interface {
	// Handle binds an HTTP route on the assistant's mux.
	Handle(pattern string, fn http.HandlerFunc)
	// Call is a device.call to one of the user's machines, its answer read into out (nil: not read).
	Call(ctx context.Context, device, method string, params, out any) error
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// MachineID is the id of the user's machine id names; false when the fleet has none.
	MachineID(id string) (string, bool)
	// ArchivedInventory is machine's list as the archive sees it: its sessions with Persona's archive records applied.
	ArchivedInventory(ctx context.Context, machine string) ([]proto.Session, bool, error)
	// AgentArchiveBusy says that archiving the session now would cut off work it runs (subagents, workflows).
	AgentArchiveBusy(row proto.Session) bool
	// AgentCloseBusy says that closing the session's agent now would cut off work, or something it runs the user may
	// be using ("Archive and close" refuses it).
	AgentCloseBusy(row proto.Session) bool
	// ArchiveAndClose archives machine's session id and closes its agent, as "Archive and close" does: the close's
	// outcome, an i18n key saying why it is still open ("" when it closed or was not running) and the node's own
	// words. An error is a refusal (ArchiveRefusal) or a storage failure, and nothing changed.
	ArchiveAndClose(ctx context.Context, machine, id string) (outcome, reasonKey, detail string, err error)
	// ArchiveRefusal is the HTTP status and code of err when it is the archive's refusal; ok is false for any other
	// error, nil included.
	ArchiveRefusal(err error) (status int, code string, ok bool)
	// SetAgentArchive archives (or restores) machine's session id, as the apps' archive routes do.
	SetAgentArchive(ctx context.Context, machine, id string, archived bool) (proto.Session, error)
	// WriteAgentArchiveError answers an archive operation's error: its refusal, else a storage failure.
	WriteAgentArchiveError(w http.ResponseWriter, err error)
	// PublishList reports machine's list to the apps again.
	PublishList(machine string) []proto.Session
	// RequestArchiveSource is r's context carrying the archive's source: kind and action, with the client and the
	// device r names.
	RequestArchiveSource(r *http.Request, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context
	// EnsureArchiveSource is ctx carrying kind and action as the archive's source when it carries none yet.
	EnsureArchiveSource(ctx context.Context, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context
}

// Component is the space close on one Book. It keeps no state of its own: the root makes one when it binds the route,
// on the Book its Service holds.
type Component struct {
	host Host
	book *Book
	// archiveTimeout bounds one read of a machine's list (the root's agentArchiveTimeout).
	archiveTimeout time.Duration
	// closed, notRunning and failed are the archive-and-close outcomes the space close reads and answers (the root's
	// archiveCloseClosed, archiveCloseNotRunning and archiveCloseFailed).
	closed, notRunning, failed string
}

// New is the space close on h, keeping its tokens in b. archiveTimeout bounds one read of a machine's list; closed,
// notRunning and failed are ArchiveAndClose's outcomes for an agent it closed, one that was not running, and a close
// that failed.
func New(h Host, b *Book, archiveTimeout time.Duration, closed, notRunning, failed string) *Component {
	return &Component{host: h, book: b, archiveTimeout: archiveTimeout, closed: closed, notRunning: notRunning, failed: failed}
}
