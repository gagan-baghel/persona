package sharedresources

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/nwverse/persona/server/internal/assistant/relaypriority"
	"github.com/nwverse/persona/server/internal/proto"
	rq "github.com/nwverse/persona/server/internal/resourcequeue"
)

// The mirror loop can take tens of seconds per external runner. Lane progress
// must not depend on that loop, a command from an Agent, or another poll.
func (c *Component) laneLoop(ctx context.Context) {
	backoff := relaypriority.NewIdleBackoff(5*time.Second, 30*time.Second)
	var after int64
	for ctx.Err() == nil {
		active := false
		if _, ok := c.host.Store().(resourceDB); ok {
			if n, err := c.sweepLanesCount(ctx, &after); err != nil && ctx.Err() == nil {
				c.host.Logf("lane sweep: %v", err)
			} else if n > 0 {
				active = true
			}
			if n, err := c.deliverLaneNoticesCount(ctx); err != nil && ctx.Err() == nil {
				c.host.Logf("lane notices: %v", err)
			} else if n > 0 {
				active = true
			}
		}
		backoff.Next(active)
		if !backoff.Wait(ctx, nil) {
			return
		}
	}
}

// Probe outside the lease lock. A timeout is not evidence of exit. runLane
// checks the observed lease again before acting on a positive result.
func (c *Component) sweepLanes(ctx context.Context, after *int64) error {
	_, err := c.sweepLanesCount(ctx, after)
	return err
}

func (c *Component) sweepLanesCount(ctx context.Context, after *int64) (int, error) {
	var active []rq.Lease
	err := c.laneTransaction(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT l.body FROM resource_lanes d JOIN resource_leases l
    ON l.resource='lane:'||d.id WHERE l.state IN ('queued','granted') ORDER BY l.seq>$1 DESC,l.seq`, *after)
		if err != nil {
			return err
		}
		active, err = pgx.CollectRows(rows, pgx.RowTo[rq.Lease])
		return err
	})
	if err != nil || len(active) == 0 {
		return 0, err
	}
	exits := make([]string, len(active))
	check, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var probes errgroup.Group
	probes.SetLimit(8)
	for i, l := range active {
		if check.Err() != nil {
			break
		}
		probes.Go(func() error {
			h := l.Holder
			row, missing := c.host.LaneSession(check, h.Machine, h.Session)
			if missing || row.Archived || row.IsDeleted() || row.Status == proto.StatusOffline && relaypriority.A2AStopped(row) {
				exits[i] = "session_ended"
			} else if h.PID > 0 {
				if mark, err := c.laneProcess(check, h.Machine, h.Session, h.PID, l.ProcessStart); err == nil && mark == "" {
					exits[i] = "process_exited"
				}
			}
			return nil
		})
		// A full batch of unresponsive computers must not monopolize every
		// sweep. Resume after the last probe started within the budget.
		if check.Err() == nil {
			*after = l.Seq
		}
	}
	_ = probes.Wait()
	changed := map[string]map[string]laneExit{}
	now := c.now()
	for i, l := range active {
		if exits[i] == "" && (l.State == "granted" && now.Before(l.HeartbeatUntil) && now.Before(l.HoldUntil) ||
			l.State == "queued" && now.Before(l.WaitUntil)) {
			continue
		}
		id := strings.TrimPrefix(l.Resource, "lane:")
		if changed[id] == nil {
			changed[id] = map[string]laneExit{}
		}
		if exits[i] != "" {
			changed[id][l.ID] = laneExit{l, exits[i]}
		}
	}
	for id, ended := range changed {
		if _, err := c.runLane(ctx, laneCommand{Lane: id, Action: "sweep"}, rq.Holder{}, ended); err != nil {
			return len(active), err
		}
	}
	return len(active), nil
}
