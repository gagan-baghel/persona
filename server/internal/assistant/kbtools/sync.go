package kbtools

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/meetingtools"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

type syncReader interface {
	KBSyncIncidents(context.Context) ([]connectorwire.SyncIncident, error)
}

func NewWithSync(h Host, backend any) *Component {
	c := New(h)
	c.syncSource, _ = backend.(syncReader)
	return c
}

func (c *Component) warnings(ctx context.Context) []map[string]any {
	out := []map[string]any{}
	if c.syncSource == nil || c.host.OutwardReader(ctx) || meetingtools.IsRoomScope(ctx) {
		return out
	}
	incidents, err := c.syncSource.KBSyncIncidents(ctx)
	if err != nil {
		out = append(out, map[string]any{"source": "sync", "health": "unknown", "lag_minutes": nil, "pending": nil, "channel": "", "coverage_14d": nil, "livelock": nil})
	}
	for _, i := range incidents {
		h, valid := i.Health.ForKnowledge()
		if !valid {
			continue
		}
		if h.State == connectorwire.SyncDisabled || h.State == connectorwire.SyncHealthy && (h.Pending == nil || *h.Pending == 0) && (h.Livelock == nil || !*h.Livelock) && (h.Coverage14d == nil || *h.Coverage14d >= 1) {
			continue
		}
		var lag any
		if !h.LastSuccessAt.IsZero() {
			lag = max(0, int(time.Since(h.LastSuccessAt)/time.Minute))
		}
		out = append(out, map[string]any{"source": i.Source, "health": h.State, "lag_minutes": lag, "pending": h.Pending, "channel": h.Channel, "coverage_14d": h.Coverage14d, "livelock": h.Livelock})
	}
	return out
}
