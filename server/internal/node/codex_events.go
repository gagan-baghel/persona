package node

import (
	"context"
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec/codex/codexdaemon"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type codexChecklist struct {
	plan *proto.PlanInfo
	at   time.Time
}

func codexChecklistTurn(turn, active, ended string) bool {
	return codexdaemon.ChecklistTurn(turn, active, ended)
}

func (c *codexChecklist) update(params json.RawMessage) bool {
	at := time.Now().UTC()
	plan, valid := transcript.CodexLivePlan(params, at)
	if !valid {
		return false
	}
	if sameCodexChecklist(plan, c.plan) {
		plan.At = c.plan.At
	}
	c.plan, c.at = plan, at
	return true
}

func (c codexChecklist) apply(row *proto.Session, rolloutAt time.Time) {
	if row.Plan != nil && row.Plan.At.After(rolloutAt) {
		rolloutAt = row.Plan.At
	}
	if c.at.After(rolloutAt) {
		plan := c.plan.Clone()
		if plan != nil && sameCodexChecklist(plan, row.Plan) && row.Plan.At.Before(plan.At) {
			plan.At = row.Plan.At
		}
		row.Plan = plan
	}
}

func sameCodexChecklist(left, right *proto.PlanInfo) bool {
	return codexdaemon.SameChecklist(left, right)
}

func (n *Node) notifyCodex() {
	if n.codices == nil {
		return
	}
	select {
	case n.codices.kick <- struct{}{}:
	default:
	}
}

func (n *Node) publishCodex(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-n.codices.kick:
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		for len(n.codices.kick) > 0 {
			<-n.codices.kick
		}
		n.notifySessions()
	}
}

// remoteEventItem keeps the node call-site name; the typed item and its
// envelope UnmarshalJSON live in codexdaemon.
type remoteEventItem = codexdaemon.RemoteEventItem
