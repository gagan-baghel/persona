package sharedresources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

const (
	laneWait        = 90 * time.Minute
	laneReservation = 90 * time.Second
	laneLease       = 15 * time.Minute
	laneLimit       = time.Hour
)

var laneID = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,95}$`)

// A tool argument cannot identify a session, assert a priority, or supply a process start mark.
type laneCommand struct {
	Action   string `json:"action"`
	Lane     string `json:"lane"`
	Task     string `json:"task"`
	Capacity int    `json:"capacity"`
	ID       string `json:"lease_id"`
	Token    int64  `json:"token"`
	PID      int    `json:"pid"`
	Before   int64  `json:"before"`
	start    string
}

func (c *Component) laneTool(ctx context.Context, machine, session string, control bool, args json.RawMessage) (any, error) {
	var in laneCommand
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, err
	}
	if machine == "" || session == "" {
		return nil, errors.New("a verified session is required")
	}
	if control {
		switch in.Action {
		case "board", "events", "set", "remove", "front", "preempt":
		default:
			return nil, errors.New("unknown lane control")
		}
	} else {
		switch in.Action {
		case "take", "get", "claim", "renew", "release", "cancel":
		default:
			return nil, errors.New("unknown lane action")
		}
	}
	if in.Action == "board" && in.Lane == "" {
		return c.laneBoard(ctx, "")
	}
	if !laneID.MatchString(in.Lane) || strings.Contains(in.Lane, "..") {
		return nil, errors.New("invalid lane id")
	}
	if len(in.ID) > 64 || utf8.RuneCountInString(in.Task) > 160 || strings.ContainsRune(in.Task, 0) {
		return nil, errors.New("invalid lease or task id")
	}
	if in.Action == "board" {
		return c.laneBoard(ctx, in.Lane)
	}
	if in.Action == "events" {
		return c.laneHistory(ctx, in.Lane, in.Before)
	}
	if in.Action == "set" && (in.Capacity < 1 || in.Capacity > 64) {
		return nil, errors.New("lane capacity must be between 1 and 64")
	}
	switch in.Action {
	case "take", "set", "remove":
		if in.ID != "" {
			return nil, errors.New("unexpected lease_id")
		}
	default:
		if in.ID == "" {
			return nil, errors.New("lease_id is required")
		}
	}
	if in.PID != 0 {
		if in.PID < 2 || in.Action != "take" && in.Action != "claim" {
			return nil, errors.New("a process can only be bound on take or claim")
		}
		mark, err := c.laneProcess(ctx, machine, session, in.PID, "")
		if err != nil || mark == "" {
			return nil, errors.New("the node could not verify a process of this session")
		}
		in.start = mark
	}
	holder := rq.Holder{Machine: machine, Session: session, Todo: in.Task, PID: in.PID}
	return c.runLane(ctx, in, holder, nil)
}

// RecheckLane resolves an MCP receipt against its original lease. Replaying a
// take can neither create a replacement nor authorize work with a revoked token.
func (c *Component) RecheckLane(ctx context.Context, machine, session string, res proto.ToolResult) proto.ToolResult {
	var entry laneEntry
	if len(res.Content) != 1 || json.Unmarshal([]byte(res.Content[0].Text), &entry) != nil {
		return proto.TextResult("invalid lane receipt", true)
	}
	switch entry.Status {
	case "granted", "queued", "reserved":
		return c.Tool(ctx, machine, session, assistantwire.ResourceLaneTool, resourceParams(laneCommand{
			Action: "get", Lane: entry.Lane, ID: entry.ID,
		}))
	}
	return res
}

// laneTurn is one serialized change, including every event it produces. A reservation
// remains queued in the lease table. Only its claim mints a durable fencing token.
type laneTurn struct {
	*leaseBook
	id       string
	capacity int
	now      time.Time
	events   []laneEvent
}

func (c *Component) laneTransaction(ctx context.Context, fn func(pgx.Tx) error) error {
	st, ok := c.host.Store().(resourceDB)
	if !ok {
		return errors.New("resource database unavailable")
	}
	return st.Transaction(ctx, fn)
}

func (c *Component) runLane(ctx context.Context, in laneCommand, holder rq.Holder, ended map[string]laneExit) (any, error) {
	var result any
	err := c.laneTransaction(ctx, func(tx pgx.Tx) error {
		// The colon cannot occur in a registered runner id. Configuration, including
		// concurrent creation or removal, is read under the very same resource lock.
		book, err := lockLeases(ctx, tx, "lane:"+in.Lane, false, in.ID)
		if err != nil {
			return err
		}
		turn := laneTurn{leaseBook: book, id: in.Lane, now: c.now().UTC()}
		if err := tx.QueryRow(ctx, `SELECT capacity FROM resource_lanes WHERE id=$1`, turn.id).Scan(&turn.capacity); errors.Is(err, pgx.ErrNoRows) {
			if in.Action != "set" {
				return errors.New("lane not registered")
			}
		} else if err != nil {
			return err
		}
		turn.expire(ended)
		if in.Action == "set" {
			occupied, _ := rq.Order(turn.rows)
			if in.Capacity < occupied {
				return errors.New("capacity is below occupied slots")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO resource_lanes(id,capacity) VALUES($1,$2) ON CONFLICT(id) DO UPDATE SET capacity=EXCLUDED.capacity`, turn.id, in.Capacity); err != nil {
				return err
			}
			turn.capacity = in.Capacity
		}
		// Give already waiting sessions first refusal even if this call is a new take.
		turn.reserve()
		var target *rq.Lease
		switch in.Action {
		case "set", "board", "sweep":
		case "remove":
			if n, waiting := rq.Order(turn.rows); n != 0 || len(waiting) != 0 {
				return errors.New("lane is still in use")
			}
			if _, err := tx.Exec(ctx, `DELETE FROM resource_lanes WHERE id=$1`, turn.id); err != nil {
				return err
			}
			result = map[string]string{"status": "removed"}
		case "take":
			target, err = turn.take(ctx, tx, holder, in.start)
		default:
			target, err = turn.change(in, holder)
			if err == nil && target == nil {
				result = map[string]string{"status": "fenced"}
			}
		}
		if err != nil {
			return err
		}
		turn.reserve()
		if err := book.save(ctx, tx); err != nil {
			return err
		}
		if err := turn.record(ctx, tx); err != nil {
			return err
		}
		switch {
		case target != nil:
			result = turn.entry(*target)
		case in.Action == "board" || in.Action == "set":
			view := turn.board()
			view.Overdue, err = readLaneEvents(ctx, tx, turn.id, 0, turn.now.Add(-time.Hour))
			if err != nil {
				return err
			}
			result = view
		}
		return nil
	})
	return result, err
}

