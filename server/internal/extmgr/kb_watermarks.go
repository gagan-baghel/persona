package extmgr

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

// Local health can require a database read. Share a snapshot across searches
// for one connector polling interval, rechecking visibility on every read.
type kbHealthCache struct {
	mu    sync.Mutex
	until time.Time
	rows  []connectorwire.SyncIncident
}

func (h *Manager) localKBHealth(ctx context.Context) ([]connectorwire.SyncIncident, error) {
	cache := &h.kbHealth
	cache.mu.Lock()
	defer cache.mu.Unlock()
	now := h.sourceHealthTime()
	if now.Before(cache.until) {
		return cache.rows, nil
	}
	rows, err := h.SourceSyncIncidents(ctx)
	if err == nil {
		cache.rows = rows
		cache.until = now.Add(30 * time.Second)
	}
	return rows, err
}

// KBSyncIncidents combines durable health with connector.status snapshots.
// Connector-reported watermarks never trigger notifications.
func (h *Manager) KBSyncIncidents(ctx context.Context) ([]connectorwire.SyncIncident, error) {
	if h.connectors == nil || h.kbOff() {
		return nil, nil
	}
	rows, err := h.localKBHealth(ctx)
	var out []connectorwire.SyncIncident
	seen := map[[4]string]bool{}
	add := func(i connectorwire.SyncIncident) {
		if !h.sourceArchiveEnabled(i.Source) {
			return
		}
		health, ok := i.Health.ForKnowledge()
		if !ok {
			return
		}
		// A quiet observation must not reserve the key ahead of a warning.
		if health.State == connectorwire.SyncDisabled || health.State == connectorwire.SyncHealthy &&
			(health.Pending == nil || *health.Pending == 0) && (health.Livelock == nil || !*health.Livelock) &&
			(health.Coverage14d == nil || *health.Coverage14d >= 1) {
			return
		}
		key := [4]string{i.Source, health.Channel, string(health.Stage), string(health.Subject)}
		if seen[key] {
			return
		}
		seen[key] = true
		i.Health = health
		out = append(out, i)
	}
	for _, i := range rows {
		add(i)
	}
	for _, c := range h.connectors.All() {
		if _, local := c.(localSourceSync); local {
			continue
		}
		m := c.Manifest()
		// Only program proxies guarantee a memory-only Status. Never poll a
		// built-in connector from the interactive search path.
		if !m.Proxy || !m.Has(connector.CapStatus) || !h.sourceArchiveEnabled(c.ID()) {
			continue
		}
		for _, health := range connector.StatusOf(ctx, c).SyncHealth {
			if health.Channel != "" {
				add(connectorwire.SyncIncident{Source: c.ID(), Health: health})
			}
		}
	}
	return out, err
}
