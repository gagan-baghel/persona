package taint

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// What the node reports of a conversation's turns (its session.turn event, nodeproto.EventSessionTurn), for the
// runtimes that say which message a turn runs (headless Claude Code's command_lifecycle): a turn opens with a message,
// or a running turn takes one in, and the turn ends. A runtime that runs queued input as turns of their own, one after
// the other, runs an input queued ahead of a third-party message (the owner's message, a scheduled wake) first, and
// that turn's start takes the head of the line, the message's mark. Once the node reports a conversation's turns, the
// end of a turn that took a mark no report gave it hands the mark back to the head of the line, once: no report said
// the turn ran the message. The report of the message's own turn gives the mark to that turn, from the line, from a
// turn the list showed taking it, or from a turn that ended with it before the message ran; the turn keeps it until
// the node reports the turn's end, or the next turn it opens. A list's edge, which may be older than the report, does
// not end it. With no report (a node from before it, a runtime that does not say) the marks move as taint.go says.

// nodeKey names message id in a turn the node runs in session on machine.
type nodeKey struct{ machine, session, id string }

func (k nodeKey) before(o nodeKey) bool {
	return k.session < o.session || k.session == o.session && (k.machine < o.machine || k.machine == o.machine && k.id < o.id)
}

// NoteNodeTurnJSON records the node's session.turn event p on machine (NoteNodeTurn); one that cannot be read, or
// names no conversation, moves nothing.
func (e *Tracker) NoteNodeTurnJSON(machine string, p json.RawMessage) {
	var r struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id"`
		OnceID      string `json:"once_id"`
		Joined      bool   `json:"joined"`
		Ended       bool   `json:"ended"`
	}
	if json.Unmarshal(p, &r) != nil {
		return
	}
	id := strings.TrimSpace(r.ClientMsgID)
	if id == "" {
		id = strings.TrimSpace(r.OnceID) // a relay's, as turnMessageID names it
	}
	e.NoteNodeTurn(machine, r.SessionID, id, !r.Joined && !r.Ended, r.Ended)
}

// NoteNodeTurn records the node's report of the turn it runs in session on machine: ended, that turn ended; else it
// runs message id ("": an input with none), opened: the turn opens with it, so the turn the node ran before ended,
// and otherwise the running turn took it in. The message's mark becomes that turn's, wherever it was.
func (e *Tracker) NoteNodeTurn(machine, session, id string, opened, ended bool) {
	machine, session, id = strings.TrimSpace(machine), strings.TrimSpace(session), strings.TrimSpace(id)
	if e == nil || session == "" {
		return
	}
	now := e.nowUTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	if !ended { // a runtime that names no turn's start may still report its ends: it does not say which turn ran what
		if e.extDataReports == nil {
			e.extDataReports = map[string]time.Time{}
		}
		if len(e.extDataReports) >= maxExternalDataMarks {
			pruneOldest(e.extDataReports, now)
		}
		e.extDataReports[reportKey(externalDataKey{machine: machine, session: session})] = now
	}
	if opened || ended {
		e.endNodeTurnLocked(machine, session, now)
	}
	if ended || id == "" {
		return
	}
	if _, _, ok := e.nodeMarkLocked(machine, session, id); ok {
		return
	}
	var m externalDataMark
	line := e.extDataLines[session]
	if i := lineIndex(line, machine, id); i >= 0 {
		m = line[i]
		e.setLineLocked(session, slices.Delete(line, i, i+1), now)
	} else if k, taken, ok := e.takenMarkLocked(machine, session, id); ok {
		m = taken
		delete(e.extDataTaken, k)
	} else if ran := (ranKey{session: session, id: id}); e.ranLocked(session, id, machine, now) {
		m = e.extDataRan[ran] // a turn that ended took it before the message ran
		delete(e.extDataRan, ran)
	} else {
		return
	}
	m.machine, m.wait, m.at = machine, 0, now // the turn runs it from now on
	e.extDataNode = putTurnMark(e.extDataNode, nodeKey{machine: machine, session: session, id: id}, m, now)
}

// endNodeTurnLocked ends the marks of the messages the turn the node ran in session on machine took; each message is
// remembered as run (ranLocked), as a turn end the list shows remembers it.
func (e *Tracker) endNodeTurnLocked(machine, session string, now time.Time) {
	for k, m := range e.extDataNode {
		if k.session == session && k.machine == machine {
			m.at = now
			e.extDataRan = putTurnMark(e.extDataRan, ranKey{session: session, id: k.id}, m, now)
			delete(e.extDataNode, k)
		}
	}
}

// reportKey keys Tracker.extDataReports.
func reportKey(k externalDataKey) string { return k.machine + "\x00" + k.session }

// reportsLocked reports whether the node reported a turn's start in the conversation on k within ExternalDataTurnTTL:
// then a message that ran in a turn was reported, and a turn's end that took a message's mark no report gave it hands
// the mark back to the line, once (ClearExternalDataTurnOnTurnEnded), for the message's own turn.
func (e *Tracker) reportsLocked(k externalDataKey, now time.Time) bool {
	at, ok := e.extDataReports[reportKey(k)]
	return ok && now.Sub(at) <= ExternalDataTurnTTL
}

// nodeMarkLocked finds the mark of message id (non-empty) that the node reported a turn running in session on machine
// (any machine when "") runs.
func (e *Tracker) nodeMarkLocked(machine, session, id string) (nodeKey, externalDataMark, bool) {
	if id != "" {
		for k, m := range e.extDataNode {
			if k.session == session && k.id == id && (machine == "" || k.machine == machine) {
				return k, m, true
			}
		}
	}
	return nodeKey{}, externalDataMark{}, false
}

// nodeTaintsLocked reports whether a turn the node runs in session on machine (any machine when "") holds an
// unexpired message mark, dropping the expired ones; with ends, the marks it says end go first.
func (e *Tracker) nodeTaintsLocked(machine, session string, now time.Time, ends func(externalDataMark) bool) bool {
	tainted := false
	for k, m := range e.extDataNode {
		switch {
		case k.session != session || machine != "" && k.machine != machine:
		case m.expired(now) || ends != nil && ends(m):
			delete(e.extDataNode, k)
		default:
			tainted = true
		}
	}
	return tainted
}
