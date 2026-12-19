// Package infotagcap bounds repeated failed information-tagging model calls for one conversation.
// It is a call-budget guard, not a category source: after the cap the assistant settles the turn
// with its deterministic track floor. The book is in memory and safe for concurrent use.
//
//persona:layer library
package infotagcap

import (
	"sync"
	"time"
)

const (
	DefaultCap   = 3
	DefaultProbe = 5 * time.Minute
)

type probe struct {
	full  time.Time
	short time.Time
}

type state struct {
	fails       int
	turns       int
	turn        string
	fingerprint string
	probes      map[string]probe
}

// prune drops expired input probes, so a long-lived failing conversation does not retain its whole input history.
func (s *state) prune(now time.Time) {
	for key, p := range s.probes {
		if !p.full.After(now) && !p.short.After(now) {
			delete(s.probes, key)
		}
	}
}

func (s *state) setProbe(key string, p probe) {
	if s.probes == nil {
		s.probes = map[string]probe{}
	}
	s.probes[key] = p
}

// Book keeps one streak per conversation sid. Its zero value is ready.
type Book struct {
	mu     sync.Mutex
	states map[string]state
}

// Before reports whether this sid may make another full-budget model attempt. A model change resets
// the streak even below the cap. Every changed input gets a probe, while each previously probed input
// retains its own bound; alternating inputs cannot reopen one another's window.
func (b *Book) Before(sid, fingerprint, key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.states[sid]
	if st.fingerprint != fingerprint {
		delete(b.states, sid)
		return true
	}
	if st.fails < DefaultCap || st.turns < 2 {
		// A burst within one turn must not turn fail-closed unknown into floor-known.
		return true
	}
	st.prune(now)
	p := st.probes[key]
	if p.full.After(now) {
		return false
	}
	p.full = now.Add(DefaultProbe)
	st.setProbe(key, p)
	b.states[sid] = st
	return true
}

// BeforeShort is the only gate for a short-budget send. Below the cap it always allows
// the call (a later timeout still returns categories_unknown); it never creates state there.
// At the cap it rate-limits each input's short sends without taking the full-length recovery lease.
func (b *Book) BeforeShort(sid, fingerprint, key string, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.states[sid]
	if st.fingerprint != fingerprint {
		delete(b.states, sid)
		return true
	}
	if st.fails < DefaultCap || st.turns < 2 {
		return true
	}
	st.prune(now)
	p := st.probes[key]
	if p.short.After(now) || p.full.After(now) {
		return false
	}
	p.short = now.Add(30 * time.Second)
	st.setProbe(key, p)
	b.states[sid] = st
	return true
}

// RecordFailure records a full-budget failure and, at the cap, its full-length probe lease.
func (b *Book) RecordFailure(sid, fingerprint, key, turn string, now time.Time) bool {
	return b.recordFailure(sid, fingerprint, key, turn, now, true)
}

// RecordShortFailure records a short-budget failure without consuming the full-length recovery attempt.
func (b *Book) RecordShortFailure(sid, fingerprint, key, turn string, now time.Time) bool {
	return b.recordFailure(sid, fingerprint, key, turn, now, false)
}

func (b *Book) recordFailure(sid, fingerprint, key, turn string, now time.Time, fullLease bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.states[sid]
	if st.fingerprint != fingerprint {
		st = state{}
	}
	st.fingerprint = fingerprint
	st.fails++
	if turn == "" {
		// Without a transcript closing identity, failures cannot prove two distinct turns.
		st.turn, st.turns = "", 0
	} else if st.turn != turn {
		st.turn = turn
		st.turns++
	}
	if st.fails >= DefaultCap && st.turns >= 2 {
		st.prune(now)
		p := st.probes[key]
		p.short = now.Add(30 * time.Second)
		if fullLease {
			p.full = now.Add(DefaultProbe)
		}
		st.setProbe(key, p)
	}
	if b.states == nil {
		b.states = map[string]state{}
	}
	b.states[sid] = st
	return st.fails >= DefaultCap && st.turns >= 2
}

// RecordSuccess clears the streak after a real tagging answer, including a valid empty category list.
func (b *Book) RecordSuccess(sid string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.states, sid)
}

// Failures returns the current consecutive-failure count for logs.
func (b *Book) Failures(sid string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.states[sid].fails
}
