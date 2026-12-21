package taint

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// What the node reports of a conversation's turns (its session.turn event, nodeproto.EventSessionTurn), for the
// runtimes that say which message a turn runs (headless Claude Code's command_lifecycle): a turn opens with a message,
// or a running turn takes one in, and the turn ends. The node numbers each process's turns under an id of that
// process, in the order the process prints its lines, so an end ends only its own turn and those its process ran
// before it: a late end, or another process's, leaves a newer turn's marks. A runtime that runs queued input as turns
// of their own, one after the other, runs an input queued ahead of a third-party message (the owner's message, a
// scheduled wake) first, and that turn's start takes the head of the line, the message's mark. Once the node reports a
// conversation's turns, the end of a turn that took a mark no report gave it hands the mark back to the head of the
// line, once: no report said the turn ran the message. The report of the message's own turn gives the mark to that
// turn, from the line, from a turn the list showed taking it, or from a turn that ended with it before the message
// ran; the turn keeps it until the node reports the turn's end, or the next turn its process opens. A list's edge,
// which may be older than the report, does not end it. A report that numbers no turn cannot say which turn ended: its
// end ends nothing, and only its next opening ends the turn before. A new conversation's first message may be
// reported before the manager marks it (NoteFirstTurn): the report is kept, and the mark goes to that turn while it
// runs (reported over already, the mark taints the next turn once, as with no report). A message the node held behind a turn (for a compaction) and writes now
// has its mark put at the head of the line, waiting out no start (held). With no report (a node from before it, a
// runtime that does not say) the marks move as taint.go says.

// nodeKey names message id in a turn the node runs in session on machine.
type nodeKey struct{ machine, session, id string }

func (k nodeKey) before(o nodeKey) bool {
	return k.session < o.session || k.session == o.session && (k.machine < o.machine || k.machine == o.machine && k.id < o.id)
}

// nodeTurn names a turn the node reports: the process that runs it (an id of the process's own) and its number in
// that process. The zero nodeTurn is a report that numbers no turn.
type nodeTurn struct {
	process string
	seq     uint64
}

// overBy reports whether turn t is over once the node reports turn o opened, or (ended) o ended: an earlier turn of
// o's process, or o itself when it ended. With no number, an opening ends every turn reported with none, and an end
// none.
func (t nodeTurn) overBy(o nodeTurn, ended bool) bool {
	switch {
	case t.process != o.process:
		return false
	case o.process == "":
		return !ended
	case ended:
		return t.seq <= o.seq
	}
	return t.seq < o.seq
}

// nodeFirst is a report naming message id in a conversation the manager holds no mark of it in yet (a new
// conversation's first message, marked once its start returns): the turn, and whether the node reported it over.
type nodeFirst struct {
	id    string
	turn  nodeTurn
	ended bool
	at    time.Time
}

// NoteNodeTurnJSON records the node's session.turn event p on machine (NoteNodeTurn); one that cannot be read, or
// names no conversation, moves nothing.
func (e *Tracker) NoteNodeTurnJSON(machine string, p json.RawMessage) {
	var r struct {
		SessionID   string `json:"session_id"`
		ClientMsgID string `json:"client_msg_id"`
		OnceID      string `json:"once_id"`
		Process     string `json:"process"`
		Turn        uint64 `json:"turn"`
		Joined      bool   `json:"joined"`
		Ended       bool   `json:"ended"`
		Held        bool   `json:"held"`
		Queued      bool   `json:"queued"`
		Text        string `json:"text"` // a queued input's words, the hub's report of its send's answer
	}
	if json.Unmarshal(p, &r) != nil {
		return
	}
	id := strings.TrimSpace(r.ClientMsgID)
	if id == "" {
		id = strings.TrimSpace(r.OnceID) // a relay's, as turnMessageID names it
	}
	if r.Held {
		e.NoteHeldInput(machine, r.SessionID, id)
		return
	}
	if r.Queued { // the runtime queued an input behind its running turn: the answer to its send (queued_inputs.go)
		e.InputQueued(machine, r.SessionID, id, r.Text, time.Time{})
		return
	}
	t := nodeTurn{process: strings.TrimSpace(r.Process), seq: r.Turn}
	if t.process == "" {
		t.seq = 0
	}
	e.noteNodeTurn(machine, r.SessionID, id, t, !r.Joined && !r.Ended, r.Ended)
}

