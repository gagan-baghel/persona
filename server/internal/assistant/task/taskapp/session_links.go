package taskapp

import (
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
)

// SwitchedLink finds the to-do link a conversation carries along when it moves to another engine (#34362). c is a
// session its machine lists and list that whole list. A switch between Claude Code and Codex starts a session with a
// new id in the same terminal; that session names the ones the conversation ran in before in its engine_history, and
// its machine stops listing them. The to-do was linked to the session that was left, so the link has to move:
// otherwise the to-do goes on following a session that no longer runs anything.
//
// todoOf is the open to-do a session of that machine works for ("" for none). row says how a session stands on a
// to-do: the source and via of its link, and removed when the user took it off by hand.
//
// from is the session whose link moves ("" when nothing moves) and todo its to-do. link says whether c is to be
// linked with from's source and via: false when c is on that to-do in its own right already (linked by hand, or
// carrying from's source and via), where only from's link is left to release. A link an automatic rule gave c first
// (its workspace, its chat, the pane mark a node hands on in a switch) is not its own right: released without its
// source handed on, a leader's or a worker's session would leave the to-do with nobody in that role.
//
// Nothing moves from a session the machine lists itself: one the user resumed as a conversation of its own, or the
// session being switched away from while the switch is under way or after it failed. Nothing moves to a session
// that works for another to-do, or that the user removed from this one.
func SwitchedLink(c proto.Session, list []proto.Session, todoOf func(session string) string,
	row func(todo, session string) (source, via string, removed bool)) (from, todo string, link bool) {
	legs := c.EngineHistory()
	if len(legs) == 0 || c.SessionID == "" || c.Status == proto.StatusOffline {
		return "", "", false
	}
	own := todoOf(c.SessionID)
	for _, leg := range slices.Backward(legs) {
		if leg.SessionID == "" || leg.SessionID == c.SessionID ||
			slices.ContainsFunc(list, func(o proto.Session) bool { return o.SessionID == leg.SessionID }) {
			continue
		}
		id := todoOf(leg.SessionID)
		if id == "" || own != "" && own != id {
			continue
		}
		source, via, removed := row(id, c.SessionID)
		if own == id {
			was, wasVia, _ := row(id, leg.SessionID)
			return leg.SessionID, id, source != "manual" && (source != was || via != wasVia)
		}
		if !removed {
			return leg.SessionID, id, true
		}
	}
	return "", "", false
}

// ChatMajority is the todo most of a chat's agents (but self) work for, when it has at least twice the agents of the
// next one; "" when none does (a tie, or too close: an agent there may well be on either).
func ChatMajority(agents map[[2]string]string, self [2]string) string {
	count := map[string]int{}
	for key, id := range agents {
		if key != self {
			count[id]++
		}
	}
	ids := make([]string, 0, len(count))
	for id := range count {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return count[ids[i]] > count[ids[j]] || count[ids[i]] == count[ids[j]] && ids[i] < ids[j]
	})
	if len(ids) == 0 || len(ids) > 1 && count[ids[0]] < 2*count[ids[1]] {
		return ""
	}
	return ids[0]
}

// AgentTitle is a session's title as a to-do's agent snapshot keeps it: without the status mark a terminal
// title starts with while the agent works or waits (Claude Code's turning quarter circle or braille dot, ✳). Nodes
// strip it from the panes they list (stripSpinner in internal/node), but an older node or another engine may not:
// compared as sent, every frame of the animation was a new title, so a working agent rewrote its todo_agents row
// and pushed {"type":"todos"} on every session list, and every app read the whole list again each time.
func AgentTitle(title string) string {
	r := []rune(strings.TrimSpace(title))
	if len(r) >= 2 && r[1] == ' ' && r[0] > unicode.MaxASCII && !unicode.IsLetter(r[0]) && !unicode.IsDigit(r[0]) {
		return strings.TrimSpace(string(r[2:]))
	}
	return string(r)
}

// RuntimeSessionBusy reports whether a session has active or queued work that must be interrupted before
// releasing its to-do link.
func RuntimeSessionBusy(c proto.Session) bool {
	return c.Status == proto.StatusWorking ||
		c.Status == proto.StatusBlocked ||
		c.Starting ||
		c.State == proto.StateWorking ||
		c.State == proto.StateNeedsYou ||
		c.BackgroundWorking ||
		c.BlockingBackgroundCount() > 0 ||
		len(c.Queued) > 0
}

// UncontrollableIdleSession: after a pane is lost, an idle read-only session has nothing to stop (#19712).
func UncontrollableIdleSession(c proto.Session) bool {
	caps := c.Capabilities
	return !c.Assistant && c.PaneID == "" && caps != nil &&
		!caps.Send && !caps.Interrupt && !caps.Terminal && !caps.Attach &&
		(caps.Close == nil || !*caps.Close) && !RuntimeSessionBusy(c)
}
