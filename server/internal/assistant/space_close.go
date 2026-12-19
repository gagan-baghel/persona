package assistant

import (
	"context"
	"errors"
	"net/http"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/spaceclose"
	"github.com/nwverse/persona/server/internal/proto"
)

// The space close's side of the root package (#7891, #19120, internal/assistant/spaceclose): the Service field's type,
// the route's binding, the names the rest of the package calls it by, and the Host it reaches the rest of the
// assistant through. Closing a space (docs/protocol/protocol.md "Close a space") is the component's; the archive it
// runs each Agent through, its refusals and "Archive and close" stay here (agent_archives.go, agent_archive_close.go).

// spaceCloseBook is what the space close keeps in memory: service.go's spaceCloses field, which the component reads
// and writes.
type spaceCloseBook = spaceclose.Book

// What a preview says will happen to an Agent and what happens to the workspace, under their old names: the root's
// space close tests compare the answers with them.
const (
	spaceCloseWillClose      = spaceclose.WillClose
	spaceCloseWillArchive    = spaceclose.WillArchive
	spaceCloseBlocked        = spaceclose.Blocked
	spaceCloseWorkspaceClose = spaceclose.WorkspaceClose
	spaceCloseWorkspaceKeep  = spaceclose.WorkspaceKeep
	spaceCloseWorkspaceDone  = spaceclose.WorkspaceDone
)

// spaceCloseRoutes binds the space close's route (service.go). The handler keeps the component made here, the only
// one the root makes: it holds no state but the Service's spaceCloses field, which it reads and writes on every
// request.
func (svc *Service) spaceCloseRoutes() {
	spaceclose.New(spaceCloseHost{svc}, &svc.spaceCloses, agentArchiveTimeout, archiveCloseClosed, archiveCloseNotRunning,
		archiveCloseFailed).Routes()
}

// spaceCloseHost is the space close's Host: the Service it forwards to, held in a field (platform_host.go says why).
type spaceCloseHost struct{ s *Service }

var _ spaceclose.Host = spaceCloseHost{}

func (h spaceCloseHost) Handle(pattern string, fn http.HandlerFunc) { h.s.handle(pattern, fn) }

func (h spaceCloseHost) Call(ctx context.Context, device, method string, params, out any) error {
	return h.s.call(ctx, device, method, params, out)
}

func (h spaceCloseHost) Logf(format string, args ...any) { h.s.logf(format, args...) }

func (h spaceCloseHost) MachineID(id string) (string, bool) {
	m, ok := h.s.fleetMachine(id)
	return m.ID, ok
}

func (h spaceCloseHost) ArchivedInventory(ctx context.Context, machine string) ([]proto.Session, bool, error) {
	return h.s.archivedInventory(ctx, machine)
}

func (h spaceCloseHost) AgentArchiveBusy(row proto.Session) bool { return archiveread.ArchiveBusy(row) }

func (h spaceCloseHost) AgentCloseBusy(row proto.Session) bool { return archiveread.CloseBusy(row) }

func (h spaceCloseHost) ArchiveAndClose(ctx context.Context, machine, id string) (outcome, reasonKey, detail string, err error) {
	res, err := h.s.archiveAndCloseAgentSession(ctx, machine, id)
	return res.Outcome, res.ReasonKey, res.Detail, err
}

// ArchiveRefusal reads the archive's refusal (agentArchiveError).
func (h spaceCloseHost) ArchiveRefusal(err error) (status int, code string, ok bool) {
	var refusal *agentArchiveError
	if !errors.As(err, &refusal) {
		return 0, "", false
	}
	return refusal.status, refusal.code, true
}

func (h spaceCloseHost) SetAgentArchive(ctx context.Context, machine, id string, archived bool) (proto.Session, error) {
	return h.s.setAgentArchive(ctx, machine, id, archived)
}

func (h spaceCloseHost) WriteAgentArchiveError(w http.ResponseWriter, err error) {
	h.s.writeAgentArchiveError(w, err)
}

func (h spaceCloseHost) PublishList(machine string) []proto.Session { return h.s.publishList(machine) }

func (h spaceCloseHost) RequestArchiveSource(r *http.Request, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context {
	return withArchiveSource(r.Context(), requestArchiveSource(r, kind, action))
}

func (h spaceCloseHost) EnsureArchiveSource(ctx context.Context, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context {
	if archiveSourceFrom(ctx) != nil {
		return ctx
	}
	return withArchiveSource(ctx, &proto.ArchiveSource{Kind: kind, Action: action})
}
