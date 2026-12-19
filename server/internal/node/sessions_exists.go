package node

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// sessionProbeInventoryMaxAge bounds how long a completed node inventory can
// answer sessions.exists. The normal publisher refreshes it every second. A
// missing or stale inventory is uncertain, never proof of absence.
const sessionProbeInventoryMaxAge = 5 * time.Second

func init() {
	nodeRPC(devicewire.MethodSessionsExists, (*Node).sessionsExists)
}

// sessionsExists answers from the latest complete visible inventory built by
// the node itself. It performs no host refresh, directory scan, runtime call or
// database read. That inventory has the same primary IDs, aliases, alias forks,
// runtime rows and host rows as sessions.list.
func (n *Node) sessionsExists(ctx context.Context, p devicewire.SessionsExistsParams) (devicewire.SessionsExistsReply, error) {
	var none devicewire.SessionsExistsReply
	if p.SessionID == "" {
		return none, errors.New("sessions.exists: session_id is required")
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	n.mu.Lock()
	list, at := n.sessionProbeList, n.sessionProbeAt
	n.mu.Unlock()
	if at.IsZero() || time.Since(at) > sessionProbeInventoryMaxAge {
		return none, errors.New("sessions.exists: fresh session inventory unavailable")
	}
	for _, row := range list {
		if proto.SessionNamesID(row, string(p.SessionID)) {
			return devicewire.SessionsExistsReply{Exists: true}, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	return devicewire.SessionsExistsReply{Exists: false}, nil
}