// noteNodeTurn records the node's report of turn t it runs in session on machine: ended, that turn ended; else it
// runs message id ("": an input with none), opened: the turn opens with it, so the turns its process ran before
// ended, and otherwise the running turn took it in. The message's mark becomes that turn's, wherever it was.
func (e *Tracker) noteNodeTurn(machine, session, id string, t nodeTurn, opened, ended bool) {
	machine, session, id = strings.TrimSpace(machine), strings.TrimSpace(session), strings.TrimSpace(id)
	if e == nil || session == "" {
		return
	}
	now := e.nowUTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	key := externalDataKey{machine: machine, session: session}
	if !ended { // a runtime that names no turn's start may still report its ends: it does not say which turn ran what
		if e.extDataReports == nil {
			e.extDataReports = map[string]time.Time{}
		}
		if len(e.extDataReports) >= maxExternalDataMarks {
			pruneOldest(e.extDataReports, now)
		}
		e.extDataReports[reportKey(key)] = now
		// the inputs queued ahead are the report's to name now (TrackInputQueued)
		e.setLineLocked(session, slices.DeleteFunc(e.extDataLines[session], func(m externalDataMark) bool { return m.reason == "" && m.on(machine) }), now)
	}
	if opened || ended {
		e.endNodeTurnLocked(machine, session, t, ended, now)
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
		e.noteFirstLocked(key, nodeFirst{id: id, turn: t, at: now}) // marked later (NoteFirstTurn)
		return
	}
	m.machine, m.wait, m.at, m.turn = machine, 0, now, t // the turn runs it from now on
	e.extDataNode = putTurnMark(e.extDataNode, nodeKey{machine: machine, session: session, id: id}, m, now)
}

// NoteHeldInput records that the node writes message id into session on machine now, after holding it behind a turn
// (and a compaction): the next turn start is its own, so its mark goes to the head of the line wherever it was (taken
// by a turn that did not run it, or ended with one), waiting out no start.
func (e *Tracker) NoteHeldInput(machine, session, id string) {
	machine, session, id = strings.TrimSpace(machine), strings.TrimSpace(session), strings.TrimSpace(id)
	if e == nil || session == "" || id == "" {
		return
	}
	now := e.nowUTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	var m externalDataMark
	line := e.extDataLines[session]
	if i := lineIndex(line, machine, id); i >= 0 {
		m = line[i]
		line = slices.Delete(line, i, i+1)
	} else if k, taken, ok := e.takenMarkLocked(machine, session, id); ok {
		m = taken
		delete(e.extDataTaken, k)
	} else if ran := (ranKey{session: session, id: id}); e.ranLocked(session, id, machine, now) {
		m = e.extDataRan[ran]
		delete(e.extDataRan, ran)
	} else {
		return
	}
	m.wait, m.given, m.tried, m.at = 0, false, true, now
	e.setLineLocked(session, slices.Insert(line, 0, m), now)
}

// endNodeTurnLocked ends the marks of the messages that the turns the node ran in session on machine took and that
// its report of turn t (opened, or ended) says are over; each message is remembered as run (ranLocked), as a turn end
// the list shows remembers it.
func (e *Tracker) endNodeTurnLocked(machine, session string, t nodeTurn, ended bool, now time.Time) {
	for k, m := range e.extDataNode {
		if k.session == session && k.machine == machine && m.turn.overBy(t, ended) {
			m.at = now
			e.extDataRan = putTurnMark(e.extDataRan, ranKey{session: session, id: k.id}, m, now)
			delete(e.extDataNode, k)
		}
	}
	if f, ok := e.extDataFirst[externalDataKey{machine: machine, session: session}]; ok && f.turn.overBy(t, ended) {
		f.ended = true
		e.extDataFirst[externalDataKey{machine: machine, session: session}] = f
	}
}

// noteFirstLocked keeps f, the latest report in the conversation on key that names a message it holds no mark of,
// making room among the conversations first.
func (e *Tracker) noteFirstLocked(key externalDataKey, f nodeFirst) {
	if e.extDataFirst == nil {
		e.extDataFirst = map[externalDataKey]nodeFirst{}
	}
	if _, ok := e.extDataFirst[key]; !ok && len(e.extDataFirst) >= maxExternalDataMarks {
		oldest, first := externalDataKey{}, true
		for k, old := range e.extDataFirst {
			if at := e.extDataFirst[oldest].at; first || old.at.Before(at) || old.at.Equal(at) && k.before(oldest) {
				oldest, first = k, false
			}
		}
		delete(e.extDataFirst, oldest)
	}
	e.extDataFirst[key] = f
}

// firstReportedLocked gives m, the mark of a new conversation's first message, to the turn the node reported running
// it before the manager marked it, while that turn runs; the node reported that turn over already, the mark waits in
// the line for the next turn, which ends it, as with no report (given: no report names that turn). False when no
// report named it.
func (e *Tracker) firstReportedLocked(key externalDataKey, m externalDataMark, now time.Time) bool {
	f, ok := e.extDataFirst[key]
	if !ok || m.id == "" || f.id != m.id || now.Sub(f.at) > ExternalDataTurnTTL {
		return false
	}
	delete(e.extDataFirst, key)
	if f.ended {
		m.given = true
		e.setLineLocked(key.session, append(e.extDataLines[key.session], m), now)
		return true
	}
	m.turn = f.turn
	e.extDataNode = putTurnMark(e.extDataNode, nodeKey{machine: key.machine, session: key.session, id: m.id}, m, now)
	return true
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
