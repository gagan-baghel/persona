package netaddr

import (
	"context"
	"slices"
	"time"
)

// These are scheduling settings, not measured response-time guarantees.
const (
	watchWindow  = time.Second
	pollInterval = time.Minute
)

// Watch signals an initial snapshot, coalesces interface changes, and polls for recovery until cancellation.
func Watch(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	if ctx.Err() != nil {
		close(out)
		return out
	}
	events := watchEvents(ctx)
	go func() {
		defer close(out)
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		runWatch(ctx, out, events, ticker.C, List, watchWindow)
	}()
	return out
}

func notify(out chan<- struct{}) {
	select {
	case out <- struct{}{}:
	default:
	}
}

func runWatch(ctx context.Context, out chan<- struct{}, events <-chan struct{}, ticks <-chan time.Time, list func() ([]Addr, error), window time.Duration) {
	notify(out)
	previous, err := list()
	havePrevious := err == nil
	previous = comparableSnapshot(previous)
	timer := time.NewTimer(window)
	timer.Stop()
	defer timer.Stop()
	var ready <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				events = nil
				continue
			}
		case <-ticks:
			if current, err := list(); err == nil {
				current = comparableSnapshot(current)
				if havePrevious && slices.Equal(previous, current) {
					continue
				}
				previous, havePrevious = current, true
			}
		case <-ready:
			notify(out)
			ready = nil
			continue
		}
		if ready == nil {
			timer.Reset(window)
			ready = timer.C
		}
	}
}

// Ignore finite lifetime countdowns, preserving expiry and infinite lifetimes.
func comparableSnapshot(addrs []Addr) []Addr {
	out := slices.Clone(addrs)
	for i := range out {
		if out[i].PreferredLifetime != 0 && out[i].PreferredLifetime != InfiniteLifetime {
			out[i].PreferredLifetime = 1
		}
		if out[i].ValidLifetime != 0 && out[i].ValidLifetime != InfiniteLifetime {
			out[i].ValidLifetime = 1
		}
	}
	slices.SortFunc(out, compareIdentity)
	return out
}
