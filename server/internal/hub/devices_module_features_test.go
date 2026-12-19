package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

const extraEnginesFeature = "module.engines-extra"

func init() { RegisterLiveNodeModuleFeature(extraEnginesFeature) }

func TestNodeHubFeaturesFollowDefaultManager(t *testing.T) {
	const primary, other = assistantwire.AssistantID, "m-other"
	const online, offline = "online-node", "offline-node"
	h := newTestHub(t)
	h.bus.idents = newMemManagerStore()
	h.cfg.Machines = []MachineConfig{{ID: online, Kind: "ssh"}, {ID: offline, Kind: "ssh"}}
	h.startDevices(t.Context())
	srv := newHubServer(t, h)
	calls := make(chan devicewire.NodeCall, 16)
	connect := func(id string, features []string) *rawBus {
		t.Helper()
		c := dialRawBusWith(t, srv, busToken(t, h, id, id), func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method != devicewire.CallMethod.Name {
				return echoService(ctx, method, params)
			}
			var call devicewire.NodeCall
			if err := json.Unmarshal(params, &call); err != nil {
				return nil, err
			}
			if call.Method == nodeproto.MethodConfigure {
				calls <- call
			}
			return struct{}{}, nil
		})
		if err := c.call(assistantwire.MethodHello, busManagerHello{ID: id, Features: features}, nil); err != nil {
			t.Fatal(err)
		}
		return c
	}
	on := []string{"modules", extraEnginesFeature}
	off := []string{"modules"}
	a := connect(primary, on)
	b := connect(other, on)
	at := time.Now().UTC()
	report := func(reconnect bool) {
		t.Helper()
		st := devicewire.States{Machines: []devicewire.State{
			{Machine: proto.Machine{ID: online, Online: true}, Connected: true, ConnectedAt: at},
			{Machine: proto.Machine{ID: offline, Online: reconnect}, Connected: reconnect, ConnectedAt: at},
		}}
		if err := a.peer.Notify(devicewire.EventState, st); err != nil {
			t.Fatal(err)
		}
		if err := a.call("ping", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	report(false)
	status := func(c *rawBus, features []string) {
		t.Helper()
		if err := c.peer.Notify(assistantwire.EventManagerStatus, assistantwire.ManagerStatus{ModuleFeatures: features}); err != nil {
			t.Fatal(err)
		}
		if err := c.call("ping", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	assertFeatures := func(raw json.RawMessage, want bool) {
		t.Helper()
		var features []string
		if err := json.Unmarshal(raw, &features); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(features, "modules") || slices.Contains(features, extraEnginesFeature) != want {
			t.Fatalf("hub features = %v, want engines-extra enabled = %t", features, want)
		}
	}
	handoff := func(id string, want bool) {
		t.Helper()
		var r devicewire.ConnectedReply
		if err := a.call(devicewire.ConnectedMethod.Name, devicewire.Connected{MachineID: id, ConnectedAt: at}, &r); err != nil {
			t.Fatal(err)
		}
		assertFeatures(r.Configure["hub_features"], want)
	}
	push := func(want bool) {
		t.Helper()
		call := receiveWithin(t, calls, 5*time.Second, "no online node config update")
		if call.Method != nodeproto.MethodConfigure || call.MachineID != online {
			t.Fatalf("node call = %+v, want node.configure to %s", call, online)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(call.Params, &fields); err != nil {
			t.Fatal(err)
		}
		assertFeatures(fields["hub_features"], want)
	}
	noPush := func() {
		t.Helper()
		select {
		case call := <-calls:
			t.Fatalf("unexpected node call %+v", call)
		case <-time.After(40 * time.Millisecond):
		}
	}
	handoff(online, true)
	status(b, off)
	noPush()
	status(a, []string{"modules", extraEnginesFeature, "module.briefing"})
	noPush() // Changing another module leaves the nodes alone.
	status(a, off)
	push(false)
	status(a, on)
	push(true)
	if code := managersDo(t, h, srv, http.MethodPatch, "/api/v1/managers/"+other, map[string]bool{"default": true}, nil); code != http.StatusOK {
		t.Fatalf("switching the default manager: HTTP %d", code)
	}
	push(false) // The machine still belongs to the primary manager, but its feature policy now comes from the other one.
	status(a, off)
	noPush()
	status(b, on)
	push(true)
	status(b, off)
	push(false)
	if err := b.call(assistantwire.MethodHello, busManagerHello{ID: other, Features: on}, nil); err != nil {
		t.Fatal(err)
	}
	push(true) // A legacy manager can repeat hello instead of publishing a live status.
	status(b, off)
	push(false)
	noPush() // The offline machine has yet to receive a live call.
	report(true)
	handoff(offline, false)
}
