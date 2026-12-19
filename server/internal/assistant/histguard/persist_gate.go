package histguard

import "sync"

// DefaultMaxPersists bounds how many background conversation-history page stores
// (across write-through reads and the background sweep) run at once. Staying below
// PoolBackground's capacity keeps history persistence from starving other
// background loops (usage, metrics, search, session snapshots) on the same pool.
const DefaultMaxPersists = 2

// PersistGate deduplicates in-flight conversation-history page persistence per key
// and caps total concurrent stores across callers. The zero PersistGate is ready
// to use with DefaultMaxPersists.
type PersistGate[K comparable] struct {
	mu        sync.Mutex
	max       int
	inFlight  map[K]struct{}
	contended bool
}

// TryAcquire claims a slot for key if key is not already persisting and fewer than
// the configured maximum stores are active. When a caller is skipped because key
// is already active or the concurrency cap is reached, the gate records contention
// so the next release invokes wake (when non-nil) to trigger a follow-up sweep.
// The returned release function is idempotent.
func (g *PersistGate[K]) TryAcquire(key K) (release func(wake func()), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	limit := g.max
	if limit <= 0 {
		limit = DefaultMaxPersists
	}
	if _, busy := g.inFlight[key]; busy || len(g.inFlight) >= limit {
		g.contended = true
		return nil, false
	}
	if g.inFlight == nil {
		g.inFlight = make(map[K]struct{}, limit)
	}
	g.inFlight[key] = struct{}{}
	var once sync.Once
	return func(wake func()) {
		once.Do(func() {
			g.mu.Lock()
			delete(g.inFlight, key)
			shouldWake := g.contended
			g.contended = false
			g.mu.Unlock()
			if shouldWake && wake != nil {
				wake()
			}
		})
	}, true
}

// Len reports how many stores are currently active.
func (g *PersistGate[K]) Len() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.inFlight)
}
