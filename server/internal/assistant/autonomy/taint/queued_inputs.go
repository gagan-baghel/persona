package taint

import (
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Inputs queued ahead of a third-party message. A runtime that runs queued input as turns of their own, one after the
// other (Codex's queue, a Codex App's, the Antigravity companion's, a CLI's), runs an input queued ahead of the message
// (the owner's message, a wake) first. Where the node does not report which message each turn runs (node_turns.go),
// the line keeps a place for each input the node answered queued: a turn start takes it as it takes a mark, so the
// message's mark waits for a start of its own, and the end of the input's turn does not end it. The places taint
// nothing: a conversation with no third-party message queued asks the owner nothing more. A runtime that takes its
// queue into one turn leaves a message's mark one turn longer for each place no list showed going; a list that shows
// the queue shorter than before ends the places of the inputs that left it, and a turn end that leaves more inputs
// queued than the line holds gives the mark its start took back to the head of the line.

// queueSeen is what a session list last showed of a conversation's queue while a turn ran there: how many inputs
// waited (n), and whether a list ever showed one waiting (shows: the runtime shows its queue, so a shorter one means
// inputs left it).
type queueSeen struct {
	n     int
	shows bool
	at    time.Time
}

// TrackInputQueued records the node's answer res to the send p of an input with no third-party content (the owner's
// message, a wake): answered queued, it waits behind a running turn and takes a place in the line if it has none yet
// (placeInputLocked), waiting out a start as a mark would when no turn is seen running (markWait); answered as a
// duplicate, nothing new went in, and its place goes.
func (e *Tracker) TrackInputQueued(machine string, p map[string]any, res json.RawMessage, now time.Time) {
	if e == nil || p == nil {
		return
	}
	session, _ := p["session_id"].(string)
	session, machine = strings.TrimSpace(session), strings.TrimSpace(machine)
	text, _ := p["text"].(string)
	source, _ := p["message_source"].(*proto.MessageSource)
	var answer struct {
		Queued    bool `json:"queued"`
		Duplicate bool `json:"duplicate"`
	}
	if session == "" || DetectExternalDataTurn(text, source, source != nil && source.Kind == proto.SourceMeeting) != "" ||
		json.Unmarshal(res, &answer) != nil {
		return
	}
	key := handledHumanToken(turnMessageID(p), text)
	now = e.at(now)
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case answer.Duplicate:
		e.setLineLocked(session, slices.DeleteFunc(e.extDataLines[session], func(m externalDataMark) bool {
			return m.reason == "" && m.id == key && m.on(machine)
		}), now)
	case answer.Queued:
		e.placeInputLocked(machine, session, key, true, now)
	}
}

// InputSent records that an input with no third-party content (key: its id, or its text's digest, handledHumanToken)
// was sent into session on machine: sent while a turn is seen running there, it may wait behind that turn, and takes a
// place in the line (placeInputLocked).
func (e *Tracker) InputSent(machine, session, key string, now time.Time) {
	session, machine = strings.TrimSpace(session), strings.TrimSpace(machine)
	if e == nil || session == "" {
		return
	}
	now = e.at(now)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.placeInputLocked(machine, session, key, false, now)
}

// placeInputLocked gives the input key sent into session on machine a place at the end of the line, once, when it
// may wait behind a turn: one seen running, or one the node said it queued behind (queued), which waits out a start
// when none is seen (markWait). None where the node reports the conversation's turns.
func (e *Tracker) placeInputLocked(machine, session, key string, queued bool, now time.Time) {
	_, running := e.extDataRunning[session]
	if key == "" || !running && !queued || e.reportsLocked(externalDataKey{machine: machine, session: session}, now) {
		return
	}
	placed := ranKey{session: session, id: key}
	if at, ok := e.extDataInputs[placed]; ok && now.Sub(at) <= ExternalDataTurnTTL {
		return
	}
	if e.extDataInputs == nil {
		e.extDataInputs = map[ranKey]time.Time{}
	}
	if len(e.extDataInputs) >= maxExternalDataMarks {
		for k, at := range e.extDataInputs {
			if now.Sub(at) > ExternalDataTurnTTL || len(e.extDataInputs) >= maxExternalDataMarks {
				delete(e.extDataInputs, k)
			}
		}
	}
	e.extDataInputs[placed] = now
	line := e.extDataLines[session]
	e.extDataSeq++
	m := externalDataMark{id: key, machine: machine, wait: markWait(len(line), running), at: now, sent: e.extDataSeq}
	e.setLineLocked(session, append(line, m), now)
}

// NoteExternalDataQueue records how many inputs a session list row of the conversation on (machine, session) shows
// queued, from a row whose turn runs (status working or blocked); a row of a stopped one shows none. Once a list
// showed one waiting, the places of queued inputs older than the queue's newest go once a list showed them waiting:
// their inputs left the queue (an input the runtime took into another's turn, which no start of its own takes).
func (e *Tracker) NoteExternalDataQueue(machine, session, status string, queued int) {
	session, machine = strings.TrimSpace(session), strings.TrimSpace(machine)
	if e == nil || session == "" || status != proto.StatusWorking && status != proto.StatusBlocked {
		return
	}
	key := externalDataKey{machine: machine, session: session}
	now := e.nowUTC()
	e.mu.Lock()
	defer e.mu.Unlock()
	q, had := e.extDataQueues[key]
	line := e.extDataLines[session]
	if _, holds := e.extDataTaken[key]; !had && !holds && len(line) == 0 {
		return // nothing waits here for the queue to account for
	}
	if !had && len(e.extDataQueues) >= maxExternalDataMarks {
		e.pruneQueuesLocked(now)
	}
	if e.extDataQueues == nil {
		e.extDataQueues = map[externalDataKey]queueSeen{}
	}
	queued = max(queued, 0)
	q.n, q.shows, q.at = queued, q.shows || queued > 0, now
	e.extDataQueues[key] = q
	if !q.shows {
		return
	}
	keep := queued // the newest places stand for the inputs still queued
	for i := len(line) - 1; i >= 0; i-- {
		switch {
		case line[i].reason != "" || !line[i].on(machine):
		case keep > 0:
			keep--
			line[i].seen = true
		case line[i].seen:
			line = slices.Delete(line, i, i+1)
		}
	}
	e.setLineLocked(session, line, now)
}

// queueHoldsLocked reports whether the queue a list last showed for the conversation on k, while its turn ran, held
// more inputs than line has on k's machine: the message of the mark the ending turn's start took, or an input queued
// before it, may still wait (a runtime that shows a turn's end before its queue drains), so that turn may not have
// run it.
func (e *Tracker) queueHoldsLocked(k externalDataKey, line []externalDataMark) bool {
	q, ok := e.extDataQueues[k]
	if !ok || q.n == 0 {
		return false
	}
	behind := 0
	for _, m := range line {
		if m.on(k.machine) {
			behind++
		}
	}
	return q.n > behind
}

// pruneQueuesLocked drops the queues seen over ExternalDataTurnTTL ago and, while still full, the oldest.
func (e *Tracker) pruneQueuesLocked(now time.Time) {
	for k, q := range e.extDataQueues {
		if now.Sub(q.at) > ExternalDataTurnTTL {
			delete(e.extDataQueues, k)
		}
	}
	for len(e.extDataQueues) >= maxExternalDataMarks {
		oldest, first := externalDataKey{}, true
		for k, q := range e.extDataQueues {
			if at := e.extDataQueues[oldest].at; first || q.at.Before(at) || q.at.Equal(at) && k.before(oldest) {
				oldest, first = k, false
			}
		}
		delete(e.extDataQueues, oldest)
	}
}
