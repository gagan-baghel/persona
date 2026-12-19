package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"net"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/netshape"
	"github.com/nwverse/persona/server/internal/rpc"
)

func startBusLaneManager(t *testing.T, h *Hub, uplink netshape.Config, lanes bool, answer rpc.Handler) (*bus.Client, json.RawMessage) {
	t.Helper()
	const id = "lane-manager"
	h.bus.idents = &memIdents{}
	mux := http.NewServeMux()
	h.busRoutes(mux)
	l := bubbleServer(t, false, mux)
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		near, far := netshape.Pipe(uplink, netshape.Config{})
		select {
		case l.conns <- loopbackConn{far}:
			t.Cleanup(func() { _ = near.Close() })
			return near, nil
		case <-ctx.Done():
			_ = near.Close()
			return nil, ctx.Err()
		}
	}}
	params := map[string]any{"id": id, "capabilities": []string{assistantwire.CapabilityConfigOwn}}
	if lanes {
		params["capabilities"] = []string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityBusLanes}
	}
	var hello json.RawMessage
	client := &bus.Client{Hub: "http://hub.invalid", Token: busToken(t, h, id, id),
		HTTPClient: &http.Client{Transport: tr}, HelloMethod: assistantwire.MethodHello, ManagerLanes: lanes,
		HelloParams: func() any { return params },
		OnHello:     func(raw json.RawMessage) error { hello = raw; return nil },
		OnRequest:   answer,
		// A disconnect must fail the current test, even if the client could reconnect.
		Backoff: 2 * time.Minute, MaxBackoff: 2 * time.Minute}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = client.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
		h.wsHandlers.Wait()
		// Let devicesGone finish its disconnect grace period on the bubble's clock.
		synctest.Sleep(time.Second)
		synctest.Wait()
	})
	wait, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	if err := client.Wait(wait); err != nil {
		t.Fatal(err)
	}
	return client, hello
}

func TestBusLanesLegacyManager(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		client, hello := startBusLaneManager(t, h, netshape.Config{}, false, echoService)
		if bytes.Contains(hello, []byte(`"bus_lanes"`)) || client.Peer().Framed() || h.busConnOf("lane-manager").peer.Framed() {
			t.Fatalf("legacy manager got lanes: %s", hello)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		var refusal *rpc.Error
		if err := client.Call(ctx, "rpc.lanes", map[string][]int{"versions": {1}}, nil); !errors.As(err, &refusal) || refusal.Code != rpc.CodeLanesRefused {
			t.Fatalf("upgrade without a capability returned %v", err)
		}
		if err := client.Call(ctx, bus.MethodPing, nil, nil); err != nil {
			t.Fatalf("legacy ping: %v", err)
		}
		var echo struct{ Got string }
		if err := h.callBus(ctx, "lane-manager", "echo", "legacy", &echo); err != nil || echo.Got != "legacy" {
			t.Fatalf("legacy manager echo: %+v, %v", echo, err)
		}
	})
}

func TestBusLanesLargeHTTPReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestHub(t)
		// Deep buffering distinguishes credit from priority scheduling alone. Random bytes keep
		// WebSocket compression from shortening the reply below a keepalive interval.
		body := make([]byte, 2<<20)
		_, _ = rand.New(rand.NewSource(23325)).Read(body)
		uplink := netshape.Config{Rate: 50 << 10, Delay: 50 * time.Millisecond, Queue: 512 << 10}
		client, hello := startBusLaneManager(t, h, uplink, true, func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return struct{}{}, nil
			}
			var req assistantwire.HTTPRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			if req.Path == "/large" {
				return assistantwire.HTTPResponse{Status: http.StatusOK, Body: body}, nil
			}
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte("small")}, nil
		})
		synctest.Wait()
		var choice assistantwire.BusLanesHello
		conn, manager := h.busConnOf("lane-manager"), client.Peer()
		if err := json.Unmarshal(hello, &choice); err != nil || !choice.BusLanes || !manager.Framed() || !conn.peer.Framed() {
			t.Fatalf("lanes handshake: choice=%+v err=%v, manager=%t hub=%t", choice, err, manager.Framed(), conn.peer.Framed())
		}

		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		large := make(chan error, 1)
		var reply assistantwire.HTTPResponse
		go func() {
			large <- h.callHTTP(ctx, "lane-manager", assistantwire.HTTPRequest{Method: http.MethodGet, Path: "/large"}, &reply)
		}()
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		// Wait until the reply is well under way, so an uncredited writer would have filled the uplink queue.
		for manager.LaneStats().Lanes[rpc.LaneInteractive].SentFrames < 16 {
			select {
			case err := <-large:
				t.Fatalf("large reply ended before the control probe: %v", err)
			case <-tick.C:
			case <-ctx.Done():
				t.Fatal("large reply did not start")
			}
		}
		probe, stop := context.WithTimeout(ctx, 4*time.Second)
		defer stop()
		if err := conn.Call(probe, bus.MethodPing, nil, nil); err != nil {
			t.Fatalf("pong during large reply: %v", err)
		}
		var small assistantwire.HTTPResponse
		if err := h.callHTTP(probe, "lane-manager", assistantwire.HTTPRequest{Method: http.MethodGet, Path: "/small"}, &small); err != nil ||
			small.Status != http.StatusOK || string(small.Body) != "small" {
			t.Fatalf("small HTTP reply: %+v, %v", small, err)
		}
		select {
		case err := <-large:
			t.Fatalf("large reply ended before the small one: %v", err)
		default:
		}
		// At least one scheduled RPC heartbeat from each end must also cross the same connection.
		managerControl := manager.LaneStats().Lanes[rpc.LaneControl].SentFrames
		hubControl := conn.peer.LaneStats().Lanes[rpc.LaneControl].SentFrames
		if err := <-large; err != nil || reply.Status != http.StatusOK || !bytes.Equal(reply.Body, body) {
			t.Fatalf("large HTTP reply: status=%d bytes=%d err=%v", reply.Status, len(reply.Body), err)
		}
		if client.Peer() != manager || h.busConnOf("lane-manager") != conn ||
			manager.LaneStats().Lanes[rpc.LaneControl].SentFrames < managerControl+2 ||
			conn.peer.LaneStats().Lanes[rpc.LaneControl].SentFrames < hubControl+2 {
			t.Fatal("scheduled RPC heartbeats did not cross the original connection")
		}
	})
}