func (q *laneTurn) take(ctx context.Context, tx pgx.Tx, h rq.Holder, start string) (*rq.Lease, error) {
	for i := range q.rows {
		l := &q.rows[i]
		if (l.State == "queued" || l.State == "granted") && l.Holder.Machine == h.Machine && l.Holder.Session == h.Session {
			if h.PID != 0 && (h.PID != l.Holder.PID || start != l.ProcessStart) || h.Todo != "" && h.Todo != l.Holder.Todo {
				return nil, errors.New("session already holds or awaits a different task or process on this lane")
			}
			return l, nil
		}
	}
	var seq int64
	if err := tx.QueryRow(ctx, `SELECT nextval(pg_get_serial_sequence('resource_leases','seq'))`).Scan(&seq); err != nil {
		return nil, err
	}
	occupied, waiting := rq.Order(q.rows)
	key, _ := json.Marshal([2]string{h.Machine, h.Session})
	q.rows = append(q.rows, rq.Lease{ID: randomHex(16), Resource: q.resource, Seq: seq, Key: string(key), Holder: h, ProcessStart: start,
		State: "queued", CreatedAt: q.now, WaitUntil: q.now.Add(laneWait)})
	l := &q.rows[len(q.rows)-1]
	q.note(laneTake, l, "")
	if occupied < q.capacity {
		q.grant(l)
	} else {
		event := q.note(laneQueue, l, "")
		for _, prior := range q.rows {
			if prior.State == "granted" || prior.Reserved() {
				event.Behind = append(event.Behind, prior.ID)
			}
		}
		if len(waiting) > 0 {
			event.Behind = append(event.Behind, q.rows[waiting[len(waiting)-1]].ID)
		}
	}
	return l, nil
}

