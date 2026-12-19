package archiveread

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// SessionLinks is the pure in-memory index of what the to-dos say of sessions: the ones an open to-do counts on, when
// the latest to-do of each was done, and the reviews' reviewers. The root builds it from s.todos under its lock; this
// type only answers the queries.
// The exported name is an alias so the domain-layer rule sees an unexported record (same pattern as Record).
type SessionLinks = sessionLinks

type sessionLinks struct {
	Open      map[[2]string]bool
	Done      map[[2]string]time.Time
	Reviewers map[[2]string]bool
}

// Link is what the to-dos say of machine's session.
func (l sessionLinks) Link(machine, session string) (open, onTodo, reviewer bool, lastDone time.Time) {
	key := [2]string{machine, session}
	lastDone, onTodo = l.Done[key]
	return l.Open[key], onTodo || l.Open[key], l.Reviewers[key], lastDone
}

// Row is what the to-dos say of row: of its id and of every id it is also known by (an agy conversation a to-do or a
// filing names by its pane's row, agyaliases.go). Filed is the filing book by canonical machine and session.
func (l sessionLinks) Row(machine, canonical string, c proto.Session, filed map[[2]string]bool) (open, isFiled, onTodo, reviewer bool, lastDone time.Time) {
	for _, id := range append([]string{c.SessionID}, c.Aliases()...) {
		o, t, r, d := l.Link(machine, id)
		open, onTodo, reviewer = open || o, onTodo || t, reviewer || r
		if d.After(lastDone) {
			lastDone = d
		}
		isFiled = isFiled || filed[[2]string{canonical, id}]
	}
	return open, isFiled, onTodo, reviewer, lastDone
}

// SessionClosed reports c's tab is gone: it runs in no host (no pane, no engine host), is not working or starting, and
// only its transcript is listed.
//
// The status does not say so. A closed session often reads `interrupted`, not `offline`: when a node restarts, it
// marks the offline rows Persona had started in a pane before that boot as interrupted, so the apps offer "Continue"
// (node interrupted.go), and the mark stays until a message resumes the session. The unified state has no case for
// that status, so those rows read `unknown` (agentState, fleet.go). A row can also keep the `idle` or `unknown` its
// host last said after the pane went. So `unknown` means "the host cannot tell" only while there is a host or a pane.
//
// A session another tool lists (SourceKind) never has a pane of ours: it is closed only when that tool says offline.
func SessionClosed(c proto.Session) bool {
	if c.PaneID != "" || c.Host != "" || c.Starting {
		return false
	}
	if c.Status == proto.StatusWorking || c.Status == proto.StatusBlocked || c.State == proto.StateWorking {
		return false
	}
	return c.SourceKind == "" || c.Status == proto.StatusOffline
}

// WakePending reports the manager is to act on c by itself (a wake to check, a "Continue"), or c waits on something the
// manager follows for it (the user's answer, another agent, CI, a moment's model failure).
func WakePending(c proto.Session) bool {
	return c.Work != nil && (c.Work.Phase == proto.WorkBlocked || !c.Work.WakeAt.IsZero())
}

// AutoArchivable says whether c may be archived by itself now: closed, idle for idle since its last step, since its
// latest to-do was done (lastDone) and since its archive state last changed (a session the user restored is not taken
// straight back), and none of the cases below (filed: the owner filed it under a current direction).
func AutoArchivable(c proto.Session, now time.Time, idle time.Duration, onOpenTodo, filed, onTodo, reviewer bool, lastDone time.Time) bool {
	switch {
	case idle <= 0 || c.Archived || onOpenTodo || filed || reviewer:
		return false
	case c.Assistant || c.IsSubagent || !AutoArchiveSource(c.SourceKind):
		return false
	case c.AgentSurface == transcript.SurfaceDesktop && c.SourceKind == "":
		// The Claude desktop app's offline rows (node/sessions_offline.go) say just the surface; a Codex App thread
		// says codex_history and goes like a command-line one, Persona-only, its sidebar untouched (#25286).
		return false
	case !SessionClosed(c) || c.UpdatedAt.IsZero():
		return false
	case CloseBusy(c):
		return false // working, starting, a card waiting, queued input, background work
	case WakePending(c):
		return false
	case !onTodo && c.AwaitsReply:
		return false // nobody answered what it asked, and no to-do says the matter is over
	}
	last := c.UpdatedAt
	if lastDone.After(last) {
		last = lastDone
	}
	if at := c.ArchiveChangedAt; at != nil && at.After(last) {
		last = *at
	}
	return now.Sub(last) >= idle
}

// AutoArchiveSource reports whether rows of sourceKind may archive themselves: Persona's own (none), a Codex thread the
// node reads from Codex's records, a runtime's session. Their automatic archive stays Persona's (Record.PersonaOnly).
func AutoArchiveSource(kind string) bool {
	return kind == "" || kind == "codex_history" || kind == proto.SourceRuntime
}
