package devices

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// UsageOwnerLookup returns at most one owner per session and minute. The
// zero owner means there is no unique, registered direction.
type UsageOwnerLookup func(machine, session string, minute int64) devicewire.UsageOwner

func (d *Devices) usageOwners(ctx context.Context, writes []usageWrite) UsageOwnerLookup {
	if d.opts.UsageOwners == nil || !slices.ContainsFunc(writes, func(w usageWrite) bool { return w.sessions != nil }) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, usageWriteTimeout)
	defer cancel()
	owners, err := d.opts.UsageOwners(ctx)
	if err != nil {
		// Preserve metered totals even if membership could not be read.
		d.logf("usage: direction lookup unavailable: %v", err)
		return nil
	}
	return owners
}

func (w usageWrite) allocations(lookup UsageOwnerLookup) [][]devicewire.UsageAllocation {
	if lookup == nil || w.sessions == nil {
		return nil
	}
	parts := make([][]devicewire.UsageAllocation, len(w.buckets))
	for i, sessions := range w.sessions {
		parts[i] = allocateUsage(w.machine, w.buckets[i], sessions, lookup)
	}
	return parts
}

var unassignedUsage = devicewire.UsageOwner{DirectionID: devicewire.UsageUnassigned, Role: devicewire.UsageUnknown}

// The node can supply local session IDs but never direction IDs or roles.
// A partial or malformed partition leaves the whole parent not split.
func allocateUsage(machine string, b proto.UsageBucket, sessions map[string]proto.UsageCounts, lookup UsageOwnerLookup) []devicewire.UsageAllocation {
	if len(sessions) == 0 {
		return nil
	}
	left := devicewire.UsageTokens{Input: b.Input, Output: b.Output, CacheWrite: b.CacheWrite, CacheRead: b.CacheRead, Requests: b.Requests}
	byOwner := make(map[devicewire.UsageOwner]int)
	var parts []devicewire.UsageAllocation
	for session, c := range sessions {
		part := devicewire.UsageTokens(c)
		if !left.Take(part) {
			return nil
		}
		if session == "" || part == (devicewire.UsageTokens{}) {
			continue
		}
		owner := lookup(machine, session, b.Minute)
		if owner.DirectionID == "" {
			owner = unassignedUsage
		}
		i, ok := byOwner[owner]
		if !ok {
			i = len(parts)
			byOwner[owner] = i
			mixed := len(sessions) > 1
			parts = append(parts, devicewire.UsageAllocation{
				UsageOwner: owner, Mixed: mixed, Locked: mixed && owner == unassignedUsage,
			})
		}
		addTokens(&parts[i].UsageTokens, part)
	}
	if left != (devicewire.UsageTokens{}) {
		return nil
	}
	return parts
}
