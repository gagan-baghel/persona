package sharedresources

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

// These event kinds match resource_lane_event_kind in the manager migration.
const (
	laneTake    = "take"
	laneQueue   = "queue"
	laneWake    = "wake"
	laneGrant   = "grant"
	laneRelease = "release"
	laneRenew   = "renew"
	laneCancel  = "cancel"
	laneFront   = "front"
	lanePreempt = "preempt"
	laneReclaim = "reclaim"
	laneTimeout = "timeout"
)

type laneEvent struct {
	Seq     int64      `json:"seq"`
	Lane    string     `json:"lane"`
	ID      string     `json:"lease_id"`
	Kind    string     `json:"kind"`
	At      time.Time  `json:"at"`
	Machine string     `json:"machine"`
	Session string     `json:"session"`
	Task    string     `json:"task"`
	Wait    int64      `json:"wait_ms"`
	Reason  string     `json:"reason,omitempty"`
	Overdue int64      `json:"overdue_ms,omitempty"`
	Behind  []string   `json:"behind,omitempty"`
	Until   *time.Time `json:"notify_until,omitempty"`
	Sent    *time.Time `json:"notified_at,omitempty"`
}

func (q *laneTurn) note(kind string, l *rq.Lease, reason string) *laneEvent {
	event := laneEvent{Lane: q.id, ID: l.ID, Kind: kind, At: q.now, Machine: l.Holder.Machine, Session: l.Holder.Session,
		Task: l.Holder.Todo, Wait: waitMS(*l, q.now), Reason: reason, Behind: []string{}}
	switch reason {
	case "lease_expired":
		event.Overdue = max(0, q.now.Sub(l.HeartbeatUntil).Milliseconds())
	case "wait_timeout", "reservation_timeout":
		event.Overdue = max(0, q.now.Sub(l.WaitUntil).Milliseconds())
	}
	switch kind {
	case laneWake:
		until := l.WaitUntil
		event.Until = &until
	case lanePreempt, laneTimeout, laneReclaim:
		until := q.now.Add(laneLease)
		event.Until = &until
	}
	q.events = append(q.events, event)
	return &q.events[len(q.events)-1]
}

func (q *laneTurn) record(ctx context.Context, tx pgx.Tx) error {
	for _, e := range q.events {
		if e.Kind == laneGrant || e.Kind == laneCancel || e.Kind == laneTimeout || e.Kind == laneReclaim {
			if _, err := tx.Exec(ctx, `UPDATE resource_lane_events SET notify_after=NULL
    WHERE notify_after IS NOT NULL AND lease_id=$1 AND kind='wake'`, e.ID); err != nil {
				return err
			}
		}
		var after *time.Time
		if e.Until != nil {
			after = &e.At
		}
		if _, err := tx.Exec(ctx, `INSERT INTO resource_lane_events
    (lane,lease_id,kind,at,machine,session,task,wait_ms,reason,overdue_ms,behind,notify_after,notify_until)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			e.Lane, e.ID, e.Kind, e.At, e.Machine, e.Session, e.Task, e.Wait, e.Reason, e.Overdue, e.Behind, after, e.Until); err != nil {
			return err
		}
	}
	return nil
}

func readLaneEvents(ctx context.Context, tx pgx.Tx, id string, before int64, overdueSince time.Time) ([]laneEvent, error) {
	rows, err := tx.Query(ctx, `SELECT seq,lane,lease_id,kind,at,machine,session,task,wait_ms,reason,overdue_ms,behind,notify_until,notified_at
  FROM resource_lane_events WHERE lane=$1 AND ($2::bigint=0 OR seq<$2)
  AND ($3 OR (at>=$4 AND reason IN ('lease_expired','wait_timeout','reservation_timeout')))
  ORDER BY seq DESC LIMIT 50`, id, before, overdueSince.IsZero(), overdueSince)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[laneEvent])
}

func (c *Component) laneHistory(ctx context.Context, id string, before int64) (any, error) {
	var events []laneEvent
	err := c.laneTransaction(ctx, func(tx pgx.Tx) error {
		var err error
		events, err = readLaneEvents(ctx, tx, id, before, time.Time{})
		return err
	})
	return map[string][]laneEvent{"events": events}, err
}