func (q *laneTurn) reserve() {
	occupied, order := rq.Order(q.rows)
	for _, i := range order {
		if occupied >= q.capacity {
			break
		}
		l := &q.rows[i]
		l.ReservedAt = q.now
		l.WaitUntil = q.now.Add(laneReservation)
		q.note(laneWake, l, "")
		occupied++
	}
}

func (q *laneTurn) grant(l *rq.Lease) {
	l.State = "granted"
	l.GrantedAt = q.now
	l.HeartbeatUntil = q.now.Add(laneLease)
	l.HoldUntil = q.now.Add(laneLimit)
	q.note(laneGrant, l, "")
}

func (q *laneTurn) change(in laneCommand, h rq.Holder) (*rq.Lease, error) {
	i := slices.IndexFunc(q.rows, func(l rq.Lease) bool { return l.ID == in.ID })
	if i < 0 {
		return nil, errors.New("lease not found")
	}
	l := &q.rows[i]
	switch in.Action {
	case "preempt":
		// The board can be stale. Take back only that exact grant. This
		// revokes the lease and cannot terminate the holder's external work.
		if l.State != "granted" || in.Token <= 0 || l.Token != in.Token {
			return nil, nil
		}
		l.State = "cancelled"
		q.note(lanePreempt, l, "")
		return l, nil
	case "front":
		if l.State != "queued" || l.Reserved() {
			return nil, nil
		}
		_, order := rq.Order(q.rows)
		if order[0] != i {
			l.Priority = q.rows[order[0]].Priority + 1
			q.note(laneFront, l, "")
		}
		return l, nil
	}
	if l.Holder.Machine != h.Machine || l.Holder.Session != h.Session {
		return nil, errors.New("lease not found")
	}
	switch in.Action {
	case "get":
		return l, nil
	case "claim":
		if !l.Reserved() && (l.State != "granted" || l.ReservedAt.IsZero()) {
			return nil, nil
		}
		if l.Holder.PID != 0 && (l.Holder.PID != in.PID || l.ProcessStart != in.start) {
			return nil, errors.New("claim must verify the same process as take")
		}
		if l.State == "granted" {
			if in.PID != l.Holder.PID {
				return nil, errors.New("cannot change a grant's process")
			}
			return l, nil // A lost claim reply does not extend the lease or change its token.
		}
		l.Holder.PID, l.ProcessStart = in.PID, in.start
		q.grant(l)
		return l, nil
	case laneRelease, laneRenew, laneCancel:
		if (in.Action == "cancel") != (l.State == "queued") {
			return nil, nil
		}
		r, err := rq.Mutate(q.rows, rq.Request{Action: in.Action, ID: l.ID, Holder: h, Token: in.Token}, q.now)
		if err != nil || r.Status == "fenced" {
			return nil, err
		}
		if in.Action == "renew" {
			l.HeartbeatUntil = q.now.Add(laneLease)
			if l.HoldUntil.Before(l.HeartbeatUntil) {
				l.HeartbeatUntil = l.HoldUntil
			}
		}
		if in.Action == "cancel" {
			l.WaitUntil = q.now
		}
		q.note(in.Action, l, "")
		return l, nil
	}
	return nil, fmt.Errorf("unknown lane action %q", in.Action)
}

// A liveness answer predates this transaction. It cannot retire a later grant,
// reservation, renewal or process binding, even for the same session.
type laneExit struct {
	observed rq.Lease
	cause    string
}

func (q *laneTurn) expire(ended map[string]laneExit) {
	for i := range q.rows {
		l := &q.rows[i]
		before := l.State
		if before != "queued" && before != "granted" {
			continue
		}
		rq.Expire(q.rows[i:i+1], q.now)
		switch l.State {
		case "expired":
			q.note(laneReclaim, l, "lease_expired")
		case "timeout":
			reason := "wait_timeout"
			if !l.ReservedAt.IsZero() {
				reason = "reservation_timeout"
			}
			q.note(laneTimeout, l, reason)
		default:
			exit, ok := ended[l.ID]
			old := exit.observed
			if ok && old.State == l.State && old.Token == l.Token && old.ReservedAt.Equal(l.ReservedAt) &&
				old.HeartbeatUntil.Equal(l.HeartbeatUntil) && old.ProcessStart == l.ProcessStart {
				if l.State == "queued" {
					l.WaitUntil = q.now
				}
				l.State = "expired"
				q.note(laneReclaim, l, exit.cause)
			}
		}
	}
}
