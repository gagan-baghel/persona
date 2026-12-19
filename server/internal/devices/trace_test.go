package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The hub's call to the manager carries the send's trace (rpc.WithTrace), the manager accepts its hub's trace (as
// bus.Client does) and passes it on with the node call, so the node's span of the send starts under the hub's; a call
// that came with none carries none.
func TestNodeCallPassesTheHubsTraceOn(t *testing.T) {
	d := newTestDevices(t)
	n := &testNode{}
	connectedMachine(t, d, "box", n)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	hubSide, managerSide := net.Pipe()
	defer hubSide.Close()
	defer managerSide.Close()
	hub, manager := rpc.New("h", hubSide), rpc.New("s", managerSide)
	manager.AcceptTrace = true
	manager.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		out, _, err := d.Request(ctx, method, params)
		return out, err
	}
	go func() { _ = hub.Serve(ctx, hubSide) }()
	go func() { _ = manager.Serve(ctx, managerSide) }()

	const trace = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	var out json.RawMessage
	call := devicewire.NodeCall{MachineID: "box", Method: "session.send", TimeoutMS: 2000}
	if err := hub.Call(rpc.WithTrace(ctx, trace), devicewire.MethodCall, call, &out); err != nil {
		t.Fatal(err)
	}
	call.Method = "fs.list"
	if err := hub.Call(ctx, devicewire.MethodCall, call, &out); err != nil {
		t.Fatal(err)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if got := fmt.Sprint(n.traces); got != "[session.send "+trace+"]" {
		t.Errorf("the node saw traces %s", got)
	}
}
