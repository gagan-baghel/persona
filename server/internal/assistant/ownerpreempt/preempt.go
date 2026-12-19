// Package ownerpreempt is the in-memory mark book that decides whether the owner's message to a conversation preempts
// a background round (#4926). It is a pure state machine over session statuses and send results: it holds no
// persistence and reaches the rest of the assistant only through the values the root supplies (the working-session
// lookup and the log line stay in the root). It moved out of the assistant root package as one component
// (docs/server/architecture.md "The assistant root package"). The Book declares no exported record: its fields are
// unexported, so a new component starts with zero app-exported-record counts.
//
// The marks are in memory only: after a restart the setting decides until the next background round, which is what
// best effort already means here. Whether a command is running is the node's to say, not the manager's session list.
//
//persona:layer library
package ownerpreempt

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Keep is how long a background-round mark is retained when no session list ever says it stopped.
const Keep = 24 * time.Hour

// StartWait is how long a mark waits for a session list to show its round working before it is taken for a round
// that never ran, or ran and ended between two lists.
const StartWait = time.Minute

// NoticeKind is the mark kind for a task's notice.
const NoticeKind = proto.SourceNotice

// round is one conversation's mark.
type round struct {
	kind    string    // the kind of message that started the round; "" while no background one (only next is set)
	at      time.Time // when that message was sent, or the round before it was seen to end (queued)
	running bool      // a session list has shown the conversation working since
	queued  bool      // its message was sent into a working conversation and the waited round ended
	next    string    // the kind of a background message sent while working, "" when none
}

// Book is the per-conversation preempt mark set. The root Service holds one as its preempt field via an alias.
type Book struct {
	mu     sync.Mutex
	rounds map[string]round
}

// RoundStart is an assistant.send read before it is sent: id ("" for a new conversation named by the node's answer),
// the background kind ("" when it is not one) and joins (the last list showed the conversation working).
type RoundStart struct {
	id, kind string
	joins    bool
}

// NewRoundStart builds the pre-send marker; joins is computed by the root from its last session list.
func NewRoundStart(id, kind string, joins bool) *RoundStart {
	return &RoundStart{id: id, kind: kind, joins: joins}
}

func (b *Book) initLocked() {
	if b.rounds == nil {
		b.rounds = map[string]round{}
	}
}

// Sent records the accepted send's effect on the mark. A message into a conversation not seen working starts its
// round; a background one into a working conversation is remembered for when that round ends.
func (r *RoundStart) Sent(b *Book, res json.RawMessage) {
	if r == nil {
		return
	}
	id := r.id
	if id == "" {
		var out struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(res, &out) != nil || out.SessionID == "" {
			return
		}
		id = out.SessionID
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	for k, m := range b.rounds {
		if now.Sub(m.at) > Keep {
			delete(b.rounds, k)
		}
	}
	b.initLocked()
	switch m, marked := b.rounds[id]; {
	case r.joins && r.kind == "":
	case r.joins:
		if !marked {
			m = round{at: now, running: true} // the round in flight is not a background one
		}
		m.next = r.kind
		b.rounds[id] = m
	case r.kind == "":
		delete(b.rounds, id)
	default:
		b.rounds[id] = round{kind: r.kind, at: now}
	}
}

// RoundsSeen takes a node's session list: a marked conversation it shows working is on its round, and one it shows
// stopped after that has ended it. A background message that waited behind the ended round may start the next one.
// A mark never seen working is dropped after StartWait.
func (b *Book) RoundsSeen(list []proto.Session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.rounds) == 0 {
		return
	}
	now := time.Now()
	for i := range list { // by index: a range value copies every (large) session it passes
		id, status := list[i].SessionID, list[i].Status
		m, marked := b.rounds[id]
		if !marked {
			continue
		}
		switch {
		case status == proto.StatusWorking:
			if !m.running {
				m.running = true
				b.rounds[id] = m
			}
		case status != proto.StatusDone && status != proto.StatusIdle && status != proto.StatusInterrupted:
			// offline, unknown: nothing said about its round (a reconnect can come back to the same turn)
		case m.running && m.next != "":
			b.rounds[id] = round{kind: m.next, at: now, queued: true}
		case m.running || now.Sub(m.at) > StartWait:
			delete(b.rounds, id)
		}
	}
}

// IsBackgroundRound reports whether id is on a background round that is still live.
func (b *Book) IsBackgroundRound(id string) bool {
	b.mu.Lock()
	m, ok := b.rounds[id]
	b.mu.Unlock()
	return ok && m.kind != "" && (m.running || time.Since(m.at) <= StartWait)
}

// OwnerPreempt reports whether the owner's message to id must preempt and returns the starting message kind for the
// root's log line.
func (b *Book) OwnerPreempt(id string) (bool, string) {
	b.mu.Lock()
	m, ok := b.rounds[id]
	b.mu.Unlock()
	if !ok || m.kind == "" || (!m.running && time.Since(m.at) > StartWait) {
		return false, ""
	}
	return true, m.kind
}

// OwnerSent drops a queued mark whose message waited behind another round and has not been seen working since: the
// list shows the conversation stopped, so the owner's message starts the round.
func (b *Book) OwnerSent(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m, ok := b.rounds[id]; ok && m.queued && !m.running {
		delete(b.rounds, id)
	}
}

// Age moves a mark's timestamp back by d. It exists for the root package's time-based regression tests; production
// code reaches the book only through the state transitions above.
func (b *Book) Age(id string, d time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if m, ok := b.rounds[id]; ok {
		m.at = m.at.Add(-d)
		b.rounds[id] = m
	}
}

// Seed installs a mark directly. It exists for the root package's white-box page-delivery test; production code
// reaches the book only through the state transitions above.
func (b *Book) Seed(id, kind string, running bool, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.initLocked()
	b.rounds[id] = round{kind: kind, running: running, at: at}
}
