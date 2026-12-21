package compactbeforeinput

import (
	"context"
	"log"
	"maps"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	// Give the ten-minute compact timeout five more minutes to settle after a crash.
	probeLease      = 15 * time.Minute
	recoverySpacing = 10 * time.Minute
)

// AgyQuotaGate keeps account backoff separate from per-session latches. Sessions may be
// refreshed, pruned or replaced during a quota outage. Only a probe can close it.
type AgyQuotaGate struct {
	mu      sync.RWMutex
	state   devicewire.AgyIdleQuotas
	durable bool
	peer    *rpc.Peer
	logger  *log.Logger
	pending map[string]devicewire.AgyIdleQuota
	probing map[string]bool
}

// Restore installs the snapshot and connection that supplied it. An absent
// snapshot denotes an older manager. A new snapshot requires acknowledged saves.
func (g *AgyQuotaGate) Restore(state *devicewire.AgyIdleQuotas, peer *rpc.Peer, logger *log.Logger) {
	if state == nil {
		return // Older manager. Still enforce backoff for the lifetime of this node.
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = *state
	g.durable = true
	g.peer, g.logger = peer, logger
}

// Keep unacknowledged terminal results effective locally. Reservations only
// take effect after the manager confirms the write.
func (g *AgyQuotaGate) history(scope string) devicewire.AgyIdleQuota {
	if q, ok := g.pending[scope]; ok {
		return q
	}
	return g.state.Scopes[scope]
}

func cooldown(failures int) time.Duration {
	return 15 * time.Minute << min(3, max(0, failures-1))
}

// canStart is called both before spending a sweep slot and under the admission
// lock. The lease bounds a crashed probe. A live one owns its slot until done,
// even if the clock jumps forward or the runtime reports a checkpoint.
func (g *AgyQuotaGate) canStart(scope string, now time.Time) bool {
	q := g.history(scope)
	if q.Failures > 0 {
		return !g.probing[scope] && now.Sub(q.FailedAt) >= cooldown(q.Failures) &&
			now.Sub(q.LastStart) >= probeLease
	}
	return now.Sub(q.LastStart) >= recoverySpacing && now.Sub(q.PreviousStart) >= time.Hour
}

// Ready checks admission without consuming a start and reports whether a failed
// session can still use its previous idle qualification.
func (g *AgyQuotaGate) Ready(scope string, row proto.Session, now time.Time) (ready, retry bool) {
	// An optional pre-input compact must never queue behind a manager write.
	if !g.mu.TryRLock() {
		return false, false
	}
	defer g.mu.RUnlock()
	q := g.history(scope)
	// A failed compact can advance updated_at. Reuse its established idle
	// eligibility through the same settlement grace as the success watermark.
	return g.canStart(scope, now), q.Failures > 0 && q.RetrySession == row.SessionID &&
		!row.UpdatedAt.After(q.FailedAt.Add(5*time.Second))
}

// AgyQuotaPermit identifies an admitted automatic compact until it settles.
type AgyQuotaPermit struct {
	scope string
	probe bool
	start time.Time
}

// IsProbe reports whether recovery needs the final result of this compact.
func (p AgyQuotaPermit) IsProbe() bool { return p.probe }

// Reserve admits healthy work locally. A probe or paced recovery start must
// first win its revision at the manager.
func (g *AgyQuotaGate) Reserve(scope string, now time.Time) (AgyQuotaPermit, bool) {
	if !g.mu.TryRLock() {
		return AgyQuotaPermit{}, false
	}
	q := g.history(scope)
	g.mu.RUnlock()
	permit := AgyQuotaPermit{scope: scope, start: now}
	if q.Failures == 0 && now.Sub(q.LastStart) >= time.Hour {
		return permit, true // Healthy traffic needs no manager round trip.
	}
	if !g.mu.TryLock() {
		return AgyQuotaPermit{}, false
	}
	defer g.mu.Unlock()
	if !g.canStart(scope, now) {
		return AgyQuotaPermit{}, false
	}
	q = g.history(scope)
	permit.probe = q.Failures > 0
	q.PreviousStart, q.LastStart = q.LastStart, now.UTC()
	if !g.write(scope, q) {
		return AgyQuotaPermit{}, false
	}
	if permit.probe {
		if g.probing == nil {
			g.probing = make(map[string]bool)
		}
		g.probing[scope] = true
	}
	return permit, true
}

// Finish sees only the terminal result, never a send acknowledgement
// or checkpoint. Late failures of parallel pre-outage starts count just once.
func (g *AgyQuotaGate) Finish(p AgyQuotaPermit, id string, now time.Time, success, quota bool) {
	if !p.probe && !quota {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	q := g.history(p.scope)
	if p.probe {
		delete(g.probing, p.scope)
		if !q.LastStart.Equal(p.start) || q.Failures == 0 {
			return
		}
	} else if q.Failures > 0 || p.start.Before(q.LastStart) {
		return
	}
	if success {
		q = devicewire.AgyIdleQuota{LastStart: p.start.UTC()}
	} else {
		q = devicewire.AgyIdleQuota{Failures: min(q.Failures+1, 4), FailedAt: now.UTC(), RetrySession: id}
	}
	if g.pending == nil {
		g.pending = make(map[string]devicewire.AgyIdleQuota)
	}
	g.pending[p.scope] = q
	g.write("", devicewire.AgyIdleQuota{})
}

// write runs under the quota gate only, never the session-state lock.
// Save pending results together with an optional reservation.
func (g *AgyQuotaGate) write(scope string, reservation devicewire.AgyIdleQuota) bool {
	next := g.state
	next.Scopes = maps.Clone(next.Scopes)
	if next.Scopes == nil {
		next.Scopes = make(map[string]devicewire.AgyIdleQuota)
	}
	maps.Copy(next.Scopes, g.pending)
	if scope != "" {
		next.Scopes[scope] = reservation
	}
	if g.durable {
		if g.peer == nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var reply devicewire.SaveAgyIdleQuotasReply
		if err := g.peer.Call(ctx, devicewire.MethodSaveAgyIdleQuotas, next, &reply); err != nil {
			if g.logger != nil {
				g.logger.Printf("agy: persisting idle compaction quota: %v", err)
			}
			return false
		}
		if !reply.Saved {
			// The revision covers the whole machine. Keep results for accounts
			// the winning write did not touch, but never overwrite its lease.
			// UTC timestamps compare identically after the wire round trip.
			for key := range g.pending {
				if reply.State.Scopes[key] != g.state.Scopes[key] {
					delete(g.pending, key)
				}
			}
			g.state = reply.State
			return false
		}
		next.Revision = reply.State.Revision
	}
	g.state, g.pending = next, nil
	return true
}

// Flush retries unacknowledged terminal results on the next sweep.
func (g *AgyQuotaGate) Flush() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.pending) != 0 {
		g.write("", devicewire.AgyIdleQuota{})
	}
}
