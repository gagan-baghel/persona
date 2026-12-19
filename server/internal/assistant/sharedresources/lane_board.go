package sharedresources

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

type laneEntry struct {
	Lane     string    `json:"lane"`
	Status   string    `json:"status"`
	ID       string    `json:"lease_id"`
	Token    int64     `json:"token,omitempty"`
	Position int       `json:"position,omitempty"`
	Estimate int64     `json:"estimated_wait_seconds,omitempty"`
	Until    time.Time `json:"expires_at,omitzero"`
	Machine  string    `json:"machine"`
	Session  string    `json:"session"`
	Task     string    `json:"task,omitempty"`
	PID      int       `json:"pid,omitempty"`
	Wait     int64     `json:"wait_ms"`
	Held     int64     `json:"held_ms,omitempty"`
}

type laneBoard struct {
	Lane     string      `json:"lane"`
	Capacity int         `json:"capacity"`
	Holders  []laneEntry `json:"holders"`
	Reserved []laneEntry `json:"reserved"`
	Waiters  []laneEntry `json:"waiters"`
	Overdue  []laneEvent `json:"overdue"`
}

func waitMS(l rq.Lease, now time.Time) int64 {
	if !l.GrantedAt.IsZero() {
		now = l.GrantedAt
	} else if !l.WaitUntil.IsZero() && l.WaitUntil.Before(now) {
		now = l.WaitUntil
	}
	return max(0, now.Sub(l.CreatedAt).Milliseconds())
}

func (q *laneTurn) describe(l rq.Lease) laneEntry {
	e := laneEntry{Lane: q.id, Status: l.State, ID: l.ID, Machine: l.Holder.Machine, Session: l.Holder.Session, Task: l.Holder.Todo,
		PID: l.Holder.PID, Wait: waitMS(l, q.now)}
	switch l.State {
	case "cancelled":
		if !l.GrantedAt.IsZero() {
			e.Status = "preempted"
		}
	case "granted":
		e.Held = max(0, q.now.Sub(l.GrantedAt).Milliseconds())
		e.Until, e.Token = l.HeartbeatUntil, l.Token
	case "queued":
		e.Until = l.WaitUntil
		if l.Reserved() {
			e.Status = "reserved"
		}
	}
	return e
}

func (q *laneTurn) entry(l rq.Lease) laneEntry {
	if l.State == "queued" && !l.Reserved() {
		for _, w := range q.board().Waiters {
			if w.ID == l.ID {
				return w
			}
		}
	}
	return q.describe(l)
}

// Estimate from the known deadlines, assuming no renewal or early return and a
// full reservation and lease for each session ahead. All clients see that order.
func (q *laneTurn) board() laneBoard {
	view := laneBoard{Lane: q.id, Capacity: q.capacity, Holders: []laneEntry{}, Reserved: []laneEntry{}, Waiters: []laneEntry{}}
	available := make([]time.Time, 0, q.capacity)
	for _, l := range q.rows {
		switch {
		case l.State == "granted":
			view.Holders = append(view.Holders, q.describe(l))
			available = append(available, l.HeartbeatUntil)
		case l.Reserved():
			view.Reserved = append(view.Reserved, q.describe(l))
			available = append(available, l.WaitUntil.Add(laneLease))
		}
	}
	_, order := rq.Order(q.rows)
	for pos, index := range order {
		w := q.describe(q.rows[index])
		w.Position = pos + 1
		first := 0
		for i := range available {
			if available[i].Before(available[first]) {
				first = i
			}
		}
		// reserve has filled all slots before the board is read.
		w.Estimate = int64((available[first].Sub(q.now) + time.Second - 1) / time.Second)
		available[first] = available[first].Add(laneReservation + laneLease)
		view.Waiters = append(view.Waiters, w)
	}
	return view
}

func (c *Component) laneIDs(ctx context.Context) ([]string, error) {
	var ids []string
	err := c.laneTransaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM resource_lanes ORDER BY id`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

func (c *Component) laneBoard(ctx context.Context, id string) (any, error) {
	ids := []string{id}
	if id == "" {
		var err error
		ids, err = c.laneIDs(ctx)
		if err != nil {
			return nil, err
		}
	}
	views := make([]laneBoard, 0, len(ids))
	for _, id := range ids {
		out, err := c.runLane(ctx, laneCommand{Lane: id, Action: "board"}, rq.Holder{}, nil)
		if err != nil {
			return nil, err
		}
		views = append(views, out.(laneBoard))
	}
	return map[string][]laneBoard{"lanes": views}, nil
}
