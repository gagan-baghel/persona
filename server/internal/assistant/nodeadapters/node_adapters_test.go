package nodeadapters

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

const acme = repositorywire.AdapterID("acme-code")

// computer is one computer as fakeDevices lists it. online puts it in List as online and in ConnectedNodeIDs; warm
// leaves it out of ConnectedNodeIDs (a connection that cannot take a call now).
type computer struct {
	online, warm bool
	connected    time.Time
	inventory    []repositorywire.AdapterInfo
	// inventoryErr fails its node's inventory call; badInventory answers it with what is not an inventory.
	inventoryErr error
	badInventory bool
	// answer is its node's answer to an adapter call; nil answers OK.
	answer func() (json.RawMessage, error)
	// reconnect makes its next node call end the connection it was made on: ConnectedAt moves on before the answer.
	reconnect bool
}

type nodeCall struct {
	machine, method string
	request         repositorywire.AdapterCallRequest
	bound           time.Duration // how long the call's context had left; 0 without a deadline
}

// fakeDevices is the physical devices, as far as the package reads them. A ports.Devices method the package does not
// call is the nil embedded interface's, and panics.
type fakeDevices struct {
	ports.Devices
	mu        sync.Mutex
	computers map[string]*computer
	aliases   map[string]string // Canonical's answers; any other id is its own
	calls     []nodeCall
	// entered, when set, is told each node call's machine as it begins; the call then waits for gate to close.
	entered chan string
	gate    chan struct{}
}

func (d *fakeDevices) List() []devices.Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []devices.Summary
	for id, c := range d.computers {
		out = append(out, devices.Summary{ID: id, Online: c.online, RepoAdapters: true})
	}
	return out
}

func (d *fakeDevices) ConnectedNodeIDs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for id, c := range d.computers {
		if c.online && !c.warm {
			out = append(out, id)
		}
	}
	return out
}

func (d *fakeDevices) ConnectedAt(id string) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.computers[id]; c != nil {
		return c.connected
	}
	return time.Time{}
}

func (d *fakeDevices) Canonical(id string) string {
	if to, ok := d.aliases[id]; ok {
		return to
	}
	return id
}

func (d *fakeDevices) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	d.mu.Lock()
	c := d.computers[id]
	call := nodeCall{machine: id, method: method}
	if deadline, ok := ctx.Deadline(); ok {
		call.bound = time.Until(deadline)
	}
	if method == repositorywire.MethodRepoAdapterCall && json.Unmarshal(params, &call.request) != nil {
		call.method = "undecodable " + method
	}
	d.calls = append(d.calls, call)
	inventory, inventoryErr, badInventory, answer := slices.Clone(c.inventory), c.inventoryErr, c.badInventory, c.answer
	if c.reconnect {
		c.connected, c.reconnect = c.connected.Add(time.Second), false
	}
	entered, gate := d.entered, d.gate
	d.mu.Unlock()
	if entered != nil {
		entered <- id
		<-gate
	}
	if method == repositorywire.MethodRepoAdapterInventory {
		if inventoryErr != nil || badInventory {
			return json.RawMessage(`{"adapters":{}}`), inventoryErr
		}
		return json.Marshal(repositorywire.AdapterInventoryResponse{Adapters: inventory})
	}
	if answer != nil {
		return answer()
	}
	return json.Marshal(repositorywire.AdapterCallResponse{OK: true})
}

func (d *fakeDevices) set(id string, change func(*computer)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(d.computers[id])
}

// takeCalls is the node calls since the last take, by machine for each method in the order they came.
func (d *fakeDevices) takeCalls() []nodeCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = nil
	return calls
}

func machinesOf(calls []nodeCall) []string {
	var out []string
	for _, c := range calls {
		out = append(out, c.machine)
	}
	slices.Sort(out)
	return out
}

func registration(id repositorywire.AdapterID, name string, hosts ...string) repositorywire.AdapterInfo {
	return repositorywire.AdapterInfo{ID: id, Name: name, Hosts: hosts, State: repositorywire.AdapterAvailable,
		Capabilities: []repositorywire.AdapterCapability{repositorywire.AdapterCapabilityPRStatus}}
}

func onlineComputer(inventory ...repositorywire.AdapterInfo) *computer {
	return &computer{online: true, connected: time.Unix(100, 0), inventory: inventory}
}

