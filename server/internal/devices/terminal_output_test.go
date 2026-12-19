package devices

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func terminalOutputPeers(t *testing.T, ctx context.Context, handle rpc.Handler) *rpc.Peer {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() {
		_ = a.Close()
		_ = b.Close()
	})
	client, server := rpc.New("c", a), rpc.New("s", b)
	server.OnRequest = handle
	go func() { _ = client.Serve(ctx, a) }()
	go func() { _ = server.Serve(ctx, b) }()
	return client
}

func TestTerminalOutputPinsManagerDispatchAndRevokesOnBusLoss(t *testing.T) {
	d := newTestDevices(t)
	d.opts.MachineAliases = map[string]string{"alias": "box"}
	m := newMachine(d, MachineConfig{ID: "box"})
	d.addEntry(m)
	grant := devicewire.TerminalOutputGrant{
		MachineID: "box", SessionID: "s", WatchID: "w", Nonce: "synthetic-nonce", Proof: "synthetic-proof",
	}
	revoked := make(chan devicewire.TerminalOutputLeaseUpdate, 1)
	received := make(chan devicewire.TerminalOutputGrant, 1)
	m.peer = terminalOutputPeers(t, t.Context(), func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case devicewire.MethodTerminalOutputGrant:
			var p devicewire.TerminalOutputGrant
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			received <- p
		case devicewire.MethodTerminalOutputUpdate:
			var p devicewire.TerminalOutputLeaseUpdate
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			revoked <- p
		default:
			return nil, errors.New("unexpected node method")
		}
		return devicewire.TerminalOutputGranted{Admitted: true}, nil
	})
	m.online, m.connectedAt = true, time.Unix(100, 0).UTC()
	busCtx, stopBus := context.WithCancel(t.Context())
	defer stopBus()
	hub := terminalOutputPeers(t, busCtx, func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		out, handled, err := d.Request(ctx, method, raw)
		if !handled {
			return nil, &rpc.Error{Code: bus.CodeUnknownMethod}
		}
		return out, err
	})
	callCtx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := devicewire.TerminalOutputCall{ConnectedAt: m.connectedAt, Grant: &grant}
	assertRefused := func(p devicewire.TerminalOutputCall, code string) {
		t.Helper()
		_, err := buswire.Call(callCtx, hub, devicewire.TerminalOutputMethod, p)
		var refusal *rpc.Error
		if !errors.As(err, &refusal) || refusal.Code != code {
			t.Fatalf("terminal output error = %v, want %q", err, code)
		}
		select {
		case got := <-received:
			t.Fatalf("refused operation reached Node: %+v", got)
		default:
		}
	}
	alias := grant
	alias.MachineID = "alias"
	assertRefused(devicewire.TerminalOutputCall{ConnectedAt: m.connectedAt, Grant: &alias}, devicewire.CodeNoDevice)
	assertRefused(devicewire.TerminalOutputCall{ConnectedAt: time.Unix(99, 0), Grant: &grant}, devicewire.CodeMachineOffline)
	assertRefused(devicewire.TerminalOutputCall{ConnectedAt: m.connectedAt}, bus.CodeInvalidParams)
	m.mu.Lock()
	m.updateHandoff = true
	m.mu.Unlock()
	assertRefused(request, devicewire.CodeMachineOffline)
	m.mu.Lock()
	m.updateHandoff = false
	m.mu.Unlock()

	out, err := buswire.Call(callCtx, hub, devicewire.TerminalOutputMethod, request)
	if err != nil || !out.Admitted {
		t.Fatalf("grant = %+v, %v", out, err)
	}
	select {
	case got := <-received:
		if got != grant {
			t.Fatalf("forwarded grant = %+v, want %+v", got, grant)
		}
	case <-callCtx.Done():
		t.Fatal("grant did not reach Node")
	}
	stopBus()
	select {
	case got := <-revoked:
		want := devicewire.TerminalOutputLeaseUpdate{
			MachineID: grant.MachineID, SessionID: grant.SessionID, WatchID: grant.WatchID, Nonce: grant.Nonce, Proof: grant.Proof, Revoke: true,
		}
		if got != want {
			t.Fatalf("revocation = %+v, want %+v", got, want)
		}
	case <-callCtx.Done():
		t.Fatal("bus loss did not revoke on the captured Node peer")
	}
}

func TestTerminalOutputIsReservedFromGenericManagerCalls(t *testing.T) {
	d := newTestDevices(t)
	for _, method := range []string{devicewire.MethodTerminalOutputGrant, devicewire.MethodTerminalOutputUpdate} {
		if _, err := d.Call(t.Context(), devicewire.NodeCall{MachineID: "box", Method: method}); !errors.Is(err, errReservedTerminalOutput) {
			t.Errorf("devices.call %s = %v, want a reserved method refusal", method, err)
		}
		if _, err := d.CallNode(t.Context(), "box", method, nil); !errors.Is(err, errReservedTerminalOutput) {
			t.Errorf("local CallNode %s = %v, want a reserved method refusal", method, err)
		}
	}
}

func TestTerminalOutputRejectsReplyFromReplacedNode(t *testing.T) {
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "box"})
	d.addEntry(m)
	first := time.Unix(100, 0).UTC()
	m.online, m.connectedAt = true, first
	reached, reply, revoked := make(chan struct{}), make(chan struct{}), make(chan struct{})
	m.peer = terminalOutputPeers(t, t.Context(), func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case devicewire.MethodTerminalOutputGrant:
			close(reached)
			select {
			case <-reply:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case devicewire.MethodTerminalOutputUpdate:
			var p devicewire.TerminalOutputLeaseUpdate
			if err := json.Unmarshal(raw, &p); err != nil || !p.Revoke {
				return nil, errors.New("expected revocation on the old Node")
			}
			close(revoked)
		default:
			return nil, errors.New("unexpected node method")
		}
		return devicewire.TerminalOutputGranted{Admitted: true}, nil
	})
	next := terminalOutputPeers(t, t.Context(), func(context.Context, string, json.RawMessage) (any, error) {
		t.Error("terminal output unexpectedly followed a replacement Node")
		return nil, errors.New("unexpected node method")
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := d.terminalOutput(ctx, devicewire.TerminalOutputCall{
			ConnectedAt: first, Grant: &devicewire.TerminalOutputGrant{MachineID: "box", SessionID: "s"},
		})
		result <- err
	}()
	select {
	case <-reached:
	case <-ctx.Done():
		t.Fatal("grant did not reach the old Node")
	}
	m.mu.Lock()
	m.peer, m.connectedAt = next, first.Add(time.Second)
	m.mu.Unlock()
	close(reply)
	select {
	case err := <-result:
		var refusal *rpc.Error
		if !errors.As(err, &refusal) || refusal.Code != devicewire.CodeNodeClosed {
			t.Fatalf("old Node reply error = %v, want %s", err, devicewire.CodeNodeClosed)
		}
	case <-ctx.Done():
		t.Fatal("terminal output call did not return")
	}
	select {
	case <-revoked:
	case <-ctx.Done():
		t.Fatal("stale grant was not revoked on the old Node")
	}
}
