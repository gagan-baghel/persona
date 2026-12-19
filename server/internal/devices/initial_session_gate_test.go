package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// When initial node.configure fails transiently on a new node connection, the manager
// must retry sending node.configure with machine_id so the node's session listing gate
// does not stay closed for the lifetime of the connection.
func TestManagerRetriesInitialNodeConfigureToOpenGate(t *testing.T) {
	oldWait := initialConfigRetryWait
	initialConfigRetryWait = 30 * time.Millisecond
	t.Cleanup(func() { initialConfigRetryWait = oldWait })

	d := newTestDevices(t)
	var cfgCalls atomic.Int32
	var listCalls atomic.Int32
	var seenMachineID atomic.Bool

	dial := func(context.Context) (net.Conn, error) {
		managerSide, nodeSide := net.Pipe()
		p := rpc.New("n", nodeSide)
		p.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
			switch method {
			case "node.info":
				return proto.NodeInfo{Hostname: "box", OS: "linux", Arch: "amd64", Home: "/home/me", Version: "test"}, nil
			case nodeproto.MethodConfigure:
				if cfgCalls.Add(1) == 1 {
					return nil, errors.New("transient configure failure")
				}
				if strings.Contains(string(params), `"machine_id":"box"`) {
					seenMachineID.Store(true)
				}
				return map[string]any{"ok": true}, nil
			case "sessions.list":
				listCalls.Add(1)
				return map[string]any{"sessions": []proto.Session{{SessionID: "s1"}}}, nil
			default:
				return map[string]any{"ok": true}, nil
			}
		}
		go func() { _ = p.Serve(context.Background(), nodeSide); nodeSide.Close() }()
		return managerSide, nil
	}

	m := newMachine(d, MachineConfig{ID: "box", Name: "box", Kind: "ssh"})
	m.dialNode = dial
	d.addEntry(m)
	runMachine(t, m)

	eventually(t, 3*time.Second, "manager retried node.configure with machine_id after transient failure", func() bool {
		return cfgCalls.Load() >= 2 && seenMachineID.Load()
	})
	if !d.CurrentConnectionListed("box") {
		t.Fatalf("expected CurrentConnectionListed=true after connect and retry (listCalls=%d)", listCalls.Load())
	}
}

// When initial sessions.list fails transiently on a new node connection, the manager
// retries it automatically and marks CurrentConnectionListed=true once it succeeds.
func TestManagerRetriesInitialSessionsListAfterTransientFailure(t *testing.T) {
	oldWait := initialListRetryWait
	initialListRetryWait = 30 * time.Millisecond
	t.Cleanup(func() { initialListRetryWait = oldWait })

	d := newTestDevices(t)
	var listCalls atomic.Int32
	n := &testNode{
		sessions: []proto.Session{{SessionID: "s-fresh"}},
		sessionsListHook: func() error {
			if listCalls.Add(1) <= 2 {
				return errors.New("transient list failure")
			}
			return nil
		},
	}
	m := newMachine(d, MachineConfig{ID: "box", Name: "box", Kind: "ssh"})
	m.dialNode = n.dial
	d.addEntry(m)
	runMachine(t, m)

	eventually(t, 3*time.Second, "initial sessions.list retried and succeeded", func() bool {
		if !d.CurrentConnectionListed("box") {
			return false
		}
		list, ok := d.Sessions("box")
		return ok && len(list) == 1 && list[0].SessionID == "s-fresh"
	})
	if got := listCalls.Load(); got < 3 {
		t.Fatalf("sessions.list calls = %d, want >= 3", got)
	}
}

// A slow or hung follow-up NodeCalls RPC during connect must time out under
// initialNodeCallWait instead of blocking initial sessions.list indefinitely.
func TestManagerInitialConnectCallTimeoutDoesNotBlockInitialList(t *testing.T) {
	oldCallWait := initialNodeCallWait
	initialNodeCallWait = 50 * time.Millisecond
	t.Cleanup(func() { initialNodeCallWait = oldCallWait })

	d := newTestDevices(t)
	d.opts.NodeCalls = func(context.Context, string) []devicewire.NodeCall {
		return []devicewire.NodeCall{{Method: "hung.connect.call"}}
	}
	hungDone := make(chan struct{})
	dial := func(context.Context) (net.Conn, error) {
		managerSide, nodeSide := net.Pipe()
		p := rpc.New("n", nodeSide)
		p.OnRequest = func(ctx context.Context, method string, _ json.RawMessage) (any, error) {
			switch method {
			case "node.info":
				return proto.NodeInfo{Hostname: "box", OS: "linux", Arch: "amd64", Home: "/home/me", Version: "test"}, nil
			case "hung.connect.call":
				select {
				case <-ctx.Done():
				case <-time.After(2 * time.Second):
				}
				select {
				case <-hungDone:
				default:
					close(hungDone)
				}
				return nil, context.DeadlineExceeded
			case "sessions.list":
				return map[string]any{"sessions": []proto.Session{{SessionID: "s-after-timeout"}}}, nil
			default:
				return map[string]any{"ok": true}, nil
			}
		}
		go func() { _ = p.Serve(context.Background(), nodeSide); nodeSide.Close() }()
		return managerSide, nil
	}

	m := newMachine(d, MachineConfig{ID: "box", Name: "box", Kind: "ssh"})
	m.dialNode = dial
	d.addEntry(m)
	runMachine(t, m)

	eventually(t, 2*time.Second, "sessions.list completed after connect call timed out", func() bool {
		if !d.CurrentConnectionListed("box") {
			return false
		}
		list, ok := d.Sessions("box")
		return ok && len(list) == 1 && list[0].SessionID == "s-after-timeout"
	})
}
