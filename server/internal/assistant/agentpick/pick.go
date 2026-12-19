// Package agentpick chooses the live Agent session a task message goes to. It is a pure ordering helper moved out
// of the assistant root package so the root's OnlyShrinks line budget stays neutral (#31963).
//
//persona:layer library
package agentpick

import (
	"slices"
	"sort"

	"github.com/nwverse/persona/server/internal/proto"
)

// Pick returns the highest-priority session (needs-you, then working, then unread, then any) and breaks ties by the
// most recent update. An empty list yields the zero Session, which callers refuse rather than index past the end.
func Pick(agents []proto.Session) proto.Session {
	if len(agents) == 0 {
		return proto.Session{}
	}
	rank := map[string]int{proto.StateNeedsYou: 0, proto.StateWorking: 1, proto.StateUnread: 2}
	list := slices.Clone(agents)
	sort.SliceStable(list, func(i, j int) bool {
		ri, ok := rank[list[i].State]
		if !ok {
			ri = 3
		}
		rj, ok := rank[list[j].State]
		if !ok {
			rj = 3
		}
		if ri != rj {
			return ri < rj
		}
		return list[i].UpdatedAt.After(list[j].UpdatedAt)
	})
	return list[0]
}
