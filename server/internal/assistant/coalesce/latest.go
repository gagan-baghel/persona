// Package coalesce keeps only the newest pending value per key for a single ordered consumer, so a producer faster
// than the consumer holds one value per key instead of one per event, and never waits on the consumer for a key that
// already has a value waiting.
//
//persona:layer library
package coalesce

import "sync"

// Latest keeps, for each key, only the newest value still waiting to be handed over, with at most one drain per key
// waiting in the caller's queue. The first value of a key queues a drain; a value that comes while it waits takes the
// waiting one's place, so the queue does not grow and the replaced value is no longer referenced. The drain hands over
// whatever value is newest when the queue runs it and forgets it, and a value put after that queues a new drain, so
// the newest value of every key is always handed over, including one that came while the last one was handled. A
// drain runs where the key's first waiting value was queued: work queued after it keeps its place behind it.
//
// The zero Latest is ready to use. It must not be copied after first use.
type Latest[K comparable, V any] struct {
	mu      sync.Mutex
	pending map[K]V // by key: the newest value not handed over yet
}

// Put keeps v as key's newest value, in place of one still waiting. When no drain waits for key, it calls enqueue
// (outside the lock) with one that, run by the queue, hands key's newest value to handle. While a drain waits, Put only
// replaces the value: it never calls enqueue, so it does not wait on a busy queue. Every Put of a key passes the same
// enqueue and handle; the drain uses those of the Put that queued it.
func (l *Latest[K, V]) Put(key K, v V, enqueue func(drain func()), handle func(V)) {
	if !l.keep(key, v) {
		return
	}
	enqueue(func() {
		if newest, ok := l.take(key); ok {
			handle(newest)
		}
	})
}

// Waiting is how many keys have a value waiting.
func (l *Latest[K, V]) Waiting() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.pending)
}

// keep stores v as key's newest value and reports whether no drain waited for key yet.
func (l *Latest[K, V]) keep(key K, v V) (first bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending == nil {
		l.pending = map[K]V{}
	}
	_, waiting := l.pending[key]
	l.pending[key] = v // the value it replaces is no longer referenced from here
	return !waiting
}

// take hands over key's newest value and forgets it: the entry is deleted, its slot cleared, so nothing here keeps the
// value once the caller is done with it, and the key's next value queues a new drain.
func (l *Latest[K, V]) take(key K) (V, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	v, ok := l.pending[key]
	if ok {
		delete(l.pending, key)
	}
	return v, ok
}
