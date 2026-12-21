package hub

import (
	"net/url"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/sessioncache"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// The Agents list's space order (with_space_order=1, featureSessionsSpaceOrder; docs/protocol/agent-states.md "Space
// order"): each manager orders its computers' spaces by the iPhone's rule (assistant/spaceorder) and tells them with
// each computer's list (assistantwire.FleetSessions.Spaces), each with a key. The hub keeps every computer's last, and
// a page that asks gets the spaces of the computers it covers ordered by those keys, byte by byte: it merges the
// managers' order across computers and managers, and decides nothing of it (docs/server/architecture.md "The hub is
// only a communication center"). The pure merge/order and query parsing live in sessioncache.

// Root aliases keep the wire DTO and the root white-box tests on the old names.
type spaceRef = sessioncache.SpaceRef
type spaceOrderedPage = sessioncache.SpaceOrderedPage

// spaceOrderAsked says whether a page read asks for the space order: with_space_order once, 1 or true; 0, false and
// no key are no; the key repeated or another value is invalid_query.
func spaceOrderAsked(q url.Values) (bool, error) {
	return sessioncache.ParseSpaceOrderAsked(q)
}

// keepSpaces keeps machine's spaces as its manager told them with its list, and says whether they changed.
func (h *Hub) keepSpaces(machine string, spaces []assistantwire.FleetSpace) bool {
	f := &h.reported
	f.mu.Lock()
	defer f.mu.Unlock()
	changed := !slices.Equal(f.spaces[machine], spaces)
	if f.spaces == nil {
		f.spaces = map[string][]assistantwire.FleetSpace{}
	}
	f.spaces[machine] = spaces // none from an older manager, or when nothing there runs
	return changed
}

// listRevision is the paged list's revision now.
func (h *Hub) listRevision() string {
	h.sessionsMu.Lock()
	defer h.sessionsMu.Unlock()
	return h.listCache.index.Revision()
}

// spaceOrderHint tells the list-mode apps that the space order changed while no row did: a sessions_list hint with
// "space_order": true, which an app that reads the order reads again on even at a revision it holds (a pin moves
// spaces without changing a row). An app that does not read the order holds the revision and reads nothing. A change
// that also changes rows needs none: its own hint, of a new revision, has the order read again.
func (h *Hub) spaceOrderHint() {
	hint := sessioncache.SpaceOrderHintBytes(h.listRevision())
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.listMode {
			c.queue(hint)
		}
	}
}

// spaceOrder is the Agents list's spaces on the computers a page covers (its machine_id, its manager, an extension
// token's own computers when they are not all of them: limited), in the order of the keys their managers told; a
// computer the hub no longer has is none of them. Never nil.
func (h *Hub) spaceOrder(opts sessionlist.Options, own []string, limited bool) []spaceRef {
	var all []sessioncache.ToldSpace
	f := &h.reported
	f.mu.Lock()
	for mid, spaces := range f.spaces {
		for _, sp := range spaces {
			all = append(all, sessioncache.ToldSpace{Machine: mid, Space: sp})
		}
	}
	f.mu.Unlock()
	covered := map[string]bool{}
	covers := func(mid string) bool {
		c, ok := covered[mid]
		if !ok {
			c = h.localMachine(mid) != nil && (opts.Machine == "" || mid == opts.Machine) &&
				(opts.Manager == "" || h.machineOwner(mid) == opts.Manager) && (!limited || slices.Contains(own, mid))
			covered[mid] = c
		}
		return c
	}
	return sessioncache.OrderSpaces(all, covers)
}
