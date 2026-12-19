package supervisionstore

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/sdk/go/wire"
)

// AddTreeCount uses the existing display-state buckets for both overview groups.
func AddTreeCount(c *wire.SupervisorProjectionCounts, state string) {
	switch state {
	case "needs_you":
		c.NeedsYou++
	case "review":
		c.Review++
	case "stuck":
		c.Stuck++
	case "waiting":
		c.Waiting++
	case "planned":
		c.Planned++
	default:
		c.Working++
	}
}

// SpaceTrees converts the existing task builder's groups into the additive SDK contract.
// It never mutates the original directions projection. Private rows retain aggregate
// state and opaque routing identities, without names, task titles, sessions or progress.
func SpaceTrees[T any](ctx context.Context, seats []Record, groups []T, private func(context.Context, string) bool,
	progress func(string) *wire.SupervisorProjectionProgress) ([]wire.SpaceSupervisorProjection, error) {
	if len(seats) != len(groups) {
		return nil, errors.New("space supervisor projection groups do not match active seats")
	}
	raw, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	var out []wire.SpaceSupervisorProjection
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	for i := range out {
		row := &out[i]
		row.Scope, row.SpaceSlug = wire.SupervisorProjectionScopeSpace, seats[i].Space
		row.Private = private(ctx, row.SpaceSlug)
		if row.Private {
			row.Name, row.Tasks = "", []wire.SupervisorProjectionTask{}
		} else {
			row.Progress = progress(row.SpaceSlug + "/" + string(row.ID))
		}
	}
	return out, nil
}

// SpaceLeader is the scoped leaders response, sharing its privacy boundary with the tree.
func SpaceLeader(item Record, private bool) wire.ScopedSupervisorProjection {
	out := wire.ScopedSupervisorProjection{ID: wire.SupervisorProjectionID(item.ID), Scope: wire.SupervisorProjectionScopeSpace,
		SpaceSlug: item.Space, Name: item.Name, Title: item.Name, Private: private}
	if item.CreatedAt != nil {
		out.At = *item.CreatedAt
	}
	if private {
		out.ID, out.SpaceSlug, out.Name, out.Title = "", "", "", ""
	}
	return out
}

// OrderedGroups keeps both projections in the supervisor directory's stable order.
func OrderedGroups[T any](groups map[string]*T, ids []string) []*T {
	out := make([]*T, 0, len(ids))
	for _, id := range ids {
		out = append(out, groups[id])
	}
	return out
}
