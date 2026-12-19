package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/idleclose"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func herdrTerminalGraceMinutes(prefs Settings) int {
	if n := prefs.HerdrTerminalGraceMinutes; n != nil && *n >= 1 && *n <= 1440 {
		return *n
	}
	return 30
}

func (s *Service) terminalReclaimAllowed(ctx context.Context, machine string, q assistantwire.TerminalReclaimQuery, now time.Time) bool {
	if q.GraceSeconds <= 0 {
		return false
	}
	prefs, ok := s.savedSettings(ctx)
	if !ok || !quietOn(prefs.HerdrTerminalReclaim) {
		return false
	}
	if !q.GraceOverride && prefs.HerdrTerminalGraceMinutes != nil {
		q.GraceSeconds = int64(herdrTerminalGraceMinutes(prefs)) * 60
	}
	if q.IdleSeconds != nil && *q.IdleSeconds < q.GraceSeconds {
		return false
	}
	if q.SessionID == "" {
		return true // The node found a Persona-owned pane with no associated session.
	}
	sessionID := string(q.SessionID)
	row, listed := s.nodeSession(machine, sessionID)
	if listed && (row.State == proto.StateNeedsYou || row.State == proto.StateWorking ||
		row.Status == proto.StatusWorking || row.Status == proto.StatusBlocked || row.Starting || idleclose.HasUnresolvedCard(row)) {
		return false
	}
	ids := idleclose.CandidateIDs(sessionID, row, listed, row, listed)
	if s.sessionHasPendingInteraction(machine, ids) || s.sessionHasOpenResponsibleTodo(machine, ids) {
		return false
	}
	links := s.sessionLinks()
	for _, id := range ids {
		open, _, _, doneAt := links.Link(machine, id)
		if open || !doneAt.IsZero() && now.Unix()-doneAt.Unix() < q.GraceSeconds {
			return false
		}
		archived, _, err := s.archivedRow(ctx, machine, id)
		if err != nil || archived.ArchiveChangedAt != nil && now.Unix()-archived.ArchiveChangedAt.Unix() < q.GraceSeconds {
			return false
		}
	}
	return row.UpdatedAt.IsZero() || now.Unix()-row.UpdatedAt.Unix() >= q.GraceSeconds
}
