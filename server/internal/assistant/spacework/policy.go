// Package spacework contains the small, state-independent decisions shared by Space task placement and conversation
// attribution. The Assistant service supplies device, trust and registry facts; this package does not read them.
//
//persona:layer library
package spacework

import (
	"crypto/sha256"
	"encoding/hex"
)

// A2AWorkspaceID is the reusable isolated sibling directory for one Space's omitted A2A working directory. A random
// ID per launch would leave an unused managed directory behind forever; the stable ID is scoped to the Space slug.
func A2AWorkspaceID(space string) string {
	sum := sha256.Sum256([]byte("a2a-space:" + space))
	return "a2a_" + hex.EncodeToString(sum[:12])
}

// SyncTargetAllowed is the common writability decision shared by Space document delivery and managed Space task
// placement. onlineCapable means connected and already announcing the Space document capability; controlled excludes
// pending and legacy WorkMachine computers. A provisional document stays off trusted candidates. Sensitive-Space
// candidate filtering happens before this predicate in both callers.
func SyncTargetAllowed(provisional, candidate, onlineCapable, controlled bool) bool {
	return controlled && onlineCapable && (!provisional || !candidate)
}

// RemoteHostAllowed reports whether an ordinary Space may use another computer for a managed task workspace.
// Sensitive Spaces and Health stay on their existing host. The target must be online, sync-capable, confirmed and
// outside the retired work-machine designation. For an ordinary Space the document store's target list contains
// every controlled device, so these facts are exactly its sync-target membership and online condition; keep that
// dependency in step with spacestore.targets.
func RemoteHostAllowed(space string, sensitive, health, online, pending, legacyWork, syncCapable bool) bool {
	return space != "" && !sensitive && !health && SyncTargetAllowed(false, true, online && syncCapable, !pending && !legacyWork)
}

// Collect loads each origin computer's ID group once and merges the returned values by conversation ID. load is
// responsible for one computer and its group; a missing result simply contributes no entry.
func Collect[T any](primary string, ids []string, origins map[string]string, load func(machine string, ids []string) map[string]T) map[string]T {
	order, groups := GroupsByOrigin(primary, ids, origins)
	out := map[string]T{}
	for _, machine := range order {
		for id, value := range load(machine, groups[machine]) {
			out[id] = value
		}
	}
	return out
}

// GroupsByOrigin joins ids with their origin computer and keeps the primary group first in the returned order. IDs
// without an origin stay in the primary group. The map values are deduplicated by ID.
func GroupsByOrigin(primary string, ids []string, origins map[string]string) (order []string, groups map[string][]string) {
	groups = map[string][]string{}
	seen := map[string]bool{}
	add := func(machine, id string) {
		if machine == "" {
			machine = primary
		}
		key := machine + "\x00" + id
		if id == "" || seen[key] {
			return
		}
		seen[key] = true
		if _, ok := groups[machine]; !ok {
			order = append(order, machine)
		}
		groups[machine] = append(groups[machine], id)
	}
	for _, id := range ids {
		add(origins[id], id)
	}
	if _, ok := groups[primary]; !ok && len(ids) > 0 {
		order = append([]string{primary}, order...)
		groups[primary] = nil
	}
	return order, groups
}