func TestADuplicateOrInvalidRegistrationIsDroppedAndHidesNoOtherComputers(t *testing.T) {
	d := &fakeDevices{computers: map[string]*computer{
		"computer-a": onlineComputer(registration(acme, "Acme Code", "a.example.com"), registration(acme, "Acme Code", "b.example.com"),
			registration("beta", "Beta", "beta.example.com"), registration("gamma", "Gamma", "github.com")),
		"computer-b": onlineComputer(registration(acme, "Acme Code", "code.example.com")),
		"computer-c": {online: true, warm: true, connected: time.Unix(100, 0), inventory: []repositorywire.AdapterInfo{registration("delta", "Delta", "delta.example.com")}},
	}}
	got := New(d, &Cache{}, false).NodeProviders(t.Context())
	want := []repository.ProviderInfo{
		{ID: repositorywire.NodeAdapterProvider(string(acme)), Name: "Acme Code", Hosts: []string{"code.example.com"},
			State: repository.ProviderAvailable, SourceKind: repositorywire.ProviderSourceNodeAdapter, Machines: []string{"computer-b"}},
		{ID: repositorywire.NodeAdapterProvider("beta"), Name: "Beta", Hosts: []string{"beta.example.com"},
			State: repository.ProviderAvailable, SourceKind: repositorywire.ProviderSourceNodeAdapter, Machines: []string{"computer-a"}},
	}
	if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
		t.Fatalf("providers:\n got %s\nwant %s", g, w)
	}
	calls := d.takeCalls()
	if m := machinesOf(calls); !slices.Equal(m, []string{"computer-a", "computer-b"}) {
		t.Fatalf("asked %v for their inventories, want the two connected computers", m)
	}
	for _, c := range calls {
		if c.method != repositorywire.MethodRepoAdapterInventory || c.bound <= 0 || c.bound > nodeRepoInventoryTimeout {
			t.Fatalf("inventory call %+v, want %s bounded by %s", c, repositorywire.MethodRepoAdapterInventory, nodeRepoInventoryTimeout)
		}
	}
}

func TestAnInventoryLastsForItsConnectionAndItsTTL(t *testing.T) {
	d := &fakeDevices{computers: map[string]*computer{"computer-a": onlineComputer(registration(acme, "Acme Code", "code.example.com"))}}
	cache := &Cache{}
	n := New(d, cache, false)
	before := time.Now()
	n.NodeProviders(t.Context())
	after := time.Now()
	entry := cache.byMachine["computer-a"]
	if len(d.takeCalls()) != 1 || !entry.connected.Equal(time.Unix(100, 0)) ||
		entry.expires.Before(before.Add(nodeRepoInventoryTTL)) || entry.expires.After(after.Add(nodeRepoInventoryTTL)) {
		t.Fatalf("cached %+v, want the connection's inventory for %s", entry, nodeRepoInventoryTTL)
	}
	if missing := n.MissingInventory(n.Connections()); missing != nil || len(n.NodeProviders(t.Context())) != 1 || len(d.takeCalls()) != 0 {
		t.Fatalf("a warm inventory was asked for again (missing %v)", missing)
	}

	cache.ExpireInventory("computer-a")
	if got := New(d, cache, true).NodeProviders(t.Context()); len(got) != 0 || len(d.takeCalls()) != 0 {
		t.Fatalf("an expired inventory still listed %+v, or a cached-only listing asked a computer", got)
	}
	if missing := n.MissingInventory(n.Connections()); len(missing) != 1 || len(n.NodeProviders(t.Context())) != 1 || len(d.takeCalls()) != 1 {
		t.Fatalf("an expired inventory was not asked for again (missing %v)", missing)
	}

	// A new connection asks again within the last one's TTL, and its answer replaces the last one's.
	d.set("computer-a", func(c *computer) {
		c.connected = c.connected.Add(time.Second)
		c.inventory = []repositorywire.AdapterInfo{registration(acme, "Acme Code", "new.example.com")}
	})
	if missing := n.MissingInventory(n.Connections()); !missing["computer-a"].Equal(time.Unix(101, 0)) {
		t.Fatalf("missing after a reconnect: %v", missing)
	}
	if got := n.NodeProviders(t.Context()); len(got) != 1 || !slices.Equal(got[0].Hosts, []string{"new.example.com"}) || len(d.takeCalls()) != 1 {
		t.Fatalf("providers after a reconnect: %+v", got)
	}
}

