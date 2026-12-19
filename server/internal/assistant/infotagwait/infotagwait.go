// Package infotagwait keeps which assistant conversations have a turn that ended and is not tagged with its
// information categories yet (#13246, docs/assistant/health.md "Information categories"), and settles that wait when
// someone needs the answer instead of when a timer fires.
//
// While a turn waits to be tagged, the conversation's categories are not known, and the manager tells the node so on
// every send (categories_unknown). The node takes unknown as stricter than what its live process runs with: a
// process at work, a background task included, refuses the message, and an idle one is stopped and started cold.
// The turn used to be tagged only once it had stayed still for the done delay (a minute by default), so the owner's
// quick follow-up met one of the two every time; with a background Agent running it waited in the undelivered queue
// for minutes. Resolve lets the send tag the waiting turn itself, sharing one run with every other caller at the same
// time (the settle timer included), and waits a bounded time for it: the send then carries the categories the turn
// really has, and only a tagging that fails or is late leaves them unknown, which fails closed as before.
//
//persona:layer application
package infotagwait

import (
	"context"
	"sync"
	"time"
)

// Book is the conversations whose latest turn waits to be tagged, by session id. The zero Book is ready. Its lock is a
// leaf: no method calls out while holding it.
type Book struct {
	mu      sync.Mutex
	gen     uint64
	waiting map[string]uint64        // session id -> the turn end it waits on (gen when it was marked)
	flights map[string]chan struct{} // session id -> the tagging under way, closed when it is over
}

// Set marks conversation sid as waiting for its latest turn to be tagged (on), or as tagged (off). Each mark is a new
// turn end: a tagging that began before it does not clear it.
func (b *Book) Set(sid string, on bool) {
	if sid == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !on {
		delete(b.waiting, sid)
		return
	}
	if b.waiting == nil {
		b.waiting = map[string]uint64{}
	}
	b.gen++
	b.waiting[sid] = b.gen
}

// Has reports whether conversation sid waits for a turn to be tagged.
func (b *Book) Has(sid string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.waiting[sid]
	return ok
}

// Resolve settles conversation sid's wait and reports whether it is over: true at once when sid waits for nothing.
// Otherwise tag runs (or the run already under way is joined): it tags the conversation's latest turn and reports
// whether nothing is left to tag; false (the turn could not be read or tagged, or a newer turn is running) leaves sid
// waiting. The caller waits at most wait, or until ctx ends, and gets false when the run is not over by then. The run
// itself is not cut by the caller giving up: it goes on under ctx's values without its cancellation, so a slow tagging
// still settles the wait for the next caller. A turn that ends while the run is under way keeps sid waiting.
func (b *Book) Resolve(ctx context.Context, sid string, wait time.Duration, tag func(context.Context) bool) bool {
	if sid == "" {
		return true
	}
	done, waiting := b.begin(ctx, sid, tag)
	if !waiting {
		return true
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		return false
	case <-ctx.Done():
		return false
	}
	return !b.Has(sid)
}

// Start begins settling conversation sid's wait the way Resolve does, without anyone waiting for it: when a turn ends,
// so a send that comes soon after joins a tagging already under way instead of starting it on its own path. Nothing
// happens when sid waits for nothing or a run is already under way. It reports whether sid waits.
func (b *Book) Start(ctx context.Context, sid string, tag func(context.Context) bool) bool {
	if sid == "" {
		return false
	}
	_, waiting := b.begin(ctx, sid, tag)
	return waiting
}

// begin starts the run settling sid's wait, or finds the one under way, and returns the channel closed when that run is
// over. waiting is false when sid waits for nothing (no run).
func (b *Book) begin(ctx context.Context, sid string, tag func(context.Context) bool) (done chan struct{}, waiting bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gen, ok := b.waiting[sid]
	if !ok {
		return nil, false
	}
	done, running := b.flights[sid]
	if !running {
		done = make(chan struct{})
		if b.flights == nil {
			b.flights = map[string]chan struct{}{}
		}
		b.flights[sid] = done
		go b.run(context.WithoutCancel(ctx), sid, gen, done, tag)
	}
	return done, true
}

// run is one tagging of sid's turn end gen: it clears the wait only when tag settled it and no turn ended since.
func (b *Book) run(ctx context.Context, sid string, gen uint64, done chan struct{}, tag func(context.Context) bool) {
	settled := false
	defer func() {
		b.mu.Lock()
		if settled && b.waiting[sid] == gen {
			delete(b.waiting, sid)
		}
		delete(b.flights, sid)
		b.mu.Unlock()
		close(done)
	}()
	settled = tag(ctx)
}
