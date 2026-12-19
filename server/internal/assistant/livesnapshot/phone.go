package livesnapshot

import (
	"maps"
	"sync"
	"time"
)

// PhoneActivity tracks recent device tool use per conversation. A globally registered phone tool
// says nothing about whether the current conversation needs the phone's foreground state.
type PhoneActivity struct {
	mu    sync.Mutex
	until map[[2]string]time.Time
}

func (p *PhoneActivity) Note(machine, session string, now time.Time) {
	if session == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.until == nil {
		p.until = make(map[[2]string]time.Time)
	}
	maps.DeleteFunc(p.until, func(_ [2]string, until time.Time) bool { return !until.After(now) })
	p.until[[2]string{machine, session}] = now.Add(30 * time.Minute)
}

func (p *PhoneActivity) Active(machine, session string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.until[[2]string{machine, session}].After(now)
}