func TestAnInventoryFromAConnectionThatEndedIsNotKept(t *testing.T) {
	a := onlineComputer(registration(acme, "Acme Code", "code.example.com"))
	a.reconnect = true
	d := &fakeDevices{computers: map[string]*computer{"computer-a": a}}
	cache := &Cache{}
	n := New(d, cache, false)
	if got := n.NodeProviders(t.Context()); len(got) != 0 || len(cache.byMachine) != 0 || len(d.takeCalls()) != 1 {
		t.Fatalf("kept the inventory of a connection that ended while it answered: %+v, %+v", got, cache.byMachine)
	}
	if got := n.NodeProviders(t.Context()); len(got) != 1 || !slices.Equal(got[0].Machines, []string{"computer-a"}) || len(d.takeCalls()) != 1 {
		t.Fatalf("the new connection's inventory: %+v", got)
	}
}

func TestOneConnectionsInventoryIsAskedForOnceAtATime(t *testing.T) {
	d := &fakeDevices{computers: map[string]*computer{"computer-a": onlineComputer(registration(acme, "Acme Code", "code.example.com"))},
		entered: make(chan string, 3), gate: make(chan struct{})}
	cache := &Cache{}
	n := New(d, cache, false)
	first, later := time.Unix(100, 0), time.Unix(101, 0)
	var refreshes sync.WaitGroup
	refreshes.Go(func() { n.refreshInventory(t.Context(), "computer-a", first) })
	<-d.entered
	// The same connection's refresh shares the call in flight (or, coming after it, finds its answer); another
	// connection's does not wait for it.
	refreshes.Go(func() { n.refreshInventory(t.Context(), "computer-a", first) })
	refreshes.Go(func() { n.refreshInventory(t.Context(), "computer-a", later) })
	select {
	case <-d.entered:
	case <-time.After(10 * time.Second):
		close(d.gate)
		t.Fatal("a refresh for another connection waited on the call in flight")
	}
	close(d.gate)
	refreshes.Wait()
	if calls := d.takeCalls(); len(calls) != 2 || !cache.byMachine["computer-a"].connected.Equal(first) {
		t.Fatalf("calls %+v, cached %+v: want one call per connection, and only the live one's answer kept", calls, cache.byMachine)
	}
}

func TestAnInventoryThatFailedIsAskedForAgain(t *testing.T) {
	a := onlineComputer(registration(acme, "Acme Code", "a.example.com"))
	a.inventoryErr = errors.New("the node is away")
	b := onlineComputer(registration(acme, "Acme Code", "b.example.com"))
	b.badInventory = true
	d := &fakeDevices{computers: map[string]*computer{"computer-a": a, "computer-b": b}}
	cache := &Cache{}
	n := New(d, cache, false)
	if got := n.NodeProviders(t.Context()); len(got) != 0 || len(cache.byMachine) != 0 || len(d.takeCalls()) != 2 {
		t.Fatalf("listed or kept a failed inventory: %+v, %+v", got, cache.byMachine)
	}
	if missing := n.MissingInventory(n.Connections()); len(missing) != 2 {
		t.Fatalf("missing after failed inventories: %v", missing)
	}
	d.set("computer-a", func(c *computer) { c.inventoryErr = nil })
	d.set("computer-b", func(c *computer) { c.badInventory = false })
	if got := n.NodeProviders(t.Context()); len(got) != 1 || !slices.Equal(got[0].Machines, []string{"computer-a", "computer-b"}) || len(d.takeCalls()) != 2 {
		t.Fatalf("providers once the inventories answer: %+v", got)
	}
	// A refresh that finds the inventory another one already kept for this connection does not ask again.
	n.refreshInventory(t.Context(), "computer-a", time.Unix(100, 0))
	if calls := d.takeCalls(); len(calls) != 0 {
		t.Fatalf("asked again for a fresh inventory: %+v", calls)
	}
}

