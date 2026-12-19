package fleetinventory

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// ChangedOriginMachines returns the distinct computers hosting origin conversations whose todo-only work counts
// changed. A new origin with no linked agent still resolves through its session view; the main profile is the fallback
// while a partial snapshot lacks that view.
func ChangedOriginMachines(old, next map[string]proto.WorkState, sessions map[string]assistantwire.SessionView,
	main, mainMachine, profileMachine string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(origin string) {
		mid := ""
		if v, ok := sessions[origin]; ok && v.MachineID != "" {
			mid = v.MachineID
		} else if origin == main {
			mid = mainMachine
			if mid == "" {
				mid = profileMachine
			}
		}
		if mid != "" && !seen[mid] {
			seen[mid] = true
			out = append(out, mid)
		}
	}
	for origin, w := range next {
		if o, ok := old[origin]; !ok || !sameOriginCounts(o, w) {
			add(origin)
		}
	}
	for origin := range old {
		if _, ok := next[origin]; !ok {
			add(origin)
		}
	}
	return out
}

func sameOriginCounts(a, b proto.WorkState) bool {
	return a.Running == b.Running && a.NeedsYou == b.NeedsYou && a.Failed == b.Failed && a.DoneRecent == b.DoneRecent
}

// SameOriginWork reports whether two origin maps have the same keys and counts.
func SameOriginWork(a, b map[string]proto.WorkState) bool {
	if len(a) != len(b) {
		return false
	}
	for origin, w := range b {
		old, ok := a[origin]
		if !ok || !sameOriginCounts(old, w) {
			return false
		}
	}
	return true
}
