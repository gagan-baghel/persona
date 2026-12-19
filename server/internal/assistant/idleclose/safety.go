package idleclose

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// CandidateIDs returns the unique session and alias ids a guarded idle-archive request may act on. The request id is
// always first; the archived inventory row and the live node row each contribute their own id and aliases when present.
func CandidateIDs(sid string, row proto.Session, found bool, raw proto.Session, listed bool) []string {
	var ids []string
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	add(sid)
	if found {
		add(row.SessionID)
		for _, a := range row.Aliases() {
			add(a)
		}
	}
	if listed {
		add(raw.SessionID)
		for _, a := range raw.Aliases() {
			add(a)
		}
	}
	return ids
}

// HasUnresolvedCard reports a session with a pending interaction, a blocked status, or a needs-you state.
func HasUnresolvedCard(s proto.Session) bool {
	return s.PendingInteractions > 0 || s.Status == proto.StatusBlocked || s.State == proto.StateNeedsYou
}

// BusyForIdleArchive reports work that must block a guarded idle archive. It is the idle-archive composition of the
// close-busy and wake-pending rules: Busy covers the shared working/blocked/unknown and unfinished-work checks, while
// starting and the two background-work flags are archive-specific. The read-only codex wait exception inside the
// broader archive-busy rule is overridden by the unconditional blocked/needs-you term in close-busy, so it needs no
// special case here.
func BusyForIdleArchive(s proto.Session) bool {
	return Busy(s) || s.Starting || s.BackgroundWorking || s.BackgroundWaiting
}

// LiveStatusSafe requires an explicit idle or done status and forbids StateUnknown (including empty or unrecognized
// future statuses) on any live/non-offline session.
func LiveStatusSafe(s proto.Session) bool {
	if s.State == proto.StateUnknown {
		return false
	}
	return s.Status == proto.StatusIdle || s.Status == proto.StatusDone
}

// IsConfirmedOffline reports whether both the inventory row and, when listed, the live node row are a bare offline
// session with no pane or host. A listed live row that still carries a pane or host means the session is not offline.
func IsConfirmedOffline(row proto.Session, raw proto.Session, listed bool) bool {
	if row.Status != proto.StatusOffline || row.PaneID != "" || row.Host != "" {
		return false
	}
	if listed && (raw.Status != proto.StatusOffline || raw.PaneID != "" || raw.Host != "") {
		return false
	}
	return true
}

// IsExternalOrDesktop reports a session owned by an external tool (any SourceKind) or by the desktop surface.
func IsExternalOrDesktop(s proto.Session) bool {
	return s.SourceKind != "" || s.AgentSurface == transcript.SurfaceDesktop
}
