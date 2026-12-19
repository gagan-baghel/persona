// Package writerlease keeps what the manager's service holds about losing its writer lease while it runs: the handler
// that stops the manager, the guard that calls it at most once, and the flag that keeps reclaim checks from piling up
// when several state writes report the same fence rejection (assistant/writer_lease.go uses it).
//
//persona:layer library
package writerlease

import (
	"sync"
	"sync/atomic"
)

// Watch is one service's watch over its writer lease. The zero Watch has no handler and is ready to use.
type Watch struct {
	onLost     atomic.Pointer[func()]
	lostOnce   sync.Once
	reclaiming atomic.Bool
}

// SetOnLost sets the handler a confirmed lease loss calls; nil removes it.
func (w *Watch) SetOnLost(fn func()) {
	if fn == nil {
		w.onLost.Store(nil)
		return
	}
	w.onLost.Store(&fn)
}

// OnLost is the handler SetOnLost set, nil when there is none.
func (w *Watch) OnLost() func() {
	if fn := w.onLost.Load(); fn != nil {
		return *fn
	}
	return nil
}

// BeginReclaim says whether the caller may start a reclaim check: true only while none is running. A caller that got
// true calls EndReclaim when its check is over.
func (w *Watch) BeginReclaim() bool { return w.reclaiming.CompareAndSwap(false, true) }

// EndReclaim ends the reclaim check BeginReclaim admitted.
func (w *Watch) EndReclaim() { w.reclaiming.Store(false) }

// LostOnce runs fn the first time it is called for this Watch, never again.
func (w *Watch) LostOnce(fn func()) { w.lostOnce.Do(fn) }
