package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/streams"
)

type netSyncLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *netSyncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *netSyncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

type netStreamCloseEvent struct {
	ID    string `json:"id"`
	Err   string `json:"error,omitempty"`
	Abort bool   `json:"abort,omitempty"`
}

// netTunnelRig wires a Node to a fake manager rpc.Peer + streams.Mux and serves node.sock on a short temp Unix socket.
type netTunnelRig struct {
	t           *testing.T
	n           *Node
	dir         string
	sockPath    string
	logs        *netSyncLog
	managerPeer *rpc.Peer
	managerMux  *streams.Mux

	exposedEvents chan nodeproto.NetExposed
	closeEvents   chan netStreamCloseEvent

	mu     sync.Mutex
	answer func(ctx context.Context, method string, params json.RawMessage) (any, error)
}

func newNetTunnelRig(t *testing.T, managerAnnouncesNetTunnel bool) *netTunnelRig {
	t.Helper()
	n, home := testNode(t)
	dir := filepath.Join(home, ".persona")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sockDir, err := os.MkdirTemp("", "ns")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "s")

	logs := &netSyncLog{}
	n.dir = dir
	n.logger = log.New(logs, "", 0)
	n.runtimes = newRuntimeRegistry()
	n.codices = newCodexRegistry()
	n.hosts = herdrHosts(&herdr.Client{Bin: filepath.Join(dir, "no-herdr")})

	ctx, cancel := context.WithCancel(context.Background())
	n2mR, n2mW := io.Pipe()
	m2nR, m2nW := io.Pipe()

	n.peer = rpc.New("n", n2mW)
	n.peer.OnRequest = n.handle
	n.streams = streams.New(n.peer.Notify)
	n.peer.OnEvent = func(event string, params json.RawMessage) {
		n.streams.Event(event, params)
	}

	rig := &netTunnelRig{
		t:             t,
		n:             n,
		dir:           dir,
		sockPath:      sockPath,
		logs:          logs,
		managerPeer:   rpc.New("m", m2nW),
		exposedEvents: make(chan nodeproto.NetExposed, 16),
		closeEvents:   make(chan netStreamCloseEvent, 16),
	}
	rig.managerMux = streams.New(rig.managerPeer.Notify)
	rig.managerPeer.OnEvent = func(event string, params json.RawMessage) {
		switch event {
		case nodeproto.MethodNetExposed:
			var e nodeproto.NetExposed
			if json.Unmarshal(params, &e) == nil {
				rig.exposedEvents <- e
			}
			return
		case streams.EventClose:
			var ce netStreamCloseEvent
			if json.Unmarshal(params, &ce) == nil {
				select {
				case rig.closeEvents <- ce:
				default:
				}
			}
		}
		rig.managerMux.Event(event, params)
	}
	rig.managerPeer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		rig.mu.Lock()
		fn := rig.answer
		rig.mu.Unlock()
		if fn != nil {
			return fn(ctx, method, params)
		}
		return nil, fmt.Errorf("unexpected manager call %s", method)
	}

	go func() { _ = n.peer.Serve(ctx, m2nR) }()
	go func() { _ = rig.managerPeer.Serve(ctx, n2mR) }()

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go n.serveSock(ctx, c)
		}
	}()

	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		n.streams.CloseAll()
		rig.managerMux.CloseAll()
		_ = n2mW.Close()
		_ = m2nW.Close()
	})

	var q nodeproto.NodeInfoQuery
	if managerAnnouncesNetTunnel {
		q.ManagerFeatures = []string{nodeproto.NetTunnel}
	}
	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	defer callCancel()
	if err := rig.managerPeer.Call(callCtx, "node.info", q, nil); err != nil {
		t.Fatalf("node.info handshake: %v", err)
	}
	return rig
}

func (r *netTunnelRig) setAnswer(fn func(ctx context.Context, method string, params json.RawMessage) (any, error)) {
	r.mu.Lock()
	r.answer = fn
	r.mu.Unlock()
}

func (r *netTunnelRig) saveExpose(ports ...int) {
	r.t.Helper()
	if err := netdiag.SaveNetExpose(netdiag.NetExposePath(r.dir), ports); err != nil {
		r.t.Fatal(err)
	}
}

func (r *netTunnelRig) sockCall(req nodeproto.NetSockRequest) nodeproto.NetSockReply {
	r.t.Helper()
	c, err := net.DialTimeout("unix", r.sockPath, 2*time.Second)
	if err != nil {
		r.t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	b, err := json.Marshal(req)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := c.Write(append(b, '\n')); err != nil {
		r.t.Fatal(err)
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		r.t.Fatalf("read reply: %v", err)
	}
	var rep nodeproto.NetSockReply
	if err := json.Unmarshal(line, &rep); err != nil {
		r.t.Fatalf("decode reply %q: %v", line, err)
	}
	return rep
}

func netTCPPair(t *testing.T) (*net.TCPConn, *net.TCPConn) {
	t.Helper()
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = ln.SetDeadline(time.Now().Add(5 * time.Second))
	outer, err := net.DialTCP("tcp", nil, ln.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = outer.Close() })
	inner, err := ln.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inner.Close() })
	for _, c := range []*net.TCPConn{outer, inner} {
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	}
	return outer, inner
}

