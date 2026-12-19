package node

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A restart takes herdr's panes with it: the agents that ran in them are gone, and herdr brings one back only once a
// client attaches — which nobody does to a headless server (#1879). The conversation then just reads "Ended", and the
// only way to carry on is to dig it out of the history, which is not how the user thinks of it: they had it open.
//
// The hub keeps, per session, the pane Persona started it in (state.put, session_state.go). A session with a pane in that
// record, started before this node ran, that has no live agent now is one the restart cut off. It is listed with
// StatusInterrupted so the apps can offer "Continue" — and "Continue" is the ordinary path for a session that is not running
// (session.start with resume, herdrresume.go). Nothing is resumed on its own: a restart can land in the middle of a
// tool call, and continuing that without the user asking is not ours to do.
//
// That reasoning holds for a restart of the computer. A restart of the node alone (an update) leaves the host's server
// and every Agent in its panes running, and for its first seconds the new node knows none of them: its list of agents
// is empty until the host answers once, and a claude in a pane is left to that host to list (claudeInPane), so it is
// in no live list either. "No live agent" then only means "not looked for yet" (#25955). So a row is cut off only on
// evidence: the host its pane is in has answered this node, and no claude process has the session open.

// markInterrupted gives the offline rows the restart cut off their own status. It runs over the offline rows only, so
// a session that is running now is never marked.
func (n *Node) markInterrupted(rows []proto.Session, live map[string]bool) {
	n.markInterruptedIn(rows, live, nil)
}

// markInterruptedIn is markInterrupted reading the running claudes through pass (nil: its own read).
func (n *Node) markInterruptedIn(rows []proto.Session, live map[string]bool, pass *codexListPass) {
	var open map[string]bool // the sessions a running claude has open: read once, for the first row that gets that far
	for i := range rows {
		s := &rows[i]
		if s.Status != proto.StatusOffline || live[s.SessionID] {
			continue
		}
		st, ok := n.state.get(s.SessionID)
		if !ok || st.Pane == "" || st.StartedAt.IsZero() {
			continue // Persona never started it in a pane: it was the user's own terminal, or a conversation of its own
		}
		if !st.StartedAt.Before(n.bootAt) {
			continue // started by this node: it ended on its own, not with a restart
		}
		if st.StopCause == proto.StopTaskCompleted || st.StopCause == proto.StopExit {
			continue // stopped cleanly (completed task or normal exit), never cut off by restart
		}
		if !n.paneHostAnswered(st.Pane) {
			continue // its pane has not been looked at since this node started: not known to have stopped
		}
		if open == nil {
			open = n.openClaudeSessions(pass)
		}
		if open[s.SessionID] {
			continue // its claude still runs: the host has yet to list it, or lists the tool it runs (#1641)
		}
		s.Status = proto.StatusInterrupted
		if st.StopCause == proto.StopUnknown && ranUntilRestart(st.RanAt, n.bootAt) {
			// Seen running until shortly before this node started: the restart stopped it, not the user (#11441). The
			// assistant may resume it as after any stop that was not the user's (stop_provenance.go).
			n.state.stopped(s.SessionID, proto.StopRestart)
			n.logf("session %s: stopped by the restart (last seen running %s before it)", short(s.SessionID),
				n.bootAt.Sub(time.Unix(st.RanAt, 0)).Round(time.Second))
		}
	}
}

// paneHostAnswered: the host pane is in has answered a refresh since this node started (or since its engine was
// set), so its panes and agents are what the host said, not what a node that has yet to ask holds. A host that fails
// or times out has not answered; one that says it is not running has (refreshHosts). A pane of a host this node does
// not use, and any pane on a node that asks no host (a scoped one), has nobody to wait for.
func (n *Node) paneHostAnswered(pane string) bool {
	kind := n.hosts.Ref(pane).Kind
	if n.sessionScope != nil || n.hosts.Get(kind) == nil {
		return true
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	_, answered := n.hostAgents[kind]
	return answered
}

// openClaudeSessions is the sessions a running claude has open by its own sessions/<pid>.json, a spare one aside (it
// has no session yet). It is never nil.
func (n *Node) openClaudeSessions(pass *codexListPass) map[string]bool {
	open := map[string]bool{}
	for _, c := range n.liveClaudesIn(pass) {
		if !c.Spare && c.SessionID != "" {
			open[c.SessionID] = true
		}
	}
	return open
}

// ranUntilRestart: an Agent last seen running at ranAt (unix seconds) was still running within restartWindow of boot.
func ranUntilRestart(ranAt int64, boot time.Time) bool {
	if ranAt <= 0 || boot.IsZero() {
		return false
	}
	at := time.Unix(ranAt, 0)
	return !at.After(boot) && boot.Sub(at) <= restartWindow
}
