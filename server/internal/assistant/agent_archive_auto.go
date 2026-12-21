package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/proto"
)

// Archiving closed sessions by themselves (docs/assistant/todos.md "Closed sessions archive themselves", #3618). A
// finished task's agent is closed a few minutes after the task (tasks_close.go) and an idle one after half a day
// (tasks_idle.go), but the closed session stays in the lists as stopped, and the few agents that matter get lost among
// them. A closed session that has been idle for archive_closed_days, and is on no to-do or only on done ones, is
// archived with the archive the apps use (agent_archives.go): reversible, nothing is deleted, it is listed under
// Archived, and a message to it restores and resumes it as ever.
//
// Never archived (autoArchivable): a session still in a host (a pane or an engine host, whatever state the host
// reads), or working, starting or with background work; one
// with a card waiting or queued input; one the manager is to wake or continue (session_work); one linked to an open
// to-do; one the owner filed under a current direction (direction_sessions_keep.go, #11515); an assistant
// conversation; a review's reviewer; a subagent's row; a session another tool lists live (an app-server's row); the
// Claude desktop app's session, which that app's sidebar keeps whatever its age (only an archive there or the user's
// here takes it off, #3304, #8408); with no to-do, one whose last words ask the user something.
//
// A closed Codex thread (codex_history, the Codex App's too, #25286) or runtime session is archived like the rest. Every
// automatic archive is Persona's alone (personaOnly): the tool that owns it is not asked to archive it (#25036,
// internal/assistant/nativearchive), nor to restore it when the archive is lifted. Only the user's archive changes
// another tool.

const (
	// defaultArchiveClosedDays is archive_closed_days when unset; 0 turns the pass off.
	defaultArchiveClosedDays = 3
	maxArchiveClosedDays     = 3650
)

var (
	// autoArchiveEvery is how often closed sessions are looked at (the loop's own tick is taskCloseEvery).
	autoArchiveEvery = 5 * time.Minute
	// autoArchiveBatch bounds one pass: each archive is a write of the archive records and a list refresh.
	autoArchiveBatch = 20
)

// archiveClosedAfter is how long a closed session must be idle before it is archived; 0 when the pass is off.
func (s *Service) archiveClosedAfter(ctx context.Context) time.Duration {
	d := defaultArchiveClosedDays
	if v := s.settings(ctx).ArchiveClosedDays; v != nil && *v >= 0 && *v <= maxArchiveClosedDays {
		d = *v
	}
	return time.Duration(d) * 24 * time.Hour
}

// sessionLinks reads the to-dos' links into the pure archiveread index. A link that was released or dismissed no
// longer holds its session for an open to-do; for a done one it still dates the session's last use.
func (s *Service) sessionLinks() archiveread.SessionLinks {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	l := archiveread.SessionLinks{Open: map[[2]string]bool{}, Done: map[[2]string]time.Time{}, Reviewers: map[[2]string]bool{}}
	for _, t := range s.todos.todos {
		for _, a := range t.Agents {
			key := [2]string{a.MachineID, a.SessionID}
			if a.Source == sourceReview {
				l.Reviewers[key] = true
			}
			switch {
			case t.DoneAt == nil:
				if a.ReleasedAt == nil && a.DismissedAt == nil {
					l.Open[key] = true
				}
			case t.DoneAt.After(l.Done[key]):
				l.Done[key] = *t.DoneAt
			}
		}
	}
	for key := range s.todos.activeBySession { // the open to-do each agent works for, as the rest of the manager reads it
		l.Open[key] = true
	}
	return l
}

// autoArchiveCandidates are the sessions on reachable machines that may be archived now (archiveread.AutoArchivable),
// by machine and session id.
func (s *Service) autoArchiveCandidates(ctx context.Context, now time.Time) [][2]string {
	idle := s.archiveClosedAfter(ctx)
	if idle <= 0 || !s.todosLoaded() { // without the to-dos nothing says which sessions open ones count on
		return nil
	}
	links := s.sessionLinks()
	filed, err := s.directionFiledSessions(ctx, s.settings(ctx))
	if err != nil { // nor without the filing book which ones a direction holds
		s.logf("auto archive: %v", err)
		return nil
	}
	var out [][2]string
	for _, d := range s.devices(ctx) {
		if !d.Reachable {
			continue
		}
		list, err := s.sessions(ctx, d.ID)
		if err != nil {
			continue
		}
		for _, c := range list {
			open, isFiled, onTodo, reviewer, lastDone := links.Row(d.ID, s.canonical(d.ID), c, filed)
			if archiveread.AutoArchivable(c, now, idle, open, isFiled, onTodo, reviewer, lastDone) {
				out = append(out, [2]string{d.ID, c.SessionID})
			}
		}
	}
	return out
}

// archiveClosedSessions archives the closed sessions that are due, at most autoArchiveBatch of them, and answers how
// many it took. Each is looked at again as the archive sees it just before, with the to-dos and the filing book read
// anew: a message, a card, a to-do or a filing that came meanwhile keeps it.
func (s *Service) archiveClosedSessions(ctx context.Context, now time.Time) int {
	idle := s.archiveClosedAfter(ctx)
	took := 0
	changed := map[string]bool{}
	for _, key := range s.autoArchiveCandidates(ctx, now) {
		if took >= autoArchiveBatch || ctx.Err() != nil {
			break
		}
		row, err := s.agentArchiveTarget(ctx, key[0], key[1])
		if err != nil {
			continue // gone, or an assistant conversation after all
		}
		filed, err := s.directionFiledSessions(ctx, s.settings(ctx))
		if err != nil {
			break // the book could not be read: the next pass tries again
		}
		open, isFiled, onTodo, reviewer, lastDone := s.sessionLinks().Row(key[0], s.canonical(key[0]), row, filed)
		if !archiveread.AutoArchivable(row, now, idle, open, isFiled, onTodo, reviewer, lastDone) {
			continue
		}
		actx := withArchiveSource(ctx, &proto.ArchiveSource{
			Kind:   proto.ArchiveSourceAutoClosed,
			Action: proto.ArchiveActionAutoClosed,
		})
		if err := s.noteAgentArchive(actx, row, true); err != nil {
			s.logf("auto archive %s/%s: %v", row.MachineID, short(row.SessionID), err)
			break // the records could not be written: the next pass tries again
		}
		took++
		changed[row.MachineID] = true
		s.logf("auto archive: archived closed session %s/%s, idle since %s (restores on the next message)",
			row.MachineID, short(row.SessionID), row.UpdatedAt.UTC().Format(time.RFC3339))
	}
	for machine := range changed {
		s.publishList(machine)
	}
	return took
}
