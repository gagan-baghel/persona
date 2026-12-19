package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/nativearchive"
	"github.com/nwverse/persona/server/internal/proto"
)

// The native archive's side of the root package (#7891, #88, internal/assistant/nativearchive): the Service field's
// type, the component on each use, the names the rest of the package calls it by, and the Host it reaches the rest of
// the assistant through. An archive or restore the user makes in Persona (agent_archives.go) is also asked of the tool
// that owns the session; what the tool did, and the retries, are the component's.

// agentNativeBook is what the native archive keeps in memory: service.go's agentNative field, which the component
// reads and writes.
type agentNativeBook = nativearchive.Book

// The node's archive methods and the states of a session in its tool's archive, under their old names:
// agent_archive_tools.go reads nativeArchiveDone and nativeArchiveUnsupported; the rest serve the root's tests only.
const (
	deviceSessionArchive     = nativearchive.SessionArchive
	deviceSessionUnarchive   = nativearchive.SessionUnarchive
	nativeArchiveDone        = nativearchive.Done
	nativeArchivePending     = nativearchive.Pending
	nativeArchiveUnsupported = nativearchive.Unsupported
)

// nativeArchives is the Service's native archive. It holds no state but the Service's agentNative field, so each use
// makes it on that field, on a Service a test builds as a literal too.
func (svc *Service) nativeArchives() *nativearchive.Component {
	return nativearchive.New(nativearchiveHost{svc}, &svc.agentNative)
}

// nativeArchiveWanted asks the tool that owns s for archived, in the background, once Persona's own state is saved
// (agent_archives.go, agent_archive_close.go, agent_archive_idle.go).
func (svc *Service) nativeArchiveWanted(s proto.Session, archived bool) {
	svc.nativeArchives().Wanted(s, archived)
}

// nativeArchiveAsked says whether the tool was last asked to archive key's session (agent_archives.go).
func (svc *Service) nativeArchiveAsked(key string) bool { return svc.nativeArchives().Asked(key) }

// nativeArchiveAwaited waits a little for the tool's answer to an archive request; nil when nothing was asked
// (agent_archives.go, agent_archive_close.go, agent_archive_tools.go).
func (svc *Service) nativeArchiveAwaited(ctx context.Context, machine, session string) *proto.NativeArchive {
	return svc.nativeArchives().Awaited(ctx, machine, session)
}

// nativeArchiveView is what the archived list shows of the tool's archive; nil when it was never asked
// (agent_archives.go, agent_archive_tools.go).
func (svc *Service) nativeArchiveView(machine, session string) *proto.NativeArchive {
	return svc.nativeArchives().View(machine, session)
}

// nativeArchivesListed follows machine's new session list (service.go).
func (svc *Service) nativeArchivesListed(machine string) { svc.nativeArchives().Listed(machine) }

// nativearchiveHost is the native archive's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type nativearchiveHost struct{ s *Service }

var _ nativearchive.Host = nativearchiveHost{}

func (h nativearchiveHost) Store() Store { return h.s.archiveStore() }

func (h nativearchiveHost) Logf(format string, args ...any) { h.s.logf(format, args...) }

func (h nativearchiveHost) NodeCall(ctx context.Context, machine, method string, params, out any) error {
	return h.s.nodeCall(ctx, machine, method, params, out)
}

// PhysicalSession reads the physical node's cached list (physicalDevices), without the logical devices' overlay.
func (h nativearchiveHost) PhysicalSession(machine, session string) (proto.Session, bool) {
	if d := h.s.logicalHistory().PhysicalDevices(); d != nil {
		return d.Session(machine, session)
	}
	return proto.Session{}, false
}

func (h nativearchiveHost) RecordSessionSeenAt(ctx context.Context, machine, session string, at time.Time) {
	recordSessionSeenAt(h.s, ctx, machine, session, at)
}

// PersonaArchives is the archive's records as last published (agentArchiveBook.snapshot), loaded once here.
func (h nativearchiveHost) PersonaArchives() nativearchive.PersonaArchives {
	return loadedArchiveSnapshot{m: h.s.agentArchives.snapshot.Load()}
}

// loadedArchiveSnapshot is one loaded snapshot of Persona's archive records as the native archive reads them. A nil m
// (no snapshot published yet) has no record.
type loadedArchiveSnapshot struct{ m *map[string]agentArchive }

func (r loadedArchiveSnapshot) Lookup(key string) (s proto.Session, archived, personaOnly, ok bool) {
	if r.m == nil {
		return proto.Session{}, false, false, false
	}
	p, ok := (*r.m)[key]
	return p.Session, p.Archived, p.PersonaOnly(), ok
}
