// Package nodeadapters lists the repository adapters the user's computers declare and routes an adapter call to one
// of them (repositorywire's repo-adapter methods). Each computer's inventory is cached for one node connection and
// nodeRepoInventoryTTL; an adapter id a node lists twice, or an invalid registration, is dropped. A computer that went
// offline keeps its registration only to say why its provider is off: only online registrations route a call or add
// a host to an available provider. The assistant root package holds the Cache in its Service and hands New the
// physical devices.
//
//persona:layer application
package nodeadapters

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"golang.org/x/sync/singleflight"
)

const (
	nodeRepoInventoryTTL     = 30 * time.Second
	nodeRepoInventoryTimeout = 2 * time.Second
)

// Cache is the computers' repository adapter inventories, each kept for nodeRepoInventoryTTL and only for the node
// connection that reported it. Its zero value is an empty cache; it must not be copied after first use.
type Cache struct {
	mu        sync.Mutex
	byMachine map[string]nodeRepoInventory
	refresh   singleflight.Group
}

type nodeRepoInventory struct {
	connected time.Time
	expires   time.Time
	adapters  []repositorywire.AdapterInfo
}

type nodeRepoRegistration struct {
	machine   string
	connected time.Time
	online    bool
	info      repositorywire.AdapterInfo
}

// Adapters reads the computers' adapters through devs (the physical devices) and keeps their inventories in
// cache. cachedOnly lists only what cache already holds, without asking a computer for its inventory.
type Adapters struct {
	devs       ports.Devices
	cache      *Cache
	cachedOnly bool
}

// New reads the computers through devs, which a caller hands as the physical devices, and keeps their inventories in
// cache. With cachedOnly, a listing reads only what cache holds and asks no computer.
func New(devs ports.Devices, cache *Cache, cachedOnly bool) Adapters {
	return Adapters{devs: devs, cache: cache, cachedOnly: cachedOnly}
}

// Connections is the computers that declare repository adapters and are online, each with when its node connection
// began; nil without devices. It uses live transports as well as the advertised capabilities. A warm device can still
// be shown as online.
func (n Adapters) Connections() map[string]time.Time {
	if n.devs == nil {
		return nil
	}
	live := make(map[string]bool)
	for _, id := range n.devs.ConnectedNodeIDs() {
		live[id] = true
	}
	online := make(map[string]time.Time)
	for _, machine := range n.devs.List() {
		if machine.Online && machine.RepoAdapters && live[machine.ID] {
			online[machine.ID] = n.devs.ConnectedAt(machine.ID)
		}
	}
	return online
}

// MissingInventory is the computers of online (Connections' answer) whose cached inventory is from another connection
// or has expired; nil when there is none.
func (n Adapters) MissingInventory(online map[string]time.Time) map[string]time.Time {
	n.cache.mu.Lock()
	defer n.cache.mu.Unlock()
	now := time.Now()
	var missing map[string]time.Time
	for machine, connected := range online {
		entry := n.cache.byMachine[machine]
		if entry.connected != connected || !now.Before(entry.expires) {
			if missing == nil {
				missing = make(map[string]time.Time)
			}
			missing[machine] = connected
		}
	}
	return missing
}

func (n Adapters) refreshInventory(ctx context.Context, machine string, connected time.Time) {
	_, _, _ = n.cache.refresh.Do(machine+"\x00"+connected.String(), func() (any, error) {
		n.cache.mu.Lock()
		entry := n.cache.byMachine[machine]
		n.cache.mu.Unlock()
		if entry.connected == connected && time.Now().Before(entry.expires) {
			return nil, nil
		}
		call, cancel := context.WithTimeout(ctx, nodeRepoInventoryTimeout)
		defer cancel()
		raw, err := n.devs.CallNode(call, machine, repositorywire.MethodRepoAdapterInventory, nil)
		if err != nil {
			return nil, err
		}
		var reply repositorywire.AdapterInventoryResponse
		if err := json.Unmarshal(raw, &reply); err != nil {
			return nil, err
		}
		// A duplicate id on one node is ambiguous. A bad registration does not hide another node's good one.
		seen := make(map[repositorywire.AdapterID]int)
		for _, info := range reply.Adapters {
			seen[info.ID]++
		}
		valid := slices.DeleteFunc(reply.Adapters, func(info repositorywire.AdapterInfo) bool {
			return seen[info.ID] != 1 || !info.Valid()
		})
		n.cache.mu.Lock()
		defer n.cache.mu.Unlock()
		if n.devs.ConnectedAt(machine) != connected {
			return nil, nil
		}
		if n.cache.byMachine == nil {
			n.cache.byMachine = make(map[string]nodeRepoInventory)
		}
		n.cache.byMachine[machine] = nodeRepoInventory{connected: connected, expires: time.Now().Add(nodeRepoInventoryTTL), adapters: valid}
		return nil, nil
	})
}

