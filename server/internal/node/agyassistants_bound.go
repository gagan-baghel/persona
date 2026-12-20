package node

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The Antigravity companion lists the conversations of the last 14 days, at most 80 of them, but every conversation in
// the assistant's directory whatever its age or number: a scheduled task that starts a fresh conversation each run left
// hundreds of quiet ones on the list (520 Antigravity rows on one computer, 97% of its session list's bytes), each
// decorated on every rebuild and sent whole to the apps. The node's own lists bound the assistant's quiet conversations
// (sessions_offline.go: the last offlineWindow, the newest maxAssistantOffline), and the manager names those it needs
// listed however quiet (node.configure keep_sessions: the main conversation, the ones it replaced, scheduled tasks'
// own, those a to-do or direction holds). The same bounds apply here. A conversation left out stays readable: the
// manager reads an unlisted session through session.info.

// boundQuietAgyAssistants drops from rows the Antigravity assistant conversations that are quiet (a compaction in
// flight is not: the row shows its status from before it), not kept, and older than offlineWindow or past the newest
// maxAssistantOffline quiet ones; every other row stays, in its order.
func (n *Node) boundQuietAgyAssistants(rows []proto.Session, now time.Time) []proto.Session {
	return n.boundQuietAgyAssistantsIn(rows, now, nil)
}

// boundQuietAgyAssistantsIn uses the list pass's path resolutions and guest-directory memo (nil for fresh checks).
func (n *Node) boundQuietAgyAssistantsIn(rows []proto.Session, now time.Time, pass *codexListPass) []proto.Session {
	kept := n.keptSessions()
	var quiet []int
	for i := range rows {
		s := &rows[i]
		if s.Agent == agyAgent && !kept[s.SessionID] && quietAssistantRow(s) && n.runtimes.activeCompaction(s.SessionID) == nil &&
			n.runtimeAssistantIn(s.SessionID, pass) {
			quiet = append(quiet, i)
		}
	}
	if len(quiet) == 0 {
		return rows
	}
	slices.SortStableFunc(quiet, func(a, b int) int { return rows[b].UpdatedAt.Compare(rows[a].UpdatedAt) })
	drop := make(map[int]bool)
	for rank, i := range quiet {
		if old := now.Sub(rows[i].UpdatedAt) > offlineWindow; old || rank >= maxAssistantOffline && !n.agySwarmWorks(rows[i].SessionID) {
			drop[i] = true
		}
	}
	if len(drop) == 0 {
		return rows
	}
	j := 0
	for i := range rows {
		if drop[i] {
			continue
		}
		if j != i {
			rows[j] = rows[i]
		}
		j++
	}
	clear(rows[j:])
	return rows[:j]
}

// quietAssistantRow: nothing on the row is under way or waiting for the owner.
func quietAssistantRow(s *proto.Session) bool {
	switch s.Status {
	case proto.StatusWorking, proto.StatusBlocked:
		return false
	}
	return !s.Starting && !s.UnseenResult && s.PendingInteractions == 0 && len(s.Background) == 0 &&
		len(s.Queued) == 0 && (s.Undelivered == nil || len(*s.Undelivered) == 0)
}
