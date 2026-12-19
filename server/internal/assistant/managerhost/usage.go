package managerhost

import (
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// UsageMembership joins a batch of local session counts to the manager's
// directions. Neither a launcher, a directory nor a session ID alone proves
// ownership. Only registered directions, including ended ones, can own usage.
type UsageMembership struct {
	known   map[string]bool
	leaders map[[2]string]wireids.ConversationID
	filed   map[[2]string]string
	links   []usageLink
}

type usageLink struct {
	machine, session, direction, legacy string
	from, until                         time.Time
}

func NewUsageMembership(main string, special map[[2]string]bool, known map[string]bool) *UsageMembership {
	m := &UsageMembership{known: known, leaders: map[[2]string]wireids.ConversationID{}, filed: map[[2]string]string{}}
	for key := range special {
		switch {
		case key[1] == main && main != "":
			m.leaders[key] = devicewire.UsageMain
		case known[key[1]]:
			m.leaders[key] = wireids.ConversationID(key[1])
		}
	}
	return m
}

// File ignores tombstones retained only for undo.
func (m *UsageMembership) File(key [2]string, direction string, live bool) {
	if live {
		m.filed[key] = direction
	}
}

// Link includes released assignments so replaying an old minute still
// finds the worker's then-current task. Only legacy tasks need inference.
func (m *UsageMembership) Link(machine, session, task, direction string, stored bool, from time.Time, ends ...*time.Time) {
	if machine == "" || session == "" || direction == "" && (stored || task == "") {
		return
	}
	link := usageLink{machine: machine, session: session, direction: direction, legacy: task, from: from}
	for _, end := range ends {
		if end != nil && (link.until.IsZero() || end.Before(link.until)) {
			link.until = *end
		}
	}
	m.links = append(m.links, link)
}

// Lookup is for one serial batch writer. Canonicalize outside the task
// lock, resolve each logical root once and build the legacy task projection
// only when this batch actually contains one of its workers.
func (m *UsageMembership) Lookup(canonical func(string) string, root conversationhistory.LogicalLookup, legacy func(map[string]string) map[string]string) devices.UsageOwnerLookup {
	machines := map[string]string{}
	keyOf := func(machine, session string) [2]string {
		if _, ok := machines[machine]; !ok {
			machines[machine] = canonical(machine)
		}
		return [2]string{machines[machine], session}
	}
	links := map[[2]string][]usageLink{}
	for _, link := range m.links {
		key := keyOf(link.machine, link.session)
		links[key] = append(links[key], link)
	}
	m.links = nil
	effective := sync.OnceValue(func() map[string]string {
		directions := make(map[string]string, len(m.known))
		for id := range m.known {
			directions[id] = id
		}
		return legacy(directions)
	})
	roots := map[[2]string][2]string{}
	return func(machine, session string, minute int64) devicewire.UsageOwner {
		physical := [2]string{machine, session}
		key, seen := roots[physical]
		if !seen {
			c, err := root(machine, session)
			if err != nil || c != nil && c.Deleted {
				return devicewire.UsageOwner{}
			}
			if c != nil {
				machine, session = c.MachineID, c.SessionID
			}
			key = keyOf(machine, session)
			roots[physical] = key
		}
		if id := m.leaders[key]; id != "" {
			return devicewire.UsageOwner{DirectionID: id, Role: devicewire.UsageLeader}
		}
		// Task placement precedes filing. A minute straddling two different
		// assignments cannot be split honestly.
		start := time.Unix(minute, 0)
		var owner string
		for _, link := range links[key] {
			if !link.from.Before(start.Add(time.Minute)) || !link.until.IsZero() && !link.until.After(start) {
				continue
			}
			id := link.direction
			if id == "" {
				id = effective()[link.legacy]
			}
			if id == "" {
				continue
			}
			if owner != "" && owner != id {
				return devicewire.UsageOwner{}
			}
			owner = id
		}
		if owner == "" {
			owner = m.filed[key]
		}
		if !m.known[owner] {
			return devicewire.UsageOwner{}
		}
		return devicewire.UsageOwner{DirectionID: wireids.ConversationID(owner), Role: devicewire.UsageWorker}
	}
}
