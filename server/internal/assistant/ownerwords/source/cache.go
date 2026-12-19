package source

import (
	"context"
	"errors"
	"time"
)

const (
	ownerCacheBytes    = 24 << 20
	ownerHandoffBytes  = 24 << 20         // a result larger than this is not retained even in the short handoff slot
	ownerHandoffIdle   = 3 * time.Minute  // a page request usually follows immediately; an idle handoff is short-lived
	ownerHandoffMaxAge = 10 * time.Minute // absolute from completion; use never extends it
)

// scanCached shares in-flight reads but admits only bounded, completed scans to the result cache. An oversized or
// limited finished scan may still be found in the short handoff map, so a timed-out caller or the next page does not
// immediately read the fleet again.
func (r *Reader) scanCached(ctx context.Context, key ownerScanKey, targets func() []ownerTarget) (*ownerScan, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, errors.New("owner_messages: reader stopped")
	}
	sc := r.cachedLocked(key, time.Now())
	r.mu.Unlock()
	if sc == nil {
		list := targets()
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, errors.New("owner_messages: reader stopped")
		}
		now := time.Now()
		sc = r.cachedLocked(key, now)
		if sc == nil {
			// Bound in-flight windows too; do not evict a scan that callers still share.
			if len(r.scans) >= ownerCacheMax && !r.dropOldest() {
				r.mu.Unlock()
				return nil, errStillReading
			}
			scanCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
			sc = &ownerScan{done: make(chan struct{}), cancel: cancel}
			r.scans[key] = sc
			r.reads.Add(1)
			go func() {
				defer r.reads.Done()
				defer cancel()
				r.scan(scanCtx, key, list, sc)
			}()
		}
		r.mu.Unlock()
	}
	select {
	case <-sc.done:
		return sc, nil
	case <-ctx.Done():
		return nil, errStillReading
	}
}

// cachedLocked returns a fresh normal or handoff read and renews a handoff's idle lease. Called with r.mu.
func (r *Reader) cachedLocked(key ownerScanKey, now time.Time) *ownerScan {
	r.expireScansAt(now)
	if sc := r.scans[key]; sc != nil {
		return sc
	}
	sc := r.handoffs[key]
	if sc == nil {
		return nil
	}
	if !r.handoffFresh(sc, now) {
		delete(r.handoffs, key)
		return nil
	}
	sc.handoffIdle = now
	r.armExpiryLocked()
	return sc
}

// finishScan publishes immutable results before waking waiters, then enforces all cache bounds under the same lock.
func (r *Reader) finishScan(key ownerScanKey, sc *ownerScan) {
	sc.bytes = ownerSize(sc.lines, ownerCacheBytes) + ownerSize(sc.evidence.proofs, ownerCacheBytes) +
		ownerSize(sc.disk, ownerCacheBytes) + ownerSize(sc.unread, ownerCacheBytes) + ownerSize(sc.incomplete, ownerCacheBytes)
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	sc.at = now
	sc.cancel = nil // A cached result must not retain the caller's context tree.
	close(sc.done)
	if r.closed {
		delete(r.scans, key)
		delete(r.handoffs, key)
		return
	}
	retain := ownerRetainBytes
	r.expireScansAt(now)
	if sc.limited || sc.bytes > retain || sc.bytes > ownerCacheBytes {
		delete(r.scans, key)
		if sc.bytes <= ownerHandoffBytes {
			r.putHandoffLocked(key, sc, now)
		}
	} else {
		for r.cacheBytes() > ownerCacheBytes {
			if !r.dropOldest() {
				break
			}
		}
	}
	r.armExpiryLocked()
}

// putHandoffLocked keeps only the newest oversized result: there is one handoff slot, so two large windows paged in
// turn displace each other and the displaced one is read again on its next call. Its absolute deadline starts at read
// completion and is not moved when callers renew the idle lease. Called with r.mu.
func (r *Reader) putHandoffLocked(key ownerScanKey, sc *ownerScan, now time.Time) {
	clear(r.handoffs)
	sc.handoffIdle = now
	sc.handoffUntil = now.Add(ownerHandoffMaxAge)
	r.handoffs[key] = sc
}

func (r *Reader) handoffFresh(sc *ownerScan, now time.Time) bool {
	return !sc.handoffUntil.IsZero() && now.Before(sc.handoffUntil) && now.Sub(sc.handoffIdle) < ownerHandoffIdle
}

func (r *Reader) cacheBytes() int {
	n := 0
	for _, sc := range r.scans {
		if sc.finished() {
			n += sc.bytes
		}
	}
	return n
}

func (r *Reader) dropOldest() bool {
	var oldest ownerScanKey
	var at time.Time
	found := false
	for k, sc := range r.scans {
		if sc.finished() && (!found || sc.at.Before(at)) {
			oldest, at, found = k, sc.at, true
		}
	}
	if found {
		delete(r.scans, oldest)
	}
	return found
}

func (r *Reader) expireScans() { r.expireScansAt(time.Now()) }

func (r *Reader) expireScansAt(now time.Time) {
	for k, sc := range r.scans {
		if sc.staleAt(now) {
			delete(r.scans, k)
		}
	}
	for k, sc := range r.handoffs {
		if !r.handoffFresh(sc, now) {
			delete(r.handoffs, k)
		}
	}
}

// staleAt is the normal cache TTL at now.
func (sc *ownerScan) staleAt(now time.Time) bool {
	return sc.finished() && now.Sub(sc.at) >= ownerCacheTTL
}

// armExpiryLocked owns one timer, set to the earliest normal or handoff deadline. Idle readers have no timer.
// Called with r.mu.
func (r *Reader) armExpiryLocked() {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.closed {
		return
	}
	var next time.Time
	consider := func(at time.Time) {
		if !at.IsZero() && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	for _, sc := range r.scans {
		if sc.finished() {
			consider(sc.at.Add(ownerCacheTTL))
		}
	}
	for _, sc := range r.handoffs {
		consider(sc.handoffIdle.Add(ownerHandoffIdle))
		consider(sc.handoffUntil)
	}
	if !next.IsZero() {
		r.timer = time.AfterFunc(time.Until(next), func() {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.expireScans()
			r.armExpiryLocked()
		})
	}
}

// Close releases cached scans and handoffs, the expiry timer, cancels reads, and waits for their workers. It is safe
// to repeat.
func (r *Reader) Close() {
	r.mu.Lock()
	r.closed = true
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	for _, sc := range r.scans {
		if sc.cancel != nil {
			sc.cancel()
		}
	}
	clear(r.scans)
	clear(r.handoffs)
	r.mu.Unlock()
	r.reads.Wait()
}
