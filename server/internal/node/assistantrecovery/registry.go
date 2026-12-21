// Package assistantrecovery holds the node-free strategy behind assistant recovery: failure classification,
// recovery reason selection, ordered fallback-model choice with context-window fit, fallback timing/identity rules,
// and the impossible-usage transcript repair. Every declaration here is a pure function or a value the caller owns;
// the node root keeps the maps, locks, persistence, process ownership and notification shell around these cores.
//
// It also owns the one stateful, node-free piece of the cross-generation recovery table: Registry. A resident node
// builds one Registry for its whole process and shares it across every Node generation, so a recovery recorded in the
// disconnect/adoption gap lives under one lock instead of being aliased to the dying Node's mutex (W5-5, #33387).
//
// This is a refactor-split extraction from the node root package's assistant_recovery.go, assistant_model_recovery.go,
// assistant_fallback_hold.go, assistant_fallback_window.go and assistant_usage.go (Wave 5 W5-2, Tracking Issue
// #33387). It must never import the node root package, nodecmd or the manager assistant package: that would form an
// import cycle and pull process/IO state into the strategy core.
//
//persona:layer library
package assistantrecovery

import "sync"

// Registry is the process-long single authority for the recovery table a resident node shares across the Node
// generations that serve successive manager connections. A fresh Registry already has a published (non-nil) empty
// table: the handover must be able to publish that empty table before it drains the processes, so a first failure in
// the disconnect/adoption gap allocates the same table the next generation reads instead of a private copy (#33387).
//
// The value type R is the node root's recovery chain; this package must not name that type, so the registry is generic
// over it. The mutex is the one cross-generation lock for the table and for the chain fields the handover migrates.
// Compound sections that also touch the node's process directory acquire the node mutex first and then Registry's
// lock (order node-mu -> registry-mu); Registry never calls back into the node, so the reverse order is impossible.
type Registry[R any] struct {
	mu    sync.Mutex
	table map[string]R
}

// NewRegistry builds a Registry with its empty table already published.
func NewRegistry[R any]() *Registry[R] {
	return &Registry[R]{table: make(map[string]R)}
}

// Lock takes the registry's master lock. Pair every Lock with Unlock. Use it for a compound read-modify-write of the
// table and the values it holds; the caller may reach Table while locked.
func (r *Registry[R]) Lock() { r.mu.Lock() }

// Unlock releases the registry's master lock.
func (r *Registry[R]) Unlock() { r.mu.Unlock() }

// Table returns the live table. The caller must hold Lock for as long as it reads or mutates the map.
func (r *Registry[R]) Table() map[string]R { return r.table }

// Lookup returns id's entry, or the zero value of R (nil for a pointer type) when absent.
func (r *Registry[R]) Lookup(id string) R {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.table[id]
}

// Get returns the entry for id and whether it is present.
func (r *Registry[R]) Get(id string) (R, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.table[id]
	return v, ok
}

// Set stores id's entry.
func (r *Registry[R]) Set(id string, v R) {
	r.mu.Lock()
	r.table[id] = v
	r.mu.Unlock()
}

// Delete removes id's entry.
func (r *Registry[R]) Delete(id string) {
	r.mu.Lock()
	delete(r.table, id)
	r.mu.Unlock()
}

// Pop removes and returns id's entry (and whether it was present).
func (r *Registry[R]) Pop(id string) (R, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.table[id]
	if ok {
		delete(r.table, id)
	}
	return v, ok
}

// DeleteIf removes id atomically when present and match(v) holds. If mutate is non-nil it runs on v under the same
// lock before deletion, so a compare-mutate-delete sequence is one critical section.
func (r *Registry[R]) DeleteIf(id string, match func(R) bool, mutate func(R)) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.table[id]
	if !ok || !match(v) {
		return false
	}
	if mutate != nil {
		mutate(v)
	}
	delete(r.table, id)
	return true
}

// Len reports the number of entries.
func (r *Registry[R]) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.table)
}

// Range visits every entry while holding the lock. fn must not re-enter the Registry or call into the node; return
// false to stop early.
func (r *Registry[R]) Range(fn func(id string, v R) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, v := range r.table {
		if !fn(id, v) {
			return
		}
	}
}

// Clone returns a shallow copy of the table.
func (r *Registry[R]) Clone() map[string]R {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]R, len(r.table))
	for id, v := range r.table {
		out[id] = v
	}
	return out
}

// Replace installs m as the table and returns the previous one. It is for deterministic test setup only; production
// code mutates the live table under Lock.
func (r *Registry[R]) Replace(m map[string]R) map[string]R {
	r.mu.Lock()
	defer r.mu.Unlock()
	old := r.table
	if m == nil {
		m = make(map[string]R)
	}
	r.table = m
	return old
}
