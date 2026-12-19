package hub

import (
	"encoding/json"
	"encoding/json/jsontext"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// fleetListBase holds the manager's list as it told it. The strings are the decoder's own, shared with the
// broadcast cache when possible. The zero value knows no list. Machine.fleetListMu guards the base.
type fleetListBase struct {
	epoch   *byte
	raws    []string // in order, from proto.SessionListDecoder
	order   []wireids.SessionID
	muted   []string
	spaces  []assistantwire.FleetSpace
	patches int
	asked   bool
}

func (c *busConn) listEpoch() *byte {
	if c == nil {
		return nil
	}
	return c.fleetListEpoch.Load()
}

func (h *Hub) busFleetSessions(c *busConn, params json.RawMessage) {
	p, rows, err := fleetSessionsParams(params)
	m := h.localMachine(string(p.MachineID))
	if m == nil {
		return
	}
	m.fleetListMu.Lock()
	defer m.fleetListMu.Unlock()
	epoch := c.listEpoch()
	if !h.fleetListOwner(c, m, epoch) {
		return
	}
	if err != nil || !h.takeBusFleetSessions(c, m, epoch, p, rows, nil, 0) {
		m.fleetList.raws = nil // no patch can apply across an unreadable whole list
	}
}

func (h *Hub) busFleetSessionsPatch(c *busConn, params json.RawMessage) {
	var patch assistantwire.FleetSessionsPatch
	err := json.Unmarshal(params, &patch)
	m := h.localMachine(string(patch.MachineID))
	if m == nil {
		return
	}
	m.fleetListMu.Lock()
	defer m.fleetListMu.Unlock()
	epoch := c.listEpoch()
	if !h.fleetListOwner(c, m, epoch) {
		return
	}
	base := &m.fleetList
	if base.epoch == epoch && base.asked {
		return // wait for the whole list already requested
	}
	if err == nil && base.epoch == epoch {
		if full, order := base.apply(patch, h.busMaxMessage()-assistantwire.FleetSessionsEnvelopeBytes); full != nil {
			p, rows, err := fleetSessionsParams(full)
			if err == nil && rows != nil && h.takeBusFleetSessions(c, m, epoch, p, rows, order, base.patches+1) {
				return
			}
		}
	}
	*base = fleetListBase{epoch: epoch}
	if c != nil && c.peer != nil {
		p := assistantwire.FleetSessionsResync{MachineID: patch.MachineID}
		base.asked = c.peer.Notify(assistantwire.EventFleetSessionsResync, p) == nil
	}
}

func (h *Hub) fleetListOwner(c *busConn, m *Machine, epoch *byte) bool {
	// An event may have waited for the machine lock after busEvent checked the connection.
	return (epoch == nil || h.busCurrent(c)) && h.ownsMachine(c, m.cfg.ID) == nil
}

func fleetSessionsParams(params []byte) (p assistantwire.FleetSessions, rows []jsontext.Value, err error) {
	rest, rows, scanned := proto.ScanSessionList(params)
	if !scanned || !proto.DecodeChangedSessions {
		err = json.Unmarshal(params, &p)
		return p, nil, err
	}
	err = json.Unmarshal(rest, &p)
	return p, rows, err
}

// takeBusFleetSessions decodes and takes a whole or rebuilt list. A patch's expected order also validates each
// row's identity before anything is published. A whole list keeps the legacy decoder's acceptance rules.
func (h *Hub) takeBusFleetSessions(c *busConn, m *Machine, epoch *byte, p assistantwire.FleetSessions, rows []jsontext.Value, order []wireids.SessionID, patches int) bool {
	var raws []string
	if rows != nil {
		var err error
		p.Sessions, raws, err = m.lists.Decode(rows)
		if err != nil {
			return false
		}
	}
	if order != nil {
		for i, id := range order {
			if wireids.SessionID(p.Sessions[i].SessionID) != id {
				return false
			}
		}
	}
	m.fleetList.take(epoch, p, raws, patches)
	m.archivedOnlyOf(c.managerID())
	h.takeFleetSessionsFrom(m, p, raws)
	return true
}

func (b *fleetListBase) take(epoch *byte, p assistantwire.FleetSessions, raws []string, patches int) {
	order := b.order
	*b = fleetListBase{epoch: epoch}
	if raws == nil {
		return
	}
	order = order[:0]
	for i := range raws {
		order = append(order, wireids.SessionID(p.Sessions[i].SessionID))
	}
	clear(order[len(order):cap(order)])
	b.raws, b.order, b.muted, b.spaces, b.patches = raws, order, p.Muted, p.Spaces, patches
}

// apply rebuilds the manager's whole list, in FleetSessions field order and with the original row bytes. It
// leaves the base untouched, so a malformed patch cannot change what the apps see.
func (b *fleetListBase) apply(p assistantwire.FleetSessionsPatch, limit int) ([]byte, []wireids.SessionID) {
	if b.raws == nil || p.Base == nil || *p.Base != b.patches || p.Rows == nil {
		return nil, nil
	}
	rows := make(map[wireids.SessionID]string, len(b.order))
	for i, id := range b.order {
		if _, twice := rows[id]; twice || id == "" {
			return nil, nil
		}
		rows[id] = b.raws[i]
	}
	order := b.order
	if p.Order != nil {
		order = *p.Order
	}
	muted, spaces := b.muted, b.spaces
	if p.Muted != nil {
		muted = *p.Muted
	}
	if p.Spaces != nil {
		spaces = *p.Spaces
	}
	machine, _ := json.Marshal(p.MachineID)
	const head, sessions = `{"machine_id":`, `,"sessions":[`
	tail := []byte{']'}
	if len(muted) > 0 {
		raw, _ := json.Marshal(muted)
		tail = append(append(tail, `,"muted":`...), raw...)
	}
	if len(spaces) > 0 {
		raw, _ := json.Marshal(spaces)
		tail = append(append(tail, `,"spaces":`...), raw...)
	}
	tail = append(tail, '}')
	size := len(head) + len(machine) + len(sessions) + len(tail) + max(0, len(order)-1)
	seen := make(map[wireids.SessionID]bool, len(order))
	used := 0
	for _, id := range order {
		if id == "" || seen[id] {
			return nil, nil
		}
		seen[id] = true
		if row, ok := p.Rows[id]; ok {
			size += len(row)
			used++
		} else if row, ok := rows[id]; ok {
			size += len(row)
		} else {
			return nil, nil
		}
	}
	if used != len(p.Rows) || size > limit {
		return nil, nil
	}
	full := append(make([]byte, 0, size), head...)
	full = append(full, machine...)
	full = append(full, sessions...)
	for i, id := range order {
		if i > 0 {
			full = append(full, ',')
		}
		if row, ok := p.Rows[id]; ok {
			full = append(full, row...)
		} else {
			full = append(full, rows[id]...)
		}
	}
	return append(full, tail...), order
}
