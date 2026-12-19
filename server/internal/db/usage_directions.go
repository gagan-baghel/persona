package db

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// UsageDirectionSpan includes the original counts so legacy usage can be
// reconciled without assigning a directory to a direction.
type UsageDirectionSpan struct {
	Model, Launcher, Agent string
	Total                  devicewire.UsageTokens
	Parts                  []devicewire.UsageAllocation
}

// UsageDirectionSpans reads all retention tiers in one snapshot, grouping
// machines and projects together without normalizing transcript model IDs.
func (d *DB) UsageDirectionSpans(ctx context.Context, from, to time.Time) ([]UsageDirectionSpan, error) {
	rows, err := d.pool.Query(ctx, `SELECT model, launcher, agent,
			sum(input)::bigint, sum(cache_write)::bigint, sum(cache_read)::bigint, sum(output)::bigint, sum(requests)::bigint,
			usage_direction_sum(array_agg(directions) FILTER (WHERE directions IS NOT NULL))
		FROM machine_usage WHERE ts >= $1 AND ts < $2
		GROUP BY model, launcher, agent`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UsageDirectionSpan
	for rows.Next() {
		var s UsageDirectionSpan
		t := &s.Total
		if err := rows.Scan(&s.Model, &s.Launcher, &s.Agent, &t.Input, &t.CacheWrite, &t.CacheRead, &t.Output, &t.Requests, &s.Parts); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