func TestNetTunnelCapabilityAnnouncedAndNegotiated(t *testing.T) {
	if !slices.Contains(nodeproto.Announced, nodeproto.NetTunnel) {
		t.Fatalf("nodeproto.Announced missing %q", nodeproto.NetTunnel)
	}

	rig := newNetTunnelRig(t, true)
	if !rig.n.managerNetTunnel.Load() {
		t.Fatal("managerNetTunnel = false after manager announced net_tunnel_v1")
	}
	var info struct {
		Capabilities []string `json:"capabilities"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rig.managerPeer.Call(ctx, "node.info", nodeproto.NodeInfoQuery{}, &info); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(info.Capabilities, nodeproto.NetTunnel) {
		t.Fatalf("node.info capabilities missing %q: %v", nodeproto.NetTunnel, info.Capabilities)
	}

	oldRig := newNetTunnelRig(t, false)
	if oldRig.n.managerNetTunnel.Load() {
		t.Fatal("managerNetTunnel = true when manager did not announce net_tunnel_v1")
	}
}

func TestNetAcceptRefusals(t *testing.T) {
	rig := newNetTunnelRig(t, true)

	assertRefused := func(t *testing.T, params any, wantCode nodeproto.NetCode, wantMsgSubstr string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, params, nil)
		if err == nil {
			t.Fatalf("net.accept succeeded, want %q", wantCode)
		}
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) {
			t.Fatalf("error %T (%v), want *rpc.Error", err, err)
		}
		if nodeproto.NetCode(rpcErr.Code) != wantCode {
			t.Fatalf("code = %q (message %q), want %q", rpcErr.Code, rpcErr.Message, wantCode)
		}
		if wantMsgSubstr != "" && !strings.Contains(rpcErr.Message, wantMsgSubstr) {
			t.Fatalf("message = %q, want substring %q", rpcErr.Message, wantMsgSubstr)
		}
	}

	t.Run("missing expose file", func(t *testing.T) {
		assertRefused(t, nodeproto.NetAccept{
			ID:            nodeproto.NetTargetPrefix + "tok-1",
			Port:          22,
			From:          "laptop",
			Tunnel:        "tun-missing",
			StreamVersion: nodeproto.NetStreamVersion,
		}, nodeproto.NetCodeNotExposed, "")
	})

	t.Run("port not listed", func(t *testing.T) {
		rig.saveExpose(22)
		assertRefused(t, nodeproto.NetAccept{
			ID:            nodeproto.NetTargetPrefix + "tok-2",
			Port:          8080,
			From:          "laptop",
			Tunnel:        "tun-unlisted",
			StreamVersion: nodeproto.NetStreamVersion,
		}, nodeproto.NetCodeNotExposed, "")
	})

	t.Run("unreadable expose file", func(t *testing.T) {
		path := netdiag.NetExposePath(rig.dir)
		for _, body := range []string{`not json`, `{"ports":[22,"bad"]}`, `{"ports":[0]}`} {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			assertRefused(t, nodeproto.NetAccept{
				ID:            nodeproto.NetTargetPrefix + "tok-badfile",
				Port:          22,
				From:          "laptop",
				Tunnel:        "tun-badfile",
				StreamVersion: nodeproto.NetStreamVersion,
			}, nodeproto.NetCodeNotExposed, "")
		}
		// A directory at the expose path is unreadable on every OS and privilege level.
		_ = os.Remove(path)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		assertRefused(t, nodeproto.NetAccept{
			ID:            nodeproto.NetTargetPrefix + "tok-dir",
			Port:          22,
			From:          "laptop",
			Tunnel:        "tun-dir",
			StreamVersion: nodeproto.NetStreamVersion,
		}, nodeproto.NetCodeNotExposed, "")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			rig.saveExpose(22)
			if err := os.Chmod(path, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
			assertRefused(t, nodeproto.NetAccept{
				ID:            nodeproto.NetTargetPrefix + "tok-chmod",
				Port:          22,
				From:          "laptop",
				Tunnel:        "tun-chmod",
				StreamVersion: nodeproto.NetStreamVersion,
			}, nodeproto.NetCodeNotExposed, "")
			_ = os.Chmod(path, 0o600)
		}
	})

	t.Run("bad id, port, version or payload", func(t *testing.T) {
		rig.saveExpose(22)
		for _, tc := range []struct {
			name   string
			params any
		}{
			{"empty id", nodeproto.NetAccept{ID: "", Port: 22, From: "box", Tunnel: "t-bad1", StreamVersion: 1}},
			{"wrong prefix", nodeproto.NetAccept{ID: "port-1", Port: 22, From: "box", Tunnel: "t-bad2", StreamVersion: 1}},
			{"initiator prefix", nodeproto.NetAccept{ID: nodeproto.NetInitiatorPrefix + "abc-1", Port: 22, From: "box", Tunnel: "t-bad3", StreamVersion: 1}},
			{"bare target prefix", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix, Port: 22, From: "box", Tunnel: "t-bad4", StreamVersion: 1}},
			{"port 0", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix + "tok-p0", Port: 0, From: "box", Tunnel: "t-bad5", StreamVersion: 1}},
			{"port negative", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix + "tok-pn", Port: -1, From: "box", Tunnel: "t-bad6", StreamVersion: 1}},
			{"port too high", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix + "tok-ph", Port: 65536, From: "box", Tunnel: "t-bad7", StreamVersion: 1}},
			{"version 0", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix + "tok-v0", Port: 22, From: "box", Tunnel: "t-bad8", StreamVersion: 0}},
			{"version 2", nodeproto.NetAccept{ID: nodeproto.NetTargetPrefix + "tok-v2", Port: 22, From: "box", Tunnel: "t-bad9", StreamVersion: 2}},
			{"bad json field type", map[string]any{"id": nodeproto.NetTargetPrefix + "tok-j", "port": "twenty-two", "stream_version": 1}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				assertRefused(t, tc.params, nodeproto.NetCodeBadRequest, "")
			})
		}
	})

	t.Run("closed loopback port", func(t *testing.T) {
		// Reserve an unused loopback port, then close it so nothing listens there.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		closedPort := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()

		rig.saveExpose(closedPort)
		wantMsg := fmt.Sprintf("nothing listens on 127.0.0.1:%d or [::1]:%d", closedPort, closedPort)
		assertRefused(t, nodeproto.NetAccept{
			ID:            nodeproto.NetTargetPrefix + "tok-closed",
			Port:          closedPort,
			From:          "laptop",
			Tunnel:        "tun-closed",
			StreamVersion: nodeproto.NetStreamVersion,
		}, nodeproto.NetCodePortClosed, wantMsg)
	})

	logged := rig.logs.String()
	for _, want := range []string{`from="laptop"`, `tunnel="tun-unlisted"`, `tunnel="tun-closed"`, `code=net_not_exposed`, `code=net_port_closed`} {
		if !strings.Contains(logged, want) {
			t.Errorf("log output missing %q:\n%s", want, logged)
		}
	}
}

func TestNetAcceptLoopbackOnlyDialer(t *testing.T) {
	rig := newNetTunnelRig(t, true)
	const port = 18080
	rig.saveExpose(port)

	var mu sync.Mutex
	var dialed []string
	swap(t, &netLoopbackDial, func(_ context.Context, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, addr)
		mu.Unlock()
		return nil, errors.New("connection refused")
	})

	// Carry extra host/addr fields that a malicious or confused caller might include: they must be ignored.
	raw := map[string]any{
		"id":             nodeproto.NetTargetPrefix + "tok-host",
		"port":           port,
		"from":           "laptop",
		"tunnel":         "tun-host",
		"stream_version": nodeproto.NetStreamVersion,
		"host":           "198.51.100.10",
		"addr":           "203.0.113.5:18080",
		"address":        "example.com:18080",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, raw, nil)
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || nodeproto.NetCode(rpcErr.Code) != nodeproto.NetCodePortClosed {
		t.Fatalf("got err %v, want net_port_closed", err)
	}
	mu.Lock()
	got := slices.Clone(dialed)
	mu.Unlock()
	want := []string{"127.0.0.1:18080", "[::1]:18080"}
	if !slices.Equal(got, want) {
		t.Fatalf("dialed addresses = %v, want %v", got, want)
	}

	// Verify IPv6 fallback succeeds when 127.0.0.1 fails and [::1] answers.
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		if c, err := ln.Accept(); err == nil {
			accepted <- c
		}
	}()
	mu.Lock()
	dialed = nil
	mu.Unlock()
	swap(t, &netLoopbackDial, func(ctx context.Context, addr string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, addr)
		mu.Unlock()
		if addr == "127.0.0.1:18080" {
			return nil, errors.New("ipv4 refused")
		}
		if addr != "[::1]:18080" {
			t.Errorf("unexpected non-loopback address %q", addr)
			return nil, errors.New("unexpected address")
		}
		var d net.Dialer
		return d.DialContext(ctx, "tcp", ln.Addr().String())
	})

	id := nodeproto.NetTargetPrefix + "tok-v6"
	if err := rig.managerMux.Open(id); err != nil {
		t.Fatal(err)
	}
	raw["id"] = id
	var reply nodeproto.NetAcceptReply
	if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, raw, &reply); err != nil {
		t.Fatalf("ipv6 fallback net.accept: %v", err)
	}
	if reply.StreamVersion != nodeproto.NetStreamVersion {
		t.Fatalf("stream_version = %d, want %d", reply.StreamVersion, nodeproto.NetStreamVersion)
	}
	mu.Lock()
	got = slices.Clone(dialed)
	mu.Unlock()
	if !slices.Equal(got, want) {
		t.Fatalf("fallback dialed addresses = %v, want %v", got, want)
	}
	rig.managerMux.Abort(id, context.Canceled)
	select {
	case c := <-accepted:
		_ = c.Close()
	case <-time.After(2 * time.Second):
		t.Fatal("fallback listener never saw connection")
	}
	waitFor(t, "accepted stream untracked after abort", func() bool {
		return rig.n.netTunnels.acceptedCount() == 0 && rig.n.streams.Len() == 0
	})
}

func TestNetAcceptHalfCloseStreamAndExposeAbort(t *testing.T) {
	t.Run("bidirectional half-close against local TCP listener", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		port := ln.Addr().(*net.TCPAddr).Port
		rig.saveExpose(port)

		serverConnCh := make(chan *net.TCPConn, 1)
		go func() {
			if c, err := ln.AcceptTCP(); err == nil {
				serverConnCh <- c
			}
		}()

		const id = nodeproto.NetTargetPrefix + "tok-hc1"
		if err := rig.managerMux.Open(id); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var reply nodeproto.NetAcceptReply
		if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, nodeproto.NetAccept{
			ID:            id,
			Port:          port,
			From:          "laptop",
			Tunnel:        "tun-hc1",
			StreamVersion: nodeproto.NetStreamVersion,
		}, &reply); err != nil {
			t.Fatalf("net.accept: %v", err)
		}
		if reply.StreamVersion != nodeproto.NetStreamVersion {
			t.Fatalf("stream_version = %d, want %d", reply.StreamVersion, nodeproto.NetStreamVersion)
		}
		if rig.n.netTunnels.acceptedCount() != 1 {
			t.Fatalf("acceptedCount = %d, want 1", rig.n.netTunnels.acceptedCount())
		}

		var serverConn *net.TCPConn
		select {
		case serverConn = <-serverConnCh:
		case <-time.After(5 * time.Second):
			t.Fatal("local listener did not accept target connection")
		}
		defer serverConn.Close()
		_ = serverConn.SetDeadline(time.Now().Add(5 * time.Second))

		client, bridge := netTCPPair(t)
		rig.managerMux.StartHalfClose(id, bridge, false)

		// Direction 1: client writes request and half-closes; target reads through EOF.
		wantReq := "request-before-half-close"
		if _, err := io.WriteString(client, wantReq); err != nil {
			t.Fatal(err)
		}
		if err := client.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		gotReq, err := io.ReadAll(serverConn)
		if err != nil || string(gotReq) != wantReq {
			t.Fatalf("server read = %q, %v; want %q", gotReq, err, wantReq)
		}
		if rig.n.streams.Len() != 1 || rig.managerMux.Len() != 1 {
			t.Fatalf("one-way EOF closed the stream early: node=%d manager=%d", rig.n.streams.Len(), rig.managerMux.Len())
		}

		// Direction 2: target writes response AFTER seeing EOF, then half-closes; target reports full stream.close.
		wantResp := "response-after-half-close"
		if _, err := io.WriteString(serverConn, wantResp); err != nil {
			t.Fatal(err)
		}
		if err := serverConn.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		gotResp, err := io.ReadAll(client)
		if err != nil || string(gotResp) != wantResp {
			t.Fatalf("client read = %q, %v; want %q", gotResp, err, wantResp)
		}

		select {
		case ce := <-rig.closeEvents:
			if ce.ID != id || ce.Abort {
				t.Fatalf("stream.close event = %+v, want non-abort close for %q", ce, id)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("target did not report full stream.close after both directions reached EOF")
		}

		waitFor(t, "both muxes and accepted tracker clean up", func() bool {
			return rig.n.streams.Len() == 0 && rig.managerMux.Len() == 0 && rig.n.netTunnels.acceptedCount() == 0
		})
		if logged := rig.logs.String(); !strings.Contains(logged, `accepted from="laptop"`) || !strings.Contains(logged, `tunnel="tun-hc1"`) {
			t.Errorf("accept log missing expected fields:\n%s", logged)
		}
	})

	t.Run("net.expose removing a port aborts that port's stream and sends net.exposed", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		lnA, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer lnA.Close()
		lnB, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer lnB.Close()
		portA := lnA.Addr().(*net.TCPAddr).Port
		portB := lnB.Addr().(*net.TCPAddr).Port
		rig.saveExpose(portA, portB)

		// Manager fetches initial exposed list.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var initial nodeproto.NetExposed
		if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetExposed, struct{}{}, &initial); err != nil {
			t.Fatalf("net.exposed RPC: %v", err)
		}
		wantInitial := []int{portA, portB}
		slices.Sort(wantInitial)
		if !slices.Equal(initial.Ports, wantInitial) {
			t.Fatalf("initial exposed = %v, want %v", initial.Ports, wantInitial)
		}

		acceptOne := func(ln *net.TCPListener) chan *net.TCPConn {
			ch := make(chan *net.TCPConn, 1)
			go func() {
				if c, err := ln.AcceptTCP(); err == nil {
					ch <- c
				}
			}()
			return ch
		}
		srvACh := acceptOne(lnA)
		srvBCh := acceptOne(lnB)

		const idA = nodeproto.NetTargetPrefix + "tok-a"
		const idB = nodeproto.NetTargetPrefix + "tok-b"
		for _, tc := range []struct {
			id   nodeproto.NetStreamID
			port int
		}{
			{idA, portA},
			{idB, portB},
		} {
			if err := rig.managerMux.Open(string(tc.id)); err != nil {
				t.Fatal(err)
			}
			if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, nodeproto.NetAccept{
				ID:            tc.id,
				Port:          tc.port,
				From:          "laptop",
				Tunnel:        nodeproto.NetTunnelID("tun-" + string(tc.id)),
				StreamVersion: nodeproto.NetStreamVersion,
			}, nil); err != nil {
				t.Fatalf("net.accept %s: %v", tc.id, err)
			}
		}

		srvA := <-srvACh
		defer srvA.Close()
		srvB := <-srvBCh
		defer srvB.Close()
		_ = srvA.SetDeadline(time.Now().Add(5 * time.Second))
		_ = srvB.SetDeadline(time.Now().Add(5 * time.Second))

		clientA, bridgeA := netTCPPair(t)
		clientB, bridgeB := netTCPPair(t)
		rig.managerMux.StartHalfClose(idA, bridgeA, false)
		rig.managerMux.StartHalfClose(idB, bridgeB, false)

		// Remove portA, keep portB, then notify resident node over node.sock.
		rig.saveExpose(portB)
		rep := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetExpose})
		if !rep.OK || rep.Exposed == nil || !slices.Equal(rep.Exposed.Ports, []int{portB}) {
			t.Fatalf("net.expose reply = %+v, want OK with [%d]", rep, portB)
		}

		// Manager gets the net.exposed event.
		select {
		case ev := <-rig.exposedEvents:
			if !slices.Equal(ev.Ports, []int{portB}) {
				t.Fatalf("net.exposed event = %v, want [%d]", ev.Ports, portB)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("manager did not receive net.exposed event")
		}

		// Stream A is aborted with net_not_exposed; clientA and srvA both see EOF/close.
		select {
		case ce := <-rig.closeEvents:
			if ce.ID != idA || !ce.Abort || ce.Err != string(nodeproto.NetCodeNotExposed) {
				t.Fatalf("close event = %+v, want abort %s for %s", ce, nodeproto.NetCodeNotExposed, idA)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stream A was not aborted when port was removed")
		}
		if b, err := io.ReadAll(clientA); err != nil || len(b) != 0 {
			t.Fatalf("clientA after abort: %q, %v", b, err)
		}
		if b, err := io.ReadAll(srvA); err != nil || len(b) != 0 {
			t.Fatalf("srvA after abort: %q, %v", b, err)
		}

		// Stream B keeps pumping bytes cleanly.
		if _, err := io.WriteString(clientB, "still-open"); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, len("still-open"))
		if _, err := io.ReadFull(srvB, buf); err != nil || string(buf) != "still-open" {
			t.Fatalf("srvB read = %q, %v; want still-open", buf, err)
		}
		waitFor(t, "only portB stream remains tracked", func() bool {
			return rig.n.netTunnels.acceptedCount() == 1
		})

		// Calling net.expose again with no change sends no duplicate event.
		rep2 := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetExpose})
		if !rep2.OK || rep2.Exposed == nil || !slices.Equal(rep2.Exposed.Ports, []int{portB}) {
			t.Fatalf("second net.expose reply = %+v", rep2)
		}
		select {
		case ev := <-rig.exposedEvents:
			t.Fatalf("unexpected duplicate net.exposed event: %+v", ev)
		default:
		}
	})

	t.Run("net.expose does not send net.exposed event when manager lacks net_tunnel_v1", func(t *testing.T) {
		rig := newNetTunnelRig(t, false)
		rig.saveExpose(22)
		rep := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetExpose})
		if !rep.OK || rep.Exposed == nil || !slices.Equal(rep.Exposed.Ports, []int{22}) {
			t.Fatalf("reply = %+v, want OK with [22]", rep)
		}
		// Round-trip a ping to flush any events that might have been sent ahead of it.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := rig.managerPeer.Call(ctx, "ping", map[string]any{}, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-rig.exposedEvents:
			t.Fatalf("unexpected net.exposed event to outdated manager: %+v", ev)
		default:
		}
	})

	t.Run("net.accept refuses if net.expose removes the port while dialing", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		port := ln.Addr().(*net.TCPAddr).Port
		rig.saveExpose(port)

		accepted := make(chan net.Conn, 1)
		go func() {
			if c, err := ln.Accept(); err == nil {
				accepted <- c
			}
		}()

		swap(t, &netLoopbackDial, func(ctx context.Context, addr string) (net.Conn, error) {
			// Remove the port and run net.expose while net.accept is dialing loopback.
			rig.saveExpose()
			rep := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetExpose})
			if !rep.OK {
				t.Errorf("concurrent net.expose failed: %+v", rep)
			}
			var d net.Dialer
			return d.DialContext(ctx, "tcp", addr)
		})

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err = rig.managerPeer.Call(ctx, nodeproto.MethodNetAccept, nodeproto.NetAccept{
			ID:            nodeproto.NetTargetPrefix + "tok-race",
			Port:          port,
			From:          "laptop",
			Tunnel:        "tun-race",
			StreamVersion: nodeproto.NetStreamVersion,
		}, nil)
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || nodeproto.NetCode(rpcErr.Code) != nodeproto.NetCodeNotExposed {
			t.Fatalf("got err %v, want %q", err, nodeproto.NetCodeNotExposed)
		}
		select {
		case c := <-accepted:
			_ = c.Close()
		case <-time.After(2 * time.Second):
			t.Fatal("listener never accepted dialed connection")
		}
		waitFor(t, "raced stream cleaned up", func() bool {
			return rig.n.netTunnels.acceptedCount() == 0 && rig.n.streams.Len() == 0
		})
	})
}

func TestNetExposedRPCNeverNull(t *testing.T) {
	rig := newNetTunnelRig(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Missing file -> {"ports":[]} (not null).
	var raw json.RawMessage
	if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetExposed, struct{}{}, &raw); err != nil {
		t.Fatalf("net.exposed missing file: %v", err)
	}
	if string(raw) != `{"ports":[]}` {
		t.Fatalf("missing file raw JSON = %s, want {\"ports\":[]}", raw)
	}

	// Unreadable/corrupt file -> {"ports":[]} (not null).
	if err := os.WriteFile(netdiag.NetExposePath(rig.dir), []byte("bad json"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw = nil
	if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetExposed, struct{}{}, &raw); err != nil {
		t.Fatalf("net.exposed corrupt file: %v", err)
	}
	if string(raw) != `{"ports":[]}` {
		t.Fatalf("corrupt file raw JSON = %s, want {\"ports\":[]}", raw)
	}

	// Valid file -> ascending ports.
	rig.saveExpose(8080, 22)
	var out nodeproto.NetExposed
	if err := rig.managerPeer.Call(ctx, nodeproto.MethodNetExposed, struct{}{}, &out); err != nil {
		t.Fatalf("net.exposed valid file: %v", err)
	}
	if !slices.Equal(out.Ports, []int{22, 8080}) {
		t.Fatalf("ports = %v, want [22 8080]", out.Ports)
	}
}

func TestNetSockDialPath(t *testing.T) {
	t.Run("manager refusal code and message passed through unchanged", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		const wantMsg = "lab is waiting to be confirmed and cannot open tunnels"
		rig.setAnswer(func(_ context.Context, method string, params json.RawMessage) (any, error) {
			if method != nodeproto.MethodNetDial {
				return nil, fmt.Errorf("unexpected method %s", method)
			}
			return nil, &rpc.Error{Code: string(nodeproto.NetCodePending), Message: wantMsg}
		})

		rep := rig.sockCall(nodeproto.NetSockRequest{
			Kind:    nodeproto.SockNetDial,
			Machine: "box",
			Port:    22,
			Via:     nodeproto.NetViaSSHProxy,
		})
		if rep.OK || rep.Error == nil {
			t.Fatalf("reply = %+v, want refusal", rep)
		}
		if rep.Error.Code != nodeproto.NetCodePending || rep.Error.Message != wantMsg {
			t.Fatalf("error = %+v, want code=%q message=%q", rep.Error, nodeproto.NetCodePending, wantMsg)
		}
		waitFor(t, "aborted initiator stream removed", func() bool { return rig.n.streams.Len() == 0 })
	})

	t.Run("refused when manager lacks net_tunnel_v1", func(t *testing.T) {
		rig := newNetTunnelRig(t, false)
		called := false
		rig.setAnswer(func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			called = true
			return nil, errors.New("should not be called")
		})
		rep := rig.sockCall(nodeproto.NetSockRequest{
			Kind:    nodeproto.SockNetDial,
			Machine: "box",
			Port:    22,
			Via:     nodeproto.NetViaForward,
		})
		if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodeOutdated {
			t.Fatalf("reply = %+v, want %q", rep, nodeproto.NetCodeOutdated)
		}
		if called {
			t.Fatal("manager was called despite lacking net_tunnel_v1")
		}
	})

	t.Run("refused when bytes arrive before reply", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		called := false
		rig.setAnswer(func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			called = true
			return nodeproto.NetDialReply{Tunnel: "t1", StreamVersion: 1}, nil
		})

		c, err := net.DialTimeout("unix", rig.sockPath, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		reqBytes, _ := json.Marshal(nodeproto.NetSockRequest{
			Kind:    nodeproto.SockNetDial,
			Machine: "box",
			Port:    22,
			Via:     nodeproto.NetViaSOCKS,
		})
		// Send tunnel bytes in the same write, before reading the reply line.
		if _, err := c.Write(append(append(reqBytes, '\n'), []byte("early-bytes")...)); err != nil {
			t.Fatal(err)
		}
		line, err := bufio.NewReader(c).ReadBytes('\n')
		if err != nil {
			t.Fatalf("read reply: %v", err)
		}
		var rep nodeproto.NetSockReply
		if err := json.Unmarshal(line, &rep); err != nil {
			t.Fatalf("decode reply %q: %v", line, err)
		}
		if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodeBadRequest {
			t.Fatalf("reply = %+v, want %q", rep, nodeproto.NetCodeBadRequest)
		}
		if called {
			t.Fatal("manager net.dial was called even though bytes arrived before reply")
		}
	})

	t.Run("refused on bad machine, port or via", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		called := false
		rig.setAnswer(func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
			called = true
			return nil, errors.New("should not be called")
		})
		for _, tc := range []struct {
			name string
			req  nodeproto.NetSockRequest
		}{
			{"empty machine", nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "", Port: 22, Via: nodeproto.NetViaSSHProxy}},
			{"whitespace machine", nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "  ", Port: 22, Via: nodeproto.NetViaSSHProxy}},
			{"port 0", nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 0, Via: nodeproto.NetViaSSHProxy}},
			{"port 65536", nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 65536, Via: nodeproto.NetViaSSHProxy}},
			{"bad via", nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 22, Via: "http"}},
			{"unknown kind", nodeproto.NetSockRequest{Kind: "net.unknown"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rep := rig.sockCall(tc.req)
				if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodeBadRequest {
					t.Fatalf("reply = %+v, want %q", rep, nodeproto.NetCodeBadRequest)
				}
			})
		}
		if called {
			t.Fatal("manager was called on invalid request")
		}
	})

	t.Run("refused with net_offline when manager is absent or in standby", func(t *testing.T) {
		sockDir, err := os.MkdirTemp("", "no")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		sockPath := filepath.Join(sockDir, "s")
		ln, err := net.Listen("unix", sockPath)
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		offlineNode := &Node{dir: t.TempDir()}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go offlineNode.serveSock(ctx, c)
			}
		}()

		c, err := net.DialTimeout("unix", sockPath, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		b, _ := json.Marshal(nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 22, Via: nodeproto.NetViaSSHProxy})
		_, _ = c.Write(append(b, '\n'))
		line, err := bufio.NewReader(c).ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		var rep nodeproto.NetSockReply
		if err := json.Unmarshal(line, &rep); err != nil {
			t.Fatal(err)
		}
		if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodeOffline {
			t.Fatalf("offline node reply = %+v, want %q", rep, nodeproto.NetCodeOffline)
		}

		// Standby resident node answers net_offline for net.dial/net.list/net.audit and reads expose list for net.expose.
		sb := newStandby(nil, func(string, ...any) {})
		for _, kind := range []nodeproto.NetSockKind{nodeproto.SockNetDial, nodeproto.SockNetList, nodeproto.SockNetAudit} {
			got, ok := sb.answer(sockRequest{Kind: string(kind)}).(nodeproto.NetSockReply)
			if !ok || got.OK || got.Error == nil || got.Error.Code != nodeproto.NetCodeOffline {
				t.Fatalf("standby %s = %+v, want %q", kind, got, nodeproto.NetCodeOffline)
			}
		}
		t.Setenv("PERSONA_HOME", t.TempDir())
		if err := netdiag.SaveNetExpose(netdiag.NetExposePath(os.Getenv("PERSONA_HOME")), []int{22}); err != nil {
			t.Fatal(err)
		}
		gotExpose, ok := sb.answer(sockRequest{Kind: string(nodeproto.SockNetExpose)}).(nodeproto.NetSockReply)
		if !ok || !gotExpose.OK || gotExpose.Exposed == nil || !slices.Equal(gotExpose.Exposed.Ports, []int{22}) {
			t.Fatalf("standby net.expose = %+v, want OK with [22]", gotExpose)
		}
	})

	t.Run("OK followed by bidirectional bytes and half-close over unix socket", func(t *testing.T) {
		rig := newNetTunnelRig(t, true)
		idPattern := regexp.MustCompile(`^` + regexp.QuoteMeta(nodeproto.NetInitiatorPrefix) + `[0-9a-f]{12}-[0-9]+$`)

		targetClient, targetBridge := netTCPPair(t)
		dialedIDCh := make(chan string, 1)

		rig.setAnswer(func(_ context.Context, method string, params json.RawMessage) (any, error) {
			if method != nodeproto.MethodNetDial {
				return nil, fmt.Errorf("unexpected method %s", method)
			}
			var req nodeproto.NetDial
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, err
			}
			if !idPattern.MatchString(string(req.ID)) {
				return nil, fmt.Errorf("bad initiator stream id %q", req.ID)
			}
			if req.Machine != "box" || req.Port != 22 || req.Via != nodeproto.NetViaSSHProxy || req.StreamVersion != nodeproto.NetStreamVersion {
				return nil, fmt.Errorf("unexpected net.dial params: %+v", req)
			}
			if err := rig.managerMux.Open(string(req.ID)); err != nil {
				return nil, err
			}
			rig.managerMux.StartHalfClose(string(req.ID), targetBridge, true)
			// Queue early server bytes before the net.dial reply reaches the node (as SSH's banner does):
			// the node opened the stream before calling net.dial and must deliver them after {"ok":true}\n.
			if _, err := io.WriteString(targetClient, "SSH-2.0-test\n"); err != nil {
				return nil, err
			}
			dialedIDCh <- string(req.ID)
			return nodeproto.NetDialReply{Tunnel: "tun-ok-1", StreamVersion: nodeproto.NetStreamVersion}, nil
		})

		rawConn, err := net.DialTimeout("unix", rig.sockPath, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		uc := rawConn.(*net.UnixConn)
		defer uc.Close()
		_ = uc.SetDeadline(time.Now().Add(5 * time.Second))

		reqBytes, _ := json.Marshal(nodeproto.NetSockRequest{
			Kind:    nodeproto.SockNetDial,
			Machine: "box",
			Port:    22,
			Via:     nodeproto.NetViaSSHProxy,
		})
		if _, err := uc.Write(append(reqBytes, '\n')); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(uc)
		replyLine, err := br.ReadBytes('\n')
		if err != nil {
			t.Fatalf("read net.dial reply: %v", err)
		}
		var rep nodeproto.NetSockReply
		if err := json.Unmarshal(replyLine, &rep); err != nil {
			t.Fatalf("decode reply %q: %v", replyLine, err)
		}
		if !rep.OK || rep.Error != nil {
			t.Fatalf("reply = %+v, want ok:true", rep)
		}

		// Read the early banner sent by the target side.
		banner, err := br.ReadString('\n')
		if err != nil || banner != "SSH-2.0-test\n" {
			t.Fatalf("banner = %q, %v; want SSH-2.0-test\\n", banner, err)
		}

		// Send bytes from CLI -> target and half-close the unix socket's write side.
		const cliPayload = "hello-from-cli"
		if _, err := io.WriteString(uc, cliPayload); err != nil {
			t.Fatal(err)
		}
		if err := uc.CloseWrite(); err != nil {
			t.Fatal(err)
		}

		gotFromCLI, err := io.ReadAll(targetClient)
		if err != nil || string(gotFromCLI) != cliPayload {
			t.Fatalf("target read = %q, %v; want %q", gotFromCLI, err, cliPayload)
		}

		// Target replies AFTER receiving CLI's half-close EOF, then half-closes back.
		const srvTail = "goodbye-after-half-close"
		if _, err := io.WriteString(targetClient, srvTail); err != nil {
			t.Fatal(err)
		}
		if err := targetClient.CloseWrite(); err != nil {
			t.Fatal(err)
		}

		gotTail, err := io.ReadAll(br)
		if err != nil || string(gotTail) != srvTail {
			t.Fatalf("cli read tail = %q, %v; want %q", gotTail, err, srvTail)
		}

		<-dialedIDCh
		waitFor(t, "dial stream closed on both ends", func() bool {
			return rig.n.streams.Len() == 0 && rig.managerMux.Len() == 0
		})
	})
}

func TestNetSockListAndAudit(t *testing.T) {
	rig := newNetTunnelRig(t, true)
	rig.setAnswer(func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case nodeproto.MethodNetList:
			return nodeproto.NetList{
				Self: "laptop",
				Computers: []nodeproto.NetComputer{
					{ID: "box", Name: "Box", Online: true, Ports: []int{22, 8080}},
				},
			}, nil
		case nodeproto.MethodNetAudit:
			var q nodeproto.NetAuditQuery
			if err := json.Unmarshal(params, &q); err != nil {
				return nil, err
			}
			if q.Limit != 25 {
				return nil, fmt.Errorf("limit = %d, want 25", q.Limit)
			}
			return nodeproto.NetAudit{
				Rows: []nodeproto.NetAuditRow{
					{
						ID:          "tun-1",
						StartedAt:   "2026-11-29T12:00:00Z",
						FromMachine: "laptop",
						ToMachine:   "box",
						Port:        22,
						Via:         nodeproto.NetViaSSHProxy,
						State:       nodeproto.NetStateDone,
					},
				},
			}, nil
		}
		return nil, fmt.Errorf("unexpected method %s", method)
	})

	listRep := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetList})
	if !listRep.OK || listRep.List == nil || listRep.List.Self != "laptop" || len(listRep.List.Computers) != 1 || !slices.Equal(listRep.List.Computers[0].Ports, []int{22, 8080}) {
		t.Fatalf("net.list reply = %+v", listRep)
	}

	auditRep := rig.sockCall(nodeproto.NetSockRequest{Kind: nodeproto.SockNetAudit, Limit: 25})
	if !auditRep.OK || auditRep.Audit == nil || len(auditRep.Audit.Rows) != 1 || auditRep.Audit.Rows[0].ID != "tun-1" {
		t.Fatalf("net.audit reply = %+v", auditRep)
	}

	// Refusal from manager passes through code and message unchanged.
	rig.setAnswer(func(_ context.Context, _ string, _ json.RawMessage) (any, error) {
		return nil, &rpc.Error{Code: string(nodeproto.NetCodePending), Message: "this computer is waiting to be confirmed"}
	})
	for _, kind := range []nodeproto.NetSockKind{nodeproto.SockNetList, nodeproto.SockNetAudit} {
		rep := rig.sockCall(nodeproto.NetSockRequest{Kind: kind})
		if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodePending || rep.Error.Message != "this computer is waiting to be confirmed" {
			t.Fatalf("%s refusal = %+v", kind, rep)
		}
	}

	// Outdated manager refused without calling manager.
	oldRig := newNetTunnelRig(t, false)
	for _, kind := range []nodeproto.NetSockKind{nodeproto.SockNetList, nodeproto.SockNetAudit} {
		rep := oldRig.sockCall(nodeproto.NetSockRequest{Kind: kind})
		if rep.OK || rep.Error == nil || rep.Error.Code != nodeproto.NetCodeOutdated {
			t.Fatalf("outdated %s = %+v, want %q", kind, rep, nodeproto.NetCodeOutdated)
		}
	}
}

func TestNetTunnelStateNotSharedAcrossConnections(t *testing.T) {
	var st netTunnelState
	gen := st.gen()
	st.track("net-m1-1", 22, gen)
	st.noteReported([]int{22})
	if st.acceptedCount() != 1 {
		t.Fatalf("acceptedCount = %d, want 1", st.acceptedCount())
	}

	st.reset()
	if st.acceptedCount() != 0 {
		t.Fatalf("acceptedCount after reset = %d, want 0", st.acceptedCount())
	}
	toAbort, changed := st.syncExposed([]int{22})
	if len(toAbort) != 0 {
		t.Fatalf("stale stream ids remained after reset: %v", toAbort)
	}
	if !changed {
		t.Fatal("expected changed=true after reset cleared last reported expose list")
	}
}
