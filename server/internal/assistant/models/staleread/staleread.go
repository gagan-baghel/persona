// Package staleread remembers the results of slow reads (a gateway's quota, #35400): a result younger than its
// policy's fresh age is answered as it is; one younger than its stale age is answered at once while a read refreshes
// it; anything older, or a forced read, waits for a read. A read runs apart from the caller that started it, bounded
// by the policy's timeout, so a caller that gives up does not waste it, and only one read per flight key runs at a time.
//
//persona:layer library
package staleread

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Policy is how long a result is answered as it is, answered while it is refreshed, and how long a read may take.
type Policy struct {
	fresh, stale, timeout time.Duration
}

// NewPolicy is the policy that answers a result younger than fresh as it is and one younger than stale while it is
// refreshed, and bounds a read by timeout (zero: no bound of its own).
func NewPolicy(fresh, stale, timeout time.Duration) Policy {
	return Policy{fresh: fresh, stale: stale, timeout: timeout}
}

// Cache holds the remembered results by key. The zero Cache is empty and ready; do not copy a Cache after first use.
type Cache[V any] struct {
	mu     sync.Mutex
	m      map[string]remembered[V]
	flight singleflight.Group
}

type remembered[V any] struct {
	v  V
	at time.Time
}

// Get is key's result. A remembered one counts only when match accepts it (nil accepts all). read runs under flight
// (several keys may share a read, or one key have several by flight), with a context apart from ctx; its result is
// remembered under key unless it fails. A caller whose ctx ends first gets ctx's error while the read goes on.
func (c *Cache[V]) Get(ctx context.Context, p Policy, key, flight string, force bool, match func(V) bool, read func(context.Context) (V, error)) (V, error) {
	if v, age, ok := c.Recall(key); ok && !force && (match == nil || match(v)) && age < max(p.fresh, p.stale) {
		if age >= p.fresh {
			c.start(ctx, p, key, flight, read) // nobody waits on it: the next Get finds its result
		}
		return v, nil
	}
	select {
	case r := <-c.start(ctx, p, key, flight, read):
		v, _ := r.Val.(V)
		return v, r.Err
	case <-ctx.Done():
		var zero V
		return zero, ctx.Err()
	}
}

func (c *Cache[V]) start(ctx context.Context, p Policy, key, flight string, read func(context.Context) (V, error)) <-chan singleflight.Result {
	return c.flight.DoChan(flight, func() (any, error) {
		rctx, cancel := context.WithoutCancel(ctx), context.CancelFunc(func() {})
		if p.timeout > 0 {
			rctx, cancel = context.WithTimeout(rctx, p.timeout)
		}
		defer cancel()
		v, err := read(rctx)
		if err == nil {
			c.PutAt(key, v, time.Now())
		}
		return v, err
	})
}

// Recall is key's remembered result and its age, however old.
func (c *Cache[V]) Recall(key string) (V, time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[key]
	return r.v, time.Since(r.at), ok
}

// PutAt remembers v under key as read at at.
func (c *Cache[V]) PutAt(key string, v V, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]remembered[V]{}
	}
	c.m[key] = remembered[V]{v: v, at: at}
}
