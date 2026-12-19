// Package fleetstate derives session states and tracks when they were published, and keeps what each session's last
// words ask while they stay the same (asks.go).
//
//persona:layer library
package fleetstate

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

const logThreshold = 20

// FillMode controls how Book.Fill updates stored marks for a decorated list.
// The zero value is read-only.
type FillMode struct {
	publish bool
	prune   bool
}

// Mark is a session's last published state and when it entered that state.
type Mark struct {
	state string
	at    time.Time
}

// Book holds published marks and the per-machine log times. Its zero value is
// ready to use. The caller serializes access and any related hook cleanup.
type Book struct {
	marks  map[[2]string]Mark
	listed map[string]bool // scratch ids for pruning, cleared and reused on publish
	logged map[string]time.Time
}

// Counts records the changes made by one publication.
type Counts struct {
	moved, created, deleted int
}

// FillReadOnly fills StateSince from published marks without mutating the book.
func FillReadOnly() FillMode { return FillMode{} }

// FillPublish updates and creates marks for listed sessions without pruning
// unlisted ones. Use when publishing an incomplete or provisional list.
func FillPublish() FillMode { return FillMode{publish: true} }

// FillPublishComplete updates and creates marks for listed sessions and prunes
// marks (and hook flags) for sessions absent from a complete list.
func FillPublishComplete() FillMode { return FillMode{publish: true, prune: true} }

// PublishMode chooses the FillMode for a decoration pass: read-only unless
// publishing, and pruning only when the published list is complete.
func PublishMode(publishing, complete bool) FillMode {
	if !publishing {
		return FillReadOnly()
	}
	if !complete {
		return FillPublish()
	}
	return FillPublishComplete()
}

// State is the last published state.
func (m Mark) State() string { return m.state }

// At is when the session entered its published state.
func (m Mark) At() time.Time { return m.at }

// Len reports the number of published marks across all machines.
func (b *Book) Len() int { return len(b.marks) }

// Get finds the published mark for a session.
func (b *Book) Get(machine, session string) (Mark, bool) {
	mark, ok := b.marks[[2]string{machine, session}]
	return mark, ok
}

// Set records and returns a published mark.
func (b *Book) Set(machine, session, state string, at time.Time) Mark {
	if b.marks == nil {
		b.marks = make(map[[2]string]Mark)
	}
	mark := Mark{state: state, at: at}
	b.marks[[2]string{machine, session}] = mark
	return mark
}

// Fill sets StateSince on each row. Only a publication can create or move
// marks, and only a complete publication prunes marks absent from list (calling
// forget, if supplied, so the caller can clear the session's hook flag under
// the same lock).
func (b *Book) Fill(machine string, list []proto.Session, now time.Time, mode FillMode, forget func([2]string)) Counts {
	var counts Counts
	if !mode.publish {
		for i := range list {
			// Even if a read sees a different state, its time still comes from
			// the publication. A row without a mark gets this read's time.
			at := now
			if mark, ok := b.Get(machine, list[i].SessionID); ok {
				at = mark.at
			}
			list[i].StateSince = at
		}
		return counts
	}
	for i := range list {
		id := list[i].SessionID
		mark, ok := b.Get(machine, id)
		if !ok || mark.state != list[i].State {
			if ok {
				counts.moved++
			} else {
				counts.created++
			}
			mark = b.Set(machine, id, list[i].State, now)
		}
		list[i].StateSince = mark.at
	}
	if !mode.prune {
		return counts
	}
	if b.listed == nil {
		b.listed = make(map[string]bool, len(list))
	} else {
		clear(b.listed)
	}
	for _, sess := range list {
		b.listed[sess.SessionID] = true
	}
	// A hook received before a session's first publication has no mark, so
	// only keys from the mark table can have their hook flags forgotten.
	for key := range b.marks {
		if key[0] == machine && !b.listed[key[1]] {
			delete(b.marks, key)
			if forget != nil {
				forget(key)
			}
			counts.deleted++
		}
	}
	return counts
}

// AllowLog records and admits a batch of at least 20 changes, at most once per
// machine per minute. Call only when a logger is available.
func (b *Book) AllowLog(machine string, now time.Time, counts Counts) bool {
	if counts.moved+counts.created+counts.deleted < logThreshold {
		return false
	}
	if last, ok := b.logged[machine]; ok && now.Sub(last) < time.Minute {
		return false
	}
	if b.logged == nil {
		b.logged = make(map[string]time.Time)
	}
	b.logged[machine] = now
	return true
}

// Log writes the change counts after the caller releases its lock.
func (c Counts) Log(machine string, rows int, logf func(string, ...any)) {
	logf("fleet state marks: machine=%s rows=%d moved=%d created=%d deleted=%d", machine, rows, c.moved, c.created, c.deleted)
}
