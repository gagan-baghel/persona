package archiveread

import (
	"strings"
	"time"

	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/proto"
)

// The exported name is an alias so the domain-layer rule sees an unexported record (the same pattern as
// idleclose.PendingAudit); composite literals, JSON and method sets work through the alias.
type Record = record

// record is one machine's durable archive record for a session: the line format of the sessions.archived setting
// (a JSON object keyed by the canonical ["machine","session"] id). The field names and tags are the persisted wire
// format and must stay byte-compatible with older stores; wrote is the in-memory archive write stamp and never
// serialized.
type record struct {
	Session       proto.Session `json:"session"`
	Archived      bool          `json:"archived"`
	ReadOnlyCodex bool          `json:"read_only_codex,omitempty"`
	ChangedAt     time.Time     `json:"changed_at"`
	// ClosedAt: "Archive and close" closed its agent then. Whatever the agent wrote while it was being closed is not
	// new activity: only activity after this moment restores the session.
	ClosedAt time.Time `json:"closed_at,omitempty"`
	// Source records who or what last changed this archive state.
	Source *proto.ArchiveSource `json:"source,omitempty"`
	// wrote is the archive's write that last changed the record (the archive book's writes), kept in memory only: 0
	// for a record as loaded, written before anything this process read.
	wrote uint64
}

// StampWrite records the archive-write generation that last changed the record. It is in-memory only.
func (r *record) StampWrite(n uint64) { r.wrote = n }

// ActiveAfter is the moment after which source activity restores the archived session. A row archived with no time of
// its own (an Antigravity CLI pane's row has none, #13710) counts activity from the archive on, not from the beginning
// of time: the conversation's own row, listed with its last change once the pane is gone, is not new activity (#14520).
func (r record) ActiveAfter() time.Time {
	at := r.Session.UpdatedAt
	if at.IsZero() {
		at = r.ChangedAt
	}
	if r.ClosedAt.After(at) {
		return r.ClosedAt
	}
	return at
}

// SessionIDOf is the machine-local key shared by archive and deletion records: the conversation id a pane's row is
// kept under.
func SessionIDOf(s proto.Session) string {
	return s.ConversationID()
}

// Active reports whether the session's observed activity restores the archived record.
//
// A just-closed confirmation can remain in a node's cached list until its next push. New work or a newer transcript
// still restores it; the old blocked snapshot cannot undo the close.
//
// mark is the archive's write count when s was read from the node's list. A row read before the record last changed
// says nothing about activity after that: a reader that read the list while the agent still worked or waited on the
// user, then waited for the archive's lock while the agent was closed and archived, would otherwise restore it for
// good (#4372). The next list read weighs it again.
func (r record) Active(s proto.Session, mark uint64) bool {
	if r.wrote > mark {
		return false
	}
	return s.UpdatedAt.After(r.ActiveAfter()) || ArchiveBusy(s) && (r.ClosedAt.IsZero() || s.Status != proto.StatusBlocked)
}

// PersonaOnly reports an automatic archive Persona owns alone: the tool that owns the session is not asked to archive
// it and is not asked to restore it when the archive is lifted (#25036).
func (r record) PersonaOnly() bool {
	return r.Archived && (r.ReadOnlyCodex || r.Source != nil && r.Source.Kind == proto.ArchiveSourceAutoClosed)
}

// ReadOnlyCodexWait reports a discovered read-only Codex app-server row that is blocked waiting but cannot be
// answered, interrupted or closed from Persona: it is the tool's own wait, not work the user can archive away.
func ReadOnlyCodexWait(s proto.Session) bool {
	caps := s.Capabilities
	return s.SourceKind == "codex_app_server" && strings.HasPrefix(s.SourceInstanceID, "discovered-") &&
		s.Status == proto.StatusBlocked && s.PendingInteractions == 0 && len(s.Queued) == 0 && s.PaneID == "" &&
		caps != nil && caps.Read && !caps.Send && !caps.Interrupt && !caps.Approve && !caps.AnswerQuestions &&
		!caps.Terminal && !caps.Attach && !caps.PluginInput && (caps.Close == nil || !*caps.Close)
}

// ArchiveBusy reports work that must block a plain archive: starting, working, background work, or a blocked state
// that is a real card rather than the read-only Codex wait exception. Awaiting the user's reply (a finished turn that
// ends with a question, #5096) is not busy: the agent is idle, and the user archiving it is the reply. "Delete chat"
// took those too, and archive replaces it.
func ArchiveBusy(s proto.Session) bool {
	if s.Starting || s.Status == proto.StatusWorking || s.State == proto.StateWorking || s.PendingInteractions > 0 {
		return true
	}
	if s.BackgroundWorking || s.BackgroundWaiting || todoruntime.BackgroundRunning(s) {
		return true
	}
	if s.Status == proto.StatusBlocked || s.State == proto.StateNeedsYou {
		return !s.IsUnanswerableClaudeBg() && !ReadOnlyCodexWait(s)
	}
	return false
}

// SplitTail splits keys by their records' Archived flag, preserving key order: restored first, archived second.
func SplitTail(records map[string]Record, keys []string) (restored, archived []string) {
	for _, key := range keys {
		if records[key].Archived {
			archived = append(archived, key)
		} else {
			restored = append(restored, key)
		}
	}
	return restored, archived
}

// ChangedAt is a record's change time as a session carries it (proto.Session.ArchiveChangedAt): nil for none.
func ChangedAt(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// NextChangedAt returns the next per-session archive generation from the previous marker and the current clock. The
// archive gate serializes callers; using the persisted previous marker keeps it strictly increasing when the wall clock
// repeats or moves backwards. now is the caller's clock reading (the root supplies time.Now).
func NextChangedAt(previous, now time.Time) time.Time {
	now = now.UTC()
	if !now.After(previous) {
		return previous.Add(time.Nanosecond)
	}
	return now
}
