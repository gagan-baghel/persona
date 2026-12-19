package reportline

import (
	"sync"
	"time"
)

// Clock is where a Window reads the time and sets its timers.
type Clock interface {
	Now() time.Time
	AfterFunc(d time.Duration, f func()) Timer
}

// Timer is a timer a Clock set; Stop reports whether it stopped it before it fired. It names the plain interface, so a
// test clock (reportlinetest) returns one without importing this package.
type Timer = interface{ Stop() bool }

// System is the machine's clock.
type System struct{}

// Now reads the machine's clock.
func (System) Now() time.Time { return time.Now() }

// AfterFunc runs f on its own goroutine after d.
func (System) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Window spaces out the model calls made for one thing (a task's report lines): at most one call per key per window.
// The first call after a quiet window runs at once; the ones asked for inside the window coalesce into one that runs
// when the window ends, with whatever the latest asker handed in. It reads the time and sets its timers through a
// Clock, so a test moves time by hand instead of sleeping.
//
// It keeps, per key, when its last call ran and the call waiting for the window to end. The zero Window is ready and
// reads the machine's clock. Its lock is a leaf: f always runs without it.
type Window struct {
	mu      sync.Mutex
	clock   Clock
	keys    map[string]*slot
	stopped bool
	firing  sync.WaitGroup // the calls that waited and run now (Stop waits for them)
}

type slot struct {
	last  time.Time   // when the last call ran
	timer Timer       // the call waiting for the window to end; nil when none
	due   time.Time   // when that call runs
	armed uint64      // counts the timers set, so one stopped too late does not run the call
	f     func() bool // what that call runs: the latest asker's; it reports whether it made a call
}

// SetClock makes w read c; nil goes back to the machine's clock. Set it before the first Run.
func (w *Window) SetClock(c Clock) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.clock = c
}

// AfterFunc sets a timer on w's clock (to give up a read its caller makes, say).
func (w *Window) AfterFunc(d time.Duration, f func()) Timer {
	w.mu.Lock()
	c := w.clockLocked()
	w.mu.Unlock()
	return c.AfterFunc(d, f)
}

func (w *Window) clockLocked() Clock {
	if w.clock == nil {
		return System{}
	}
	return w.clock
}

// Run runs f for key now when key's last call is at least window ago (or there was none, or window is not positive),
// and reports true. Otherwise f waits for the window to end and Run reports false: a call already waiting takes f in
// place of what it had, so every Run inside one window comes down to one call, the latest's. The window is the one
// this Run is given: a shorter one than a waiting call was set for brings that call forward. f reports whether it made
// a call: one that found nothing left to do when its window ended does not start a new window. Keys that stay quiet
// for a whole window are forgotten, and with no window none is kept.
func (w *Window) Run(key string, window time.Duration, f func() bool) bool {
	return w.RunOrWait(key, window, f, f)
}

// RunOrWait is Run with a call for each way it can go: now when it runs at once, waited when it waits for the window
// to end. A caller that has just checked what the call depends on runs now as it is, and has waited check again.
func (w *Window) RunOrWait(key string, window time.Duration, now, waited func() bool) bool {
	w.mu.Lock()
	c := w.clockLocked()
	at := c.Now()
	w.forgetLocked(at, window)
	s := w.keys[key]
	if window <= 0 {
		if s != nil { // a call waiting for a window that is gone now: this one covers it
			w.stopLocked(s)
			delete(w.keys, key)
		}
		w.mu.Unlock()
		now()
		return true
	}
	if s == nil || !at.Before(s.last.Add(window)) {
		if s == nil {
			if w.keys == nil {
				w.keys = map[string]*slot{}
			}
			s = &slot{}
			w.keys[key] = s
		}
		w.stopLocked(s) // a waiting call is overtaken by this one, which covers it
		before := s.last
		s.last = at
		w.mu.Unlock()
		if !now() {
			w.unmark(key, s, at, before)
		}
		return true
	}
	if w.stopped {
		w.mu.Unlock()
		return false
	}
	if due := s.last.Add(window); s.timer == nil || due.Before(s.due) {
		w.stopLocked(s)
		s.armed++
		armed := s.armed
		s.timer, s.due = c.AfterFunc(due.Sub(at), func() { w.fire(key, s, armed) }), due
	}
	s.f = waited
	w.mu.Unlock()
	return false
}

// fire runs the call that waited for s's window to end, when timer armed is still the one set for it.
func (w *Window) fire(key string, s *slot, armed uint64) {
	w.mu.Lock()
	if w.stopped || w.keys[key] != s || s.f == nil || s.armed != armed {
		w.mu.Unlock()
		return
	}
	f := s.f
	s.timer, s.f = nil, nil
	before, now := s.last, w.clockLocked().Now()
	s.last = now
	w.firing.Add(1) // under the lock and before w is stopped: Stop waits for every call that got this far
	w.mu.Unlock()
	defer w.firing.Done()
	if !f() {
		w.unmark(key, s, now, before)
	}
}

// unmark puts s's last call back to before when the call marked at now made none, unless a newer one marked it since.
func (w *Window) unmark(key string, s *slot, now, before time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.keys[key] == s && s.last.Equal(now) {
		s.last = before
	}
}

// Stop drops every call waiting for its window to end, and every one asked for later: from now on Run runs only the
// calls it would run at once. It returns once a call that waited and had already started is done. For a process (or
// a test) that is ending.
func (w *Window) Stop() {
	w.mu.Lock()
	w.stopped = true
	for _, s := range w.keys {
		w.stopLocked(s)
	}
	w.mu.Unlock()
	w.firing.Wait()
}

// Cancel drops the call for key waiting for its window to end, if one is, and forgets key's last call: the next Run for
// key runs at once. For a caller whose waiting call no longer stands for anything (it was for a report since replaced,
// say).
func (w *Window) Cancel(key string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := w.keys[key]; s != nil {
		w.stopLocked(s)
		delete(w.keys, key)
	}
}

// stopLocked drops the call waiting for s's window to end, if one is.
func (w *Window) stopLocked(s *slot) {
	if s.timer != nil {
		s.timer.Stop()
		s.timer, s.f = nil, nil
	}
}

// Waiting reports whether a call for key waits for its window to end.
func (w *Window) Waiting(key string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.keys[key]
	return s != nil && s.timer != nil
}

// forgetLocked drops the keys with nothing waiting whose last call is more than an hour and a window ago, so a
// long-running process does not keep every key it ever saw.
func (w *Window) forgetLocked(now time.Time, window time.Duration) {
	if len(w.keys) < 256 {
		return
	}
	horizon := time.Hour + max(window, 0)
	for k, s := range w.keys {
		if s.timer == nil && now.Sub(s.last) > horizon {
			delete(w.keys, k)
		}
	}
}
