package tooltelemetry

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

type dailyRow struct {
	Day             string                            `json:"day"`
	Kind            assistantwire.CapabilityUsageKind `json:"kind"`
	Name            string                            `json:"name"`
	Scene           string                            `json:"scene"`
	CallsTotal      int64                             `json:"calls_total"`
	CallsDirect     int64                             `json:"calls_direct"`
	CallsFolded     int64                             `json:"calls_folded"`
	CallsDiscovered int64                             `json:"calls_discovered"`
	CallsError      int64                             `json:"calls_error"`
	TotalDurationMS int64                             `json:"total_duration_ms"`
	LastUsedAt      time.Time                         `json:"last_used_at"`
}

const upsertDaily = `
INSERT INTO capability_usage_daily (
    manager_id, day, kind, name, scene, calls_total, calls_direct, calls_folded, calls_discovered, calls_error, total_duration_ms, last_used_at
)
SELECT $1, day, kind, name, scene, calls_total, calls_direct, calls_folded, calls_discovered, calls_error, total_duration_ms, last_used_at
FROM jsonb_to_recordset($2::jsonb) AS batch (
    day date, kind text, name text, scene text, calls_total bigint, calls_direct bigint, calls_folded bigint,
    calls_discovered bigint, calls_error bigint, total_duration_ms bigint, last_used_at timestamptz
)
ORDER BY day, kind, name, scene
ON CONFLICT (manager_id, day, kind, name, scene) DO UPDATE SET
    calls_total = capability_usage_daily.calls_total + excluded.calls_total,
    calls_direct = capability_usage_daily.calls_direct + excluded.calls_direct,
    calls_folded = capability_usage_daily.calls_folded + excluded.calls_folded,
    calls_discovered = capability_usage_daily.calls_discovered + excluded.calls_discovered,
    calls_error = capability_usage_daily.calls_error + excluded.calls_error,
    total_duration_ms = capability_usage_daily.total_duration_ms + excluded.total_duration_ms,
    last_used_at = greatest(capability_usage_daily.last_used_at, excluded.last_used_at)`

func (c *Component) flush(closing bool) {
	c.mu.Lock()
	pending := c.pending
	c.closed = closing
	c.pending = nil
	c.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	store := c.database()
	if store == nil {
		c.logf("capability telemetry: dropped %d buckets: database unavailable", len(pending))
		return
	}
	rows := make([]dailyRow, 0, len(pending))
	for key, row := range pending {
		row.Day, row.Kind, row.Name, row.Scene = key.day.Format(time.DateOnly), key.kind, key.name, key.scene
		rows = append(rows, row)
	}
	ctx, cancel := context.WithTimeout(db.Background(context.Background()), flushTimeout)
	defer cancel()
	raw, err := json.Marshal(rows)
	if err == nil {
		err = store.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, upsertDaily, c.managerID, raw)
			return err
		})
	}
	if err != nil {
		// A failed batch is disposable. Retrying an uncertain commit could add the same counters twice.
		c.logf("capability telemetry: flush %d buckets: %v", len(rows), err)
	}
}