func TestOfflineRegistrationsOnlySayWhyAProviderIsOff(t *testing.T) {
	d := &fakeDevices{computers: map[string]*computer{
		"computer-a": onlineComputer(registration(acme, "Old Acme", "a.example.com")),
		"computer-b": onlineComputer(registration(acme, "Acme Code", "b.example.com")),
	}}
	n := New(d, &Cache{}, false)
	if got := n.NodeProviders(t.Context()); len(got) != 1 || got[0].Name != "Old Acme" || !slices.Equal(got[0].Machines, []string{"computer-a", "computer-b"}) ||
		!slices.Equal(got[0].Hosts, []string{"a.example.com", "b.example.com"}) {
		t.Fatalf("two online computers: %+v", got)
	}
	d.takeCalls()
	for _, tc := range []struct {
		offline    []string
		state      string
		name       string
		machines   []string
		hosts      []string
		sourceKind repositorywire.ProviderSourceKind
	}{
		// An online registration after an offline one replaces it: its name and hosts, not the offline one's.
		{[]string{"computer-a"}, repository.ProviderAvailable, "Acme Code", []string{"computer-b"}, []string{"b.example.com"}, repositorywire.ProviderSourceNodeAdapter},
		// An offline registration after an online one adds nothing.
		{[]string{"computer-b"}, repository.ProviderAvailable, "Old Acme", []string{"computer-a"}, []string{"a.example.com"}, repositorywire.ProviderSourceNodeAdapter},
		// With no computer online, the provider is off and keeps every registration's hosts, to say which it serves.
		{[]string{"computer-a", "computer-b"}, repository.ProviderOff, "Old Acme", nil, []string{"a.example.com", "b.example.com"}, repositorywire.ProviderSourceNodeAdapter},
	} {
		for id := range d.computers {
			d.set(id, func(c *computer) { c.online = !slices.Contains(tc.offline, id) })
		}
		got := n.NodeProviders(t.Context())
		if len(got) != 1 || got[0].State != tc.state || got[0].Name != tc.name || !slices.Equal(got[0].Machines, tc.machines) ||
			!slices.Equal(got[0].Hosts, tc.hosts) || got[0].SourceKind != tc.sourceKind || len(d.takeCalls()) != 0 {
			t.Fatalf("offline %v: %+v", tc.offline, got)
		}
	}
	// The refusal names the provider as the last registration of it does.
	_, _, err := n.CallAdapter(t.Context(), "", "", nil, repositorywire.AdapterCallRequest{AdapterID: acme, Op: repositorywire.AdapterOpRepoGet})
	var off *repository.ProviderError
	if !errors.As(err, &off) || *off != (repository.ProviderError{Code: "provider_off", Provider: "Acme Code", SourceKind: repositorywire.ProviderSourceNodeAdapter}) ||
		len(d.takeCalls()) != 0 {
		t.Fatalf("a call with every computer offline: %v", err)
	}
}

func TestACallTriesTheCallersComputerThenTheTasks(t *testing.T) {
	failing := func() (json.RawMessage, error) { return nil, errors.New("the node is away") }
	d := &fakeDevices{aliases: map[string]string{"old-c": "computer-c"}, computers: map[string]*computer{}}
	for _, id := range []string{"computer-c", "computer-a", "computer-b"} {
		c := onlineComputer(registration(acme, "Acme Code", "code.example.com"))
		c.answer = failing
		d.computers[id] = c
	}
	n := New(d, &Cache{}, false)
	n.NodeProviders(t.Context())
	d.takeCalls()
	req := repositorywire.AdapterCallRequest{AdapterID: acme, Op: repositorywire.AdapterOpRepoGet, Params: repositorywire.AdapterPayload(`{"url":"x"}`)}
	for _, tc := range []struct {
		caller, task string
		want         []string
	}{
		{"", "", []string{"computer-a", "computer-b", "computer-c"}},
		{"old-c", "computer-b", []string{"computer-c", "computer-b", "computer-a"}},
		{"", "computer-b", []string{"computer-b", "computer-a", "computer-c"}},
		{"computer-c", "", []string{"computer-c", "computer-a", "computer-b"}},
	} {
		_, _, err := n.CallAdapter(t.Context(), tc.caller, tc.task, []string{"code.example.com"}, req)
		var off *repository.ProviderError
		calls := d.takeCalls()
		var order []string
		for _, c := range calls {
			if c.method != repositorywire.MethodRepoAdapterCall || mustJSON(t, c.request) != mustJSON(t, req) {
				t.Fatalf("call %+v, want the request as given", c)
			}
			order = append(order, c.machine)
		}
		if !slices.Equal(order, tc.want) || !errors.As(err, &off) || off.Code != "provider_off" {
			t.Fatalf("caller %q, task %q: tried %v (%v), want %v", tc.caller, tc.task, order, err, tc.want)
		}
	}
	d.set("computer-b", func(c *computer) {
		c.answer = func() (json.RawMessage, error) {
			return json.Marshal(repositorywire.AdapterCallResponse{OK: true, Data: repositorywire.AdapterPayload(`{"b":1}`)})
		}
	})
	info, reply, err := n.CallAdapter(t.Context(), "", "computer-b", []string{"code.example.com"}, req)
	if err != nil || !reply.OK || string(reply.Data) != `{"b":1}` || info.ID != acme || len(d.takeCalls()) != 1 {
		t.Fatalf("the task's computer answered: %+v, %+v, %v", info, reply, err)
	}
}

