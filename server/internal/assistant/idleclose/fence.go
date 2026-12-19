package idleclose

import (
	"context"
	"errors"
	"sync"
)

// ErrCloseFenceActive reports that a guarded idle close already holds the shared fence for a session. Callers wait for
// the returned channel to close and retry, matching the root's outside-direction and to-do write paths.
var ErrCloseFenceActive = errors.New("guarded idle close in flight")

// SessionKey is a canonical (machine id, session id) pair that names one guarded close fence.
type SessionKey = [2]string

// CloseFenceBook is the concurrency-safe registry of irreversible guarded-close fences keyed by
// (canonicalMachine, sessionID). Its lock is always a leaf lock: callers may hold the to-do write lock or the
// directions lock when querying it, and never acquire another lock while holding this one.
type CloseFenceBook struct {
	mu      sync.Mutex
	closing map[SessionKey]chan struct{}
}

// For returns the close channel for the first matching fenced session, or nil when none is active. A non-empty machine
// matches an exact canonical key; an empty machine scans every machine for the session id (the root's cross-machine
// fallback). Empty session ids are skipped.
func (b *CloseFenceBook) For(machine string, sessionIDs ...string) chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.closing) == 0 {
		return nil
	}
	for _, sid := range sessionIDs {
		if sid == "" {
			continue
		}
		if machine != "" {
			if ch := b.closing[SessionKey{machine, sid}]; ch != nil {
				return ch
			}
			continue
		}
		for k, ch := range b.closing {
			if k[1] == sid {
				return ch
			}
		}
	}
	return nil
}

// ForSessions returns the close channel for any of the given canonical (machine, session) pairs. A pair with an empty
// machine matches by session id across all machines.
func (b *CloseFenceBook) ForSessions(sessions []SessionKey) chan struct{} {
	if len(sessions) == 0 {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.closing) == 0 {
		return nil
	}
	for _, ref := range sessions {
		if ref[1] == "" {
			continue
		}
		if ref[0] != "" {
			if ch := b.closing[ref]; ch != nil {
				return ch
			}
			continue
		}
		for k, ch := range b.closing {
			if k[1] == ref[1] {
				return ch
			}
		}
	}
	return nil
}

// Active reports whether any fence is held for machine/sid.
func (b *CloseFenceBook) Active(machine, sid string) bool {
	return b.For(machine, sid) != nil
}

// Wait blocks until no fence matches machine/sessionIDs or ctx is done. It re-queries after every released fence so a
// second concurrent close is waited out too.
func (b *CloseFenceBook) Wait(ctx context.Context, machine string, sessionIDs ...string) error {
	for {
		ch := b.For(machine, sessionIDs...)
		if ch == nil {
			return nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Acquire installs one shared close channel for every non-empty key and returns the once-only release. The release
// deletes only entries still pointing at this call's channel (so a newer fence is never removed) and then closes the
// channel, waking every waiter.
func (b *CloseFenceBook) Acquire(keys []SessionKey) func() {
	done := make(chan struct{})
	b.mu.Lock()
	if b.closing == nil {
		b.closing = map[SessionKey]chan struct{}{}
	}
	for _, k := range keys {
		if k[1] == "" {
			continue
		}
		b.closing[k] = done
	}
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			for _, k := range keys {
				if b.closing[k] == done {
					delete(b.closing, k)
				}
			}
			b.mu.Unlock()
			close(done)
		})
	}
}
