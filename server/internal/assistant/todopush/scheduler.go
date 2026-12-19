// Package todopush coalesces the manager's "todos" notifications while allowing a created or deleted row to skip
// the settle window. It owns only timing and generation; the caller performs the read-side invalidation and broadcast.
//
//persona:layer library
package todopush

import (
	"sync"
	"time"
)

// Scheduler has at most one delayed notification armed. An immediate schedule takes that generation over, so the
// older timer cannot send a second frame or release the new generation's send count.
type Scheduler struct {
	mu         sync.Mutex
	armed      bool
	generation uint64
	sending    int
	after      func(time.Duration, func())
}

// Schedule arms delay when no delayed send is waiting. immediate (delay 0) also upgrades an already-armed delayed
// send. The send callback runs on a timer, or synchronously for delay 0 when no test clock replacement is installed.
func (s *Scheduler) Schedule(delay time.Duration, immediate bool, send func()) {
	s.mu.Lock()
	if s.armed && !immediate {
		s.mu.Unlock()
		return
	}
	s.generation++
	generation := s.generation
	if !s.armed {
		s.armed = true
		s.sending++
	}
	after := s.after
	s.mu.Unlock()
	run := func() {
		s.mu.Lock()
		if s.generation != generation {
			s.mu.Unlock()
			return
		}
		s.armed = false
		s.mu.Unlock()
		send()
		s.mu.Lock()
		s.sending--
		s.mu.Unlock()
	}
	if delay <= 0 && after == nil {
		run()
		return
	}
	if after != nil {
		after(delay, run)
		return
	}
	time.AfterFunc(delay, run)
}

// SetAfter replaces the timer factory; tests use a controlled clock.
func (s *Scheduler) SetAfter(after func(time.Duration, func())) {
	s.mu.Lock()
	s.after = after
	s.mu.Unlock()
}

// SetAfterIfNil installs after only when no test or setup replaced the timer, reporting whether it did.
func (s *Scheduler) SetAfterIfNil(after func(time.Duration, func())) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.after != nil {
		return false
	}
	s.after = after
	return true
}

// Sending is the number of armed or running notifications; tests wait for zero before counting frames.
func (s *Scheduler) Sending() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sending
}