func (n Adapters) registrations(ctx context.Context) []nodeRepoRegistration {
	online := n.Connections()
	if !n.cachedOnly {
		if missing := n.MissingInventory(online); len(missing) != 0 {
			var pending sync.WaitGroup
			for machine, connected := range missing {
				pending.Go(func() { n.refreshInventory(ctx, machine, connected) })
			}
			pending.Wait()
			online = n.Connections()
		}
	}
	n.cache.mu.Lock()
	now := time.Now()
	maps.DeleteFunc(n.cache.byMachine, func(_ string, entry nodeRepoInventory) bool { return !now.Before(entry.expires) })
	var out []nodeRepoRegistration
	for machine, entry := range n.cache.byMachine {
		connected, live := online[machine]
		for _, info := range entry.adapters {
			out = append(out, nodeRepoRegistration{machine: machine, connected: entry.connected, online: live && connected == entry.connected, info: info})
		}
	}
	n.cache.mu.Unlock()
	slices.SortFunc(out, func(a, b nodeRepoRegistration) int { return cmp.Compare(a.machine, b.machine) })
	return out
}

// NodeProviders is one provider per adapter id, sorted by id: available, with its computers, when an online computer
// declares it, otherwise off. Its hosts are those of its online registrations, or all of its registrations' when it
// is off.
func (n Adapters) NodeProviders(ctx context.Context) []repository.ProviderInfo {
	byID := make(map[string]repository.ProviderInfo)
	for _, reg := range n.registrations(ctx) {
		id := repositorywire.NodeAdapterProvider(string(reg.info.ID))
		p := byID[id]
		// Retain offline metadata only to explain unavailability. Live routes and hosts use online registrations.
		if !reg.online && p.State == repository.ProviderAvailable {
			continue
		}
		if p.ID == "" || p.State == repository.ProviderOff && reg.online {
			p = repository.ProviderInfo{ID: id, Name: reg.info.Name, LinkKinds: slices.Clone(reg.info.LinkKinds),
				State: repository.ProviderOff, SourceKind: repositorywire.ProviderSourceNodeAdapter}
		}
		if reg.online {
			p.State = repository.ProviderAvailable
			p.Machines = append(p.Machines, reg.machine)
		}
		p.Hosts = append(p.Hosts, reg.info.Hosts...)
		byID[id] = p
	}
	out := make([]repository.ProviderInfo, 0, len(byID))
	for _, p := range byID {
		slices.Sort(p.Hosts)
		p.Hosts = slices.Compact(p.Hosts)
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b repository.ProviderInfo) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// CallAdapter calls the adapter req names on the first online computer whose registration of it allows req's operation
// and declares every host in hosts. The computers are tried by machine id, except that the tool caller's computer
// (caller) comes first and the task's (taskMachine) next; "" names none.
func (n Adapters) CallAdapter(ctx context.Context, caller, taskMachine string, hosts []string, req repositorywire.AdapterCallRequest) (repositorywire.AdapterInfo, repositorywire.AdapterCallResponse, error) {
	// The registry already discovered the provider. Read live presence again before using its inventory.
	n.cachedOnly = true
	registrations := n.registrations(ctx)
	if n.devs != nil && (caller != "" || taskMachine != "") {
		preferred, task := n.devs.Canonical(caller), n.devs.Canonical(taskMachine)
		rank := func(machine string) int {
			switch machine {
			case preferred:
				return 0
			case task:
				return 1
			default:
				return 2
			}
		}
		slices.SortStableFunc(registrations, func(a, b nodeRepoRegistration) int { return cmp.Compare(rank(a.machine), rank(b.machine)) })
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return repositorywire.AdapterInfo{}, repositorywire.AdapterCallResponse{}, err
	}
	info := repositorywire.AdapterInfo{}
	for _, reg := range registrations {
		if reg.info.ID != req.AdapterID {
			continue
		}
		info = reg.info
		if !reg.online || !reg.info.Allows(req.Op) || slices.ContainsFunc(hosts, func(host string) bool { return !slices.Contains(reg.info.Hosts, host) }) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return info, repositorywire.AdapterCallResponse{}, err
		}
		data, err := n.devs.CallNode(ctx, reg.machine, repositorywire.MethodRepoAdapterCall, raw)
		if err != nil || n.devs.ConnectedAt(reg.machine) != reg.connected {
			continue
		}
		var reply repositorywire.AdapterCallResponse
		if json.Unmarshal(data, &reply) != nil {
			return info, reply, &repository.AnswerError{Why: "invalid adapter response"}
		}
		return info, reply, nil
	}
	if err := ctx.Err(); err != nil {
		return info, repositorywire.AdapterCallResponse{}, err
	}
	return info, repositorywire.AdapterCallResponse{}, &repository.ProviderError{
		Code: "provider_off", Provider: info.Name, SourceKind: repositorywire.ProviderSourceNodeAdapter,
	}
}
