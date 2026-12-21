package proto

import "time"

// IsUnanswerableClaudeBg reports a blocked Claude background session with no pending interaction,
// no way to answer, and no active background work, subagents, or workflows.
func (s Session) IsUnanswerableClaudeBg() bool {
	if s.SourceKind != SourceClaudeBg || s.Status != StatusBlocked || s.PendingInteractions != 0 ||
		(s.Capabilities != nil && (s.Capabilities.Terminal || s.Capabilities.Approve)) {
		return false
	}
	if s.Starting || s.State == StateWorking || s.BackgroundWorking || s.BackgroundWaiting || s.BlockingBackgroundCount() > 0 {
		return false
	}
	for _, child := range s.Subagents {
		if child.Running {
			return false
		}
	}
	for _, workflow := range s.Workflows {
		if workflow.Running {
			return false
		}
	}
	return true
}

// stillDeleted reports whether s stays out of session lists given when it was deleted on the hub: it has not run or
// been used since. Finished, seen (idle), unknown and interrupted sessions count like offline: the user asked for it
// to go, and only new work brings it back (#6433 follow-up). An unanswerable Claude background session stays hidden too.
// What counts is a turn running (working, answerable blocked), starting, an assistant conversation, a pending
// interaction, or a newer updated_at, the session's last real exchange.
func stillDeleted(s Session, at time.Time) bool {
	finished := s.Status == StatusOffline || s.Status == StatusDone || s.Status == StatusIdle ||
		s.Status == StatusUnknown || s.Status == StatusInterrupted || s.IsUnanswerableClaudeBg()
	return finished && !s.Starting && !s.Assistant && s.PendingInteractions == 0 && !s.UpdatedAt.After(at)
}

// SessionHiddenByDeletion reports whether s stays hidden by a hub deletion note at deleted[s.ConversationID()].
// Shared by the hub and managers so both apply the exact same visibility and undeletion precedence (#21216).
func SessionHiddenByDeletion(s Session, deleted map[string]time.Time) bool {
	at, ok := deleted[s.ConversationID()]
	return ok && (s.ArchiveChangedAt == nil || !s.ArchiveChangedAt.After(at)) && stillDeleted(s, at)
}