func TestACallGoesOnlyToAComputerThatCanTakeIt(t *testing.T) {
	noStatus := registration(acme, "Acme Code", "code.example.com", "other.example.com")
	noStatus.Capabilities = nil
	d := &fakeDevices{computers: map[string]*computer{
		"computer-a": onlineComputer(noStatus, registration("beta", "Beta", "code.example.com", "other.example.com")),
		"computer-b": onlineComputer(registration(acme, "Acme Code", "other.example.com")),
		"computer-c": onlineComputer(registration(acme, "Acme Code", "code.example.com", "other.example.com")),
		"computer-d": onlineComputer(registration(acme, "Acme Code", "code.example.com", "other.example.com")),
	}}
	cold := New(d, &Cache{}, false)
	req := repositorywire.AdapterCallRequest{AdapterID: acme, Op: repositorywire.AdapterOpPRGet}
	if _, _, err := cold.CallAdapter(t.Context(), "", "", nil, req); err == nil || len(d.takeCalls()) != 0 {
		t.Fatalf("a call on a cold cache asked a computer, or answered: %v", err)
	}
	cold.NodeProviders(t.Context())
	d.takeCalls()
	hosts := []string{"code.example.com", "other.example.com"}
	broken := repositorywire.AdapterCallRequest{AdapterID: acme, Op: repositorywire.AdapterOpPRGet, Params: repositorywire.AdapterPayload(`{`)}
	if info, _, err := cold.CallAdapter(t.Context(), "", "", hosts, broken); err == nil || info.ID != "" || len(d.takeCalls()) != 0 {
		t.Fatalf("a request that does not encode was sent, or answered: %+v, %v", info, err)
	}

	// computer-a lacks the operation's capability (and its other adapter is not the one asked for), computer-b lacks a
	// host, and computer-c's connection ends while it answers.
	d.set("computer-c", func(c *computer) { c.reconnect = true })
	if _, _, err := cold.CallAdapter(t.Context(), "", "", hosts, req); err != nil {
		t.Fatalf("call: %v", err)
	}
	if m := machinesOf(d.takeCalls()); !slices.Equal(m, []string{"computer-c", "computer-d"}) {
		t.Fatalf("called %v, want computer-c and computer-d", m)
	}

	// An answer that is not one ends the call: the next computer is not asked.
	d.set("computer-d", func(c *computer) { c.answer = func() (json.RawMessage, error) { return json.RawMessage(`[`), nil } })
	d.set("computer-c", func(c *computer) { c.online = false })
	var answer *repository.AnswerError
	if _, _, err := cold.CallAdapter(t.Context(), "", "", hosts, req); !errors.As(err, &answer) || answer.Why != "invalid adapter response" ||
		!slices.Equal(machinesOf(d.takeCalls()), []string{"computer-d"}) {
		t.Fatalf("an invalid answer: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if info, _, err := cold.CallAdapter(ctx, "", "", hosts, req); !errors.Is(err, context.Canceled) || info.ID != acme || len(d.takeCalls()) != 0 {
		t.Fatalf("a call after its context ended: %+v, %v", info, err)
	}
	if _, _, err := cold.CallAdapter(ctx, "", "", []string{"nowhere.example.com"}, req); !errors.Is(err, context.Canceled) || len(d.takeCalls()) != 0 {
		t.Fatalf("a call no computer can take, after its context ended: %v", err)
	}
}

func TestNoDevicesListNothing(t *testing.T) {
	n := New(nil, &Cache{}, false)
	if n.Connections() != nil || len(n.NodeProviders(t.Context())) != 0 {
		t.Fatal("listed adapters without devices")
	}
	_, _, err := n.CallAdapter(t.Context(), "computer-a", "computer-b", nil, repositorywire.AdapterCallRequest{AdapterID: acme, Op: repositorywire.AdapterOpRepoGet})
	var off *repository.ProviderError
	if !errors.As(err, &off) || off.Code != "provider_off" {
		t.Fatalf("a call without devices: %v", err)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
