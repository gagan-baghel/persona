// Package devicelist shares recent hub inventory reads between the assistant's display requests.
//
//persona:layer application
package devicelist

import (
	"context"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	ttl         = 3 * time.Second
	readTimeout = 10 * time.Second
)

// Cache owns the last successful inventory and coalesces concurrent display reads.
// A nil or zero cache always reads from the source.
type Cache[T any] struct {
	now func() time.Time

	mu      sync.Mutex
	at      time.Time
	reply   T
	gen     uint64
	started uint64
	stored  uint64
	group   singleflight.Group
}

// New creates an empty cache using the supplied clock.
func New[T any](now func() time.Time) *Cache[T] {
	return &Cache[T]{now: now}
}

type cachedDevicesKey struct{}

// WithCachedDevices lets a read-only view reuse the hub's recent inventory (#22242).
func WithCachedDevices(ctx context.Context) context.Context {
	return context.WithValue(ctx, cachedDevicesKey{}, true)
}

// LiveContext removes the cache opt-in and reports whether one was present.
func LiveContext(ctx context.Context) (context.Context, bool) {
	if ctx.Value(cachedDevicesKey{}) == true {
		return context.WithValue(ctx, cachedDevicesKey{}, false), true
	}
	return ctx, false
}

// Invalidate discards the inventory and prevents in-flight reads from restoring it.
func (c *Cache[T]) Invalidate() {
	if c == nil {
		return
	}
	var zero T
	c.mu.Lock()
	c.reply, c.stored = zero, 0
	c.gen++
	c.mu.Unlock()
}

// Read uses fetch for live reads and cache misses. Live reads refill the cache.
// Only display reads can use the stored reply or join a flight.
func (c *Cache[T]) Read(ctx context.Context, fetch func(context.Context) (T, error)) (T, error) {
	reply, err, _ := c.read(ctx, fetch)
	return reply, err
}

// read also reports whether the reply came from a stored snapshot.
func (c *Cache[T]) read(ctx context.Context, fetch func(context.Context) (T, error)) (T, error, bool) {
	if c == nil || c.now == nil {
		reply, err := fetch(ctx)
		return reply, err, false
	}
	var zero T
	cached := ctx.Value(cachedDevicesKey{}) == true
	if cached {
		if err := ctx.Err(); err != nil {
			return zero, err, false
		}
	}
	c.mu.Lock()
	gen := c.gen
	if !cached {
		c.mu.Unlock()
		reply, err := c.refresh(ctx, gen, fetch)
		return reply, err, false
	}
	if c.stored != 0 && c.now().Sub(c.at) < ttl {
		reply := c.reply
		c.mu.Unlock()
		return reply, nil, true
	}

	// Join the flight before a concurrent refresh can store its reply and finish.
	type result struct{ reply T }
	ch := c.group.DoChan(strconv.FormatUint(gen, 10), func() (any, error) {
		// A caller leaving must not cancel the other callers' read (#22242).
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
		defer cancel()
		reply, err := c.refresh(fetchCtx, gen, fetch)
		return result{reply}, err
	})
	c.mu.Unlock()
	select {
	case <-ctx.Done():
		return zero, ctx.Err(), false
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err, false
		}
		return res.Val.(result).reply, nil, false
	}
}

func (c *Cache[T]) refresh(ctx context.Context, gen uint64, fetch func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	c.started++
	seq := c.started
	c.mu.Unlock()

	reply, err := fetch(ctx)
	if err != nil {
		return reply, err
	}
	c.mu.Lock()
	// An older read must not undo an invalidation or replace a newer reply (#22242).
	if c.gen == gen && c.stored < seq {
		c.reply, c.at, c.stored = reply, c.now(), seq
	}
	c.mu.Unlock()
	return reply, nil
}
