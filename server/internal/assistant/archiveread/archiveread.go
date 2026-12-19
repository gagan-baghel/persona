// Package archiveread holds the archived-session read-state rules and pure archive-row projections shared by the
// assistant manager (#23113). An archived session is at least read: never unread, never carrying an unseen-result cue,
// never awaiting a reply, and never "Just finished".
//
//persona:layer library
package archiveread

import (
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Settle enforces that an archived session row is at least read: never unread, never carrying an unseen-result cue,
// never awaiting a reply, and never marked "Just finished".
func Settle(row *proto.Session) {
	if row == nil || !row.Archived {
		return
	}
	if row.State == proto.StateUnread {
		row.State = proto.StateIdle
	}
	row.UnseenResult = false
	row.AwaitsReply = false
	if row.Work != nil && row.Work.JustFinished {
		w := *row.Work
		w.JustFinished = false
		row.Work = &w
	}
}

// ReceiptTime computes the monotonic, clock-skew-safe seen_at timestamp for an archived session given wall clock now,
// the session's last updated_at, and any existing seen_at receipt. ok is false when current already covers the target.
func ReceiptTime(now, updatedAt, current time.Time) (time.Time, bool) {
	target := now.UTC()
	if updatedAt.After(target) {
		target = updatedAt.UTC()
	}
	if current.After(target) {
		return current, false
	}
	return target, true
}

// ReceiptIDs returns the deduplicated session identifiers that should receive a read receipt when row is archived:
// its own SessionID, its canonical archiveID (when distinct), and any aliases it carries.
func ReceiptIDs(row proto.Session, archiveID string) []string {
	ids := make([]string, 0, 2+len(row.Aliases()))
	seen := map[string]bool{}
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	add(row.SessionID)
	add(archiveID)
	for _, alias := range row.Aliases() {
		add(alias)
	}
	return ids
}

// Snapshot keeps an archived session's identity and display metadata without stale live runtime controls.
// The source transcript remains on its computer and is read by ID.
func Snapshot(s proto.Session) proto.Session {
	preview := []rune(s.LastText)
	if len(preview) > 180 {
		preview = preview[:180]
	}
	caps := &proto.SessionCapabilities{Read: true}
	if s.Capabilities != nil {
		caps.StopCause = s.Capabilities.StopCause
		caps.Terminal = s.Capabilities.Terminal
	}
	reason := s.ReadOnlyReason
	if reason == proto.ReadOnlyAgyTerminal || reason == proto.ReadOnlyAgyTerminalBefore22853 {
		reason = "" // true only while a terminal's agy holds the conversation (node/agyexited.go, #22517)
	}
	return proto.Session{
		MachineID: s.MachineID, SessionID: s.SessionID, Title: transcript.ListTitle(s.Title),
		Cwd: s.Cwd, WorkspaceCwd: s.WorkspaceCwd, RepoRoot: s.RepoRoot, Worktree: s.Worktree, Branch: s.Branch,
		Space: s.Space,
		Agent: s.Agent, AgentLabel: s.AgentLabel, AgentName: s.AgentName,
		SourceKind: s.SourceKind, SourceThreadID: s.SourceThreadID, SourceInstanceID: s.SourceInstanceID,
		ParentThreadID: s.ParentThreadID, ParentSessionID: s.ParentSessionID, RootSessionID: s.RootSessionID, IsSubagent: s.IsSubagent,
		UpdatedAt: s.UpdatedAt, LastText: string(preview),
		ReadOnlyReason: reason,
		Status:         proto.StatusOffline, State: proto.StateOffline,
		Capabilities: caps,
	}
}

// OverlayClosed projects an archived row whose Agent was stopped and closed with a reason as offline and read-only
// while keeping its viewable terminal and node-reported stop cause.
func OverlayClosed(row *proto.Session, closedAt time.Time, readOnlyReason string, busy bool) {
	if row == nil || !row.Archived || closedAt.IsZero() || readOnlyReason == "" || busy {
		return
	}
	row.ReadOnlyReason = readOnlyReason
	row.Status, row.State = proto.StatusOffline, proto.StateOffline
	caps := &proto.SessionCapabilities{Read: true, Terminal: row.PaneID != ""}
	if current := row.Capabilities; current != nil {
		caps.Terminal = caps.Terminal || current.Terminal
		caps.StopCause = current.StopCause
	}
	row.Capabilities = caps
}

func runtimeListIDSafe(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

// AppendRuntimeListID appends the JSON key ["machine","session"] into dst when both segments are ASCII-safe.
func AppendRuntimeListID(dst []byte, machine, session string) ([]byte, bool) {
	if !runtimeListIDSafe(machine) || !runtimeListIDSafe(session) {
		return nil, false
	}
	dst = append(dst, '[', '"')
	dst = append(dst, machine...)
	dst = append(dst, '"', ',', '"')
	dst = append(dst, session...)
	dst = append(dst, '"', ']')
	return dst, true
}

// RuntimeListID returns the canonical JSON key ["machine","session"] used by archive records.
func RuntimeListID(machine, session string) string {
	if runtimeListIDSafe(machine) && runtimeListIDSafe(session) {
		return `["` + machine + `","` + session + `"]`
	}
	raw, _ := json.Marshal([2]string{machine, session})
	return string(raw)
}

// LookupRuntimeListID looks up RuntimeListID(machine, session) in m without heap-allocating on the ASCII fast path.
func LookupRuntimeListID[V any](m map[string]V, machine, session string) (V, bool) {
	var buf [128]byte
	if len(machine)+len(session)+7 <= len(buf) {
		if key, ok := AppendRuntimeListID(buf[:0], machine, session); ok {
			v, found := m[string(key)]
			return v, found
		}
	}
	v, found := m[RuntimeListID(machine, session)]
	return v, found
}
