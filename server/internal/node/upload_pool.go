package node

import (
	"fmt"
	"sync"
	"time"
)

// uploadSlot is the lifecycle contract required by uploadPool entries.
type uploadSlot interface {
	comparable
	lease() *uploadLease
	discard()
}

// uploadLease holds the per-upload exclusivity, retirement, and idle-timer state.
// Always acquire uploadLease.mu before uploadPool.mu so the registry lock never covers disk I/O.
type uploadLease struct {
	mu      sync.Mutex
	busy    bool
	retired bool
	epoch   uint64
	idle    *time.Timer
}

func (l *uploadLease) lease() *uploadLease { return l }

func (l *uploadLease) stopIdleLocked() {
	l.epoch++ // invalidate any timer callback scheduled for an earlier idle window
	if l.idle != nil {
		l.idle.Stop()
		l.idle = nil
	}
}

// uploadPool manages active streaming uploads keyed by upload ID with idle expiry and abort cleanup.
type uploadPool[ID ~string, T uploadSlot] struct {
	mu   sync.Mutex
	open map[ID]T
}

func (p *uploadPool[ID, T]) insert(id ID, entry T, idle time.Duration) {
	l := entry.lease()
	l.mu.Lock()
	p.mu.Lock()
	if p.open == nil {
		p.open = map[ID]T{}
	}
	p.open[id] = entry
	p.mu.Unlock()
	p.armLocked(id, entry, idle)
	l.mu.Unlock()
}

func (p *uploadPool[ID, T]) lookup(id ID) T {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open[id]
}

// start grants exclusive file ownership while keeping the entry discoverable for cancellation.
func (p *uploadPool[ID, T]) start(id ID) (T, error) {
	var zero T
	entry := p.lookup(id)
	if entry == zero {
		return zero, errUploadRetired
	}
	l := entry.lease()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.retired {
		return zero, errUploadRetired
	}
	if l.busy {
		return zero, fmt.Errorf("upload is busy")
	}
	l.busy = true
	l.stopIdleLocked()
	return entry, nil
}

func (p *uploadPool[ID, T]) armLocked(id ID, entry T, idle time.Duration) {
	l := entry.lease()
	l.stopIdleLocked()
	epoch := l.epoch
	l.idle = time.AfterFunc(idle, func() { p.expire(id, entry, epoch) })
}

// retireLocked marks entry permanently retired and removes it from the registry.
// Callers must hold entry.lease().mu.
func (p *uploadPool[ID, T]) retireLocked(id ID, entry T) {
	l := entry.lease()
	l.retired = true
	l.stopIdleLocked()
	p.mu.Lock()
	if p.open[id] == entry {
		delete(p.open, id)
	}
	p.mu.Unlock()
}

func (p *uploadPool[ID, T]) expire(id ID, entry T, epoch uint64) {
	l := entry.lease()
	l.mu.Lock()
	if l.retired || l.epoch != epoch {
		l.mu.Unlock()
		return
	}
	p.retireLocked(id, entry)
	cleanup := !l.busy
	l.mu.Unlock()
	if cleanup {
		entry.discard()
	}
}

func (p *uploadPool[ID, T]) abort(id ID) {
	var zero T
	entry := p.lookup(id)
	if entry == zero {
		return
	}
	l := entry.lease()
	l.mu.Lock()
	if l.retired {
		l.mu.Unlock()
		return
	}
	p.retireLocked(id, entry)
	cleanup := !l.busy
	l.mu.Unlock()
	if cleanup {
		entry.discard()
	}
}

func (p *uploadPool[ID, T]) abortAll() {
	p.mu.Lock()
	ids := make([]ID, 0, len(p.open))
	for id := range p.open {
		ids = append(ids, id)
	}
	p.mu.Unlock()
	for _, id := range ids {
		p.abort(id)
	}
}
