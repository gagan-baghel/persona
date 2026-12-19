package devices

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

const (
	pathClassLocal, pathClassDirect, pathClassHub = 0, 1, 2
	viaHub, kindHub                               = "hub", "hub"
)

var pathCheckEvery = 2 * time.Second

type (
	pathInfo = devicewire.PathInfo
	nodePath struct {
		key, via, hub, mid string
		src                *Machine
		rec                devicewire.RecMachine
	}
	pathHealth struct {
		failUntil  time.Time
		fails, rtt int
		err        string
		gen        uint64
	}
	fleet struct {
		mu, saveIDs, saveUIDs                  sync.Mutex
		derived, derivedByID, pathOwner        map[string]*Machine
		absorbed                               map[*Machine]*Machine
		paths                                  map[*Machine][]*nodePath
		ids, uids                              map[string]string
		uidGen, savedUIDGen, idGen, savedIDGen uint64
		uidsLoadFailed, idsLoadFailed          bool
		health                                 map[string]*pathHealth
		cancel                                 map[*Machine]context.CancelFunc
		changed                                chan struct{}
		order                                  []*Machine
	}
)

func cfgPath(m *Machine) *nodePath {
	return &nodePath{key: "cfg:" + m.cfg.ID, via: kindOf(m.cfg), src: m}
}
func kindOf(c MachineConfig) string           { return cmp.Or(c.Kind, "ssh") }
func (d *Devices) hubNameOf(id string) string { return hubNameCfg(d.config(), id) }
func ShortenTimings(a, b, c time.Duration) {
	pathCheckEvery, serviceProbeEvery, connectorRefusedWait = a, b, c
}
func (d *Devices) fleetChanged() <-chan struct{} {
	d.fleet.mu.Lock()
	d.fleet.init()
	c := d.fleet.changed
	d.fleet.mu.Unlock()
	return c
}
func (p *nodePath) class() int {
	if p.via == viaHub {
		return pathClassHub
	}
	if p.via == "local" {
		return pathClassLocal
	}
	return pathClassDirect
}
func (f *fleet) init() {
	if f.paths == nil {
		f.derived, f.derivedByID, f.pathOwner = map[string]*Machine{}, map[string]*Machine{}, map[string]*Machine{}
		f.absorbed, f.paths = map[*Machine]*Machine{}, map[*Machine][]*nodePath{}
		f.ids, f.uids, f.health = map[string]string{}, map[string]string{}, map[string]*pathHealth{}
		f.cancel, f.changed = map[*Machine]context.CancelFunc{}, make(chan struct{})
	}
}
func (d *Devices) machinesNow() []*Machine {
	d.fleet.mu.Lock()
	o := d.fleet.order
	d.fleet.mu.Unlock()
	if o == nil {
		return d.cfgMachines()
	}
	return slices.Clone(o)
}
func (d *Devices) fleetAll() []*Machine {
	out := d.cfgMachines()
	d.fleet.mu.Lock()
	defer d.fleet.mu.Unlock()
	return slices.AppendSeq(out, maps.Values(d.fleet.derived))
}
func (d *Devices) machineByID(id string) *Machine {
	if id == "" {
		return nil
	}
	id = d.aliasMachineID(id)
	entry, f := d.cfgMachine(id), &d.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if entry != nil {
		return cmp.Or(f.absorbed[entry], entry)
	}
	if m := f.derivedByID[id]; m != nil {
		return m
	}
	for _, m := range f.derived {
		if m.cfg.ID == id {
			return m
		}
	}
	return nil
}

// aliasMachineID follows the configured MachineAliases to the id that physically carries the named machine. Chains
// are followed to their end; a cycle stops at the first repeated id so resolution fails through the normal lookup
// instead of looping.
func (d *Devices) aliasMachineID(id string) string {
	seen := make(map[string]struct{}, len(d.opts.MachineAliases))
	for {
		to, ok := d.opts.MachineAliases[id]
		if !ok || to == "" || to == id {
			return id
		}
		if _, dup := seen[id]; dup {
			return id
		}
		seen[id] = struct{}{}
		id = to
	}
}
func (d *Devices) pathsOf(m *Machine) []*nodePath {
	if m == nil {
		return nil
	}
	f := &d.fleet
	f.mu.Lock()
	defer f.mu.Unlock()
	if ps, ok := f.paths[m]; ok || m.derived {
		return ps
	}
	// An absorbed entry already has a path in its owner's immutable group.
	if ps := f.paths[f.absorbed[m]]; len(ps) != 0 {
		for i, p := range ps {
			if p.src == m {
				return ps[i : i+1 : i+1]
			}
		}
	}
	return []*nodePath{cfgPath(m)}
}
func hubNameCfg(cfg devicewire.Config, id string) string {
	if id == cfg.HubID {
		return cfg.HubName
	}
	if cfg.Mesh != nil {
		return cmp.Or(cfg.Mesh.Hubs[id].Name, id)
	}
	return id
}
func (d *Devices) meshSettling() time.Duration {
	if m := d.config().Mesh; m != nil && time.Now().Before(m.SettleUntil) {
		return time.Until(m.SettleUntil)
	}
	return 0
}
func (d *Devices) meshWait() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cfgChanged == nil {
		d.cfgChanged = make(chan struct{})
	}
	return d.cfgChanged
}
