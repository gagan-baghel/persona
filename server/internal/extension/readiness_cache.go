package extension

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"sort"
	"strconv"
	"sync"
)

// readinessCache is what the dependency check last said of every extension (#18578): whether its settings, secrets
// and dependencies are complete. The plugins' lease round asks it every ten minutes for every machine; answering from
// memory keeps that round off the database. An answer holds for the registry state it was read for (readinessKey:
// each extension's record, settings epoch and in-memory state), so a write through the registry (a secret set or
// deleted, a configuration, a switch on or off, an install) makes the next ask read again.
type readinessCache struct {
	mu        sync.Mutex
	valid     bool
	key       uint64
	ready     map[string]bool
	refreshes chan struct{} // closed when the running refresh ends; nil when none runs
}

// readinessKey identifies the registry state a readiness answer holds for.
func (r *Registry) readinessKey() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]string, 0, len(r.extensions))
	for id := range r.extensions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	h := fnv.New64a()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	for _, id := range ids {
		p := r.extensions[id]
		write(id)
		write(strconv.FormatUint(r.settingsEpoch[id], 10))
		write(strconv.Itoa(r.settingsActive[id]))
		fmt.Fprintf(h, "%p", p) // the record itself: a change that replaces it
		write("")
		write(strconv.FormatBool(p.Record.Enabled))
		write(p.Record.Version)
		write(p.Problem)
		_, _ = h.Write(p.Record.Config)
		write("")
		_, isDev := r.devSecrets[id]
		write(strconv.FormatBool(isDev))
	}
	return h.Sum64()
}

// LeaseReadiness says, for every extension, whether its dependency check finds nothing missing, from memory while the
// registry has not changed since it last read it. A changed registry is read again under ctx (the caller bounds it):
// when that fails (a database error reading the secrets), the answer is unknown and err says why; nothing stale is
// returned as known. The map is the caller's.
func (r *Registry) LeaseReadiness(ctx context.Context) (map[string]bool, error) {
	return r.leaseReadiness(ctx, true)
}

// leaseReadiness is LeaseReadiness with the choice of waiting for a refresh another caller started. A background
// prewarm passes false: the running refresh publishes its answer, and the next ask reads again if the registry
// changed after that refresh captured its key. Not waiting also keeps a caller outside a test bubble from selecting
// on a refresh channel created inside one.
func (r *Registry) leaseReadiness(ctx context.Context, waitForRunning bool) (map[string]bool, error) {
	c := &r.readiness
	for {
		key := r.readinessKey()
		c.mu.Lock()
		if c.valid && c.key == key {
			out := maps.Clone(c.ready)
			c.mu.Unlock()
			return out, nil
		}
		if wait := c.refreshes; wait != nil {
			if !waitForRunning {
				c.mu.Unlock()
				return nil, nil
			}
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		c.refreshes = done
		c.mu.Unlock()
		ready, err := r.readReadiness(ctx)
		c.mu.Lock()
		c.refreshes = nil
		close(done)
		if err == nil {
			c.valid, c.key, c.ready = true, key, ready
		}
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return maps.Clone(ready), nil
	}
}

// RefreshLeaseReadiness reads the readiness again now when the registry changed (after a write, or at start), so the
// next lease round answers from memory. Best effort: an error leaves the next ask to read again, and a refresh
// already running is left to finish rather than waited for.
func (r *Registry) RefreshLeaseReadiness(ctx context.Context) error {
	_, err := r.leaseReadiness(ctx, false)
	return err
}

// readReadiness runs the dependency check of every extension, as Missing does; a database error reading any secret
// makes the whole answer unknown.
func (r *Registry) readReadiness(ctx context.Context) (map[string]bool, error) {
	g := r.dependencyGraph(ctx)
	out := make(map[string]bool, len(g.nodes))
	for id := range g.nodes {
		out[id] = len(g.problems(id)) == 0
		if g.err != nil {
			return nil, g.err
		}
	}
	return out, nil
}
