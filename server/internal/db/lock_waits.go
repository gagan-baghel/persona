package db

import (
	"context"
	"fmt"
	"time"
)

// LockWait is one of this process's backends waiting for a Postgres lock.
type LockWait struct {
	PID         int32
	Application string
	Age         time.Duration // since the waiting statement started
	WaitEvent   string
	Query       string
}

// LockWaits lists this process's lock waits at least minAge old, oldest first.
// It reads pg_stat_activity through the control pool when one exists, so a full
// foreground or background pool does not hide its own contention.
func (d *DB) LockWaits(ctx context.Context, minAge time.Duration) ([]LockWait, error) {
	rows, err := d.pool.Query(Control(ctx), `SELECT pid, coalesce(application_name, ''), extract(epoch FROM (now() - query_start)), coalesce(wait_event, ''), left(coalesce(query, ''), 200)
		FROM pg_stat_activity WHERE datname = current_database() AND backend_type = 'client backend' AND pid = ANY($1::int4[])
		AND wait_event_type = 'Lock' AND query_start IS NOT NULL AND now() - query_start >= $2::interval ORDER BY query_start,pid`,
		d.pids.list(), fmt.Sprintf("%d microseconds", minAge.Microseconds()))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LockWait
	for rows.Next() {
		var wait LockWait
		var secs float64
		if err := rows.Scan(&wait.PID, &wait.Application, &secs, &wait.WaitEvent, &wait.Query); err != nil {
			return nil, err
		}
		wait.Age = time.Duration(secs * float64(time.Second))
		out = append(out, wait)
	}
	return out, rows.Err()
}
