package runtimerelay

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
)

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rtrelay")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// fakeTarget is a stand-in RuntimeHost runtime.sock: it accepts upstream
// connections and optionally answers runtime.hello through the real rpc frame.
type fakeTarget struct {
	path string
	ln   net.Listener
	auth *Authority

	mu    sync.Mutex
	conns []net.Conn
	got   chan net.Conn
}

func startFakeTarget(t *testing.T, dir string, auth *Authority) *fakeTarget {
	t.Helper()
	path := filepath.Join(dir, "rh.sock")
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeTarget{path: path, ln: ln, auth: auth, got: make(chan net.Conn, 256)}
	go f.acceptLoop()
	t.Cleanup(f.close)
	return f
}

func (f *fakeTarget) acceptLoop() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, c)
		f.mu.Unlock()
		select {
		case f.got <- c:
		default:
		}
		if f.auth != nil {
			go f.serveHello(c)
		}
	}
}

func (f *fakeTarget) serveHello(c net.Conn) {
	peer := rpc.New("rh", c)
	peer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "runtime.hello" {
			return nil, nil
		}
		var p struct {
			Runtime     string `json:"runtime"`
			RelayTicket string `json:"relay_ticket"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		claims, err := f.auth.Verify(p.RelayTicket)
		if err != nil {
			return nil, err
		}
		id, err := ResolveIdentity(claims.ExtID(), p.Runtime, claims, true, true)
		if err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "runtime": id.RuntimeID()}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_ = peer.Serve(ctx, c)
}

func (f *fakeTarget) dial() func(context.Context) (net.Conn, error) {
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", f.path)
	}
}

func (f *fakeTarget) waitConns(t *testing.T, n int) []net.Conn {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var out []net.Conn
	for len(out) < n {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for %d target conns, got %d", n, len(out))
		}
		select {
		case c := <-f.got:
			out = append(out, c)
		case <-time.After(remaining):
			t.Fatalf("timed out waiting for %d target conns, got %d", n, len(out))
		}
	}
	return out
}

func (f *fakeTarget) close() {
	_ = f.ln.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.conns {
		_ = c.Close()
	}
}

func dialRelay(t *testing.T, path string) net.Conn {
	t.Helper()
	c, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		t.Fatalf("dial relay %s: %v", path, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// A real JSON-RPC runtime.hello travels through the 0600 relay socket to the
// fake RuntimeHost and the ticket is verified end to end.
func TestRelayHelloHandshake(t *testing.T) {
	dir := shortDir(t)
	auth := NewAuthority()
	target := startFakeTarget(t, dir, auth)
	sock := filepath.Join(dir, "run", "runtime.sock")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	relay, ticket, err := Start(Config{extID: "ext.traex", installID: "inst-1", revision: 3,
		socketPath: sock, target: target.dial(), auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	if ticket == "" {
		t.Fatal("empty ticket")
	}

	info, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("relay socket perm = %o, want 0600", perm)
	}

	client := dialRelay(t, sock)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	peer := rpc.New("rt", client)
	go peer.Serve(ctx, client)
	var reply struct {
		OK      bool   `json:"ok"`
		Runtime string `json:"runtime"`
	}
	err = peer.Call(ctx, "runtime.hello", map[string]any{
		"runtime":      "traex",
		"relay_ticket": ticket,
	}, &reply)
	if err != nil {
		t.Fatalf("hello through relay failed: %v", err)
	}
	if !reply.OK || reply.Runtime != "traex" {
		t.Fatalf("unexpected hello reply %+v", reply)
	}
}

// The per-plugin bound is 16: the 17th connection is closed immediately.
func TestRelayPerPluginCap16(t *testing.T) {
	dir := shortDir(t)
	target := startFakeTarget(t, dir, nil)
	sock := filepath.Join(dir, "r.sock")
	relay, _, err := Start(Config{extID: "ext.cap", socketPath: sock, target: target.dial()})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()

	clients := make([]net.Conn, 0, PerPluginConns)
	for i := 0; i < PerPluginConns; i++ {
		clients = append(clients, dialRelay(t, sock))
	}
	target.waitConns(t, PerPluginConns)

	extra := dialRelay(t, sock)
	_ = extra.SetReadDeadline(time.Now().Add(3 * time.Second))
	buf := make([]byte, 1)
	if n, err := extra.Read(buf); err == nil && n > 0 {
		t.Fatalf("17th connection must be closed, read %d bytes", n)
	}
	for _, c := range clients {
		_ = c.Close()
	}
}

// The global pool bounds every relay together to 128: eight relays at the
// per-plugin cap fill it, and a ninth relay's connection is rejected.
func TestRelayGlobalCap128(t *testing.T) {
	dir := shortDir(t)
	pool := NewPool(GlobalConns)
	auth := NewAuthority()

	const relays = GlobalConns / PerPluginConns // 8
	var rs []*Relay
	var targets []*fakeTarget
	var clients []net.Conn
	defer func() {
		for _, c := range clients {
			_ = c.Close()
		}
		for _, r := range rs {
			_ = r.Close()
		}
	}()
	for i := 0; i < relays; i++ {
		td := filepath.Join(dir, "t"+strconv.Itoa(i))
		if err := os.MkdirAll(td, 0o700); err != nil {
			t.Fatal(err)
		}
		target := startFakeTarget(t, td, nil)
		targets = append(targets, target)
		sock := filepath.Join(dir, "r"+strconv.Itoa(i)+".sock")
		r, _, err := Start(Config{extID: "ext.g" + strconv.Itoa(i), socketPath: sock,
			target: target.dial(), auth: auth, pool: pool})
		if err != nil {
			t.Fatal(err)
		}
		rs = append(rs, r)
		for j := 0; j < PerPluginConns; j++ {
			clients = append(clients, dialRelay(t, sock))
		}
	}
	for _, target := range targets {
		target.waitConns(t, PerPluginConns)
	}
	if pool.active() != GlobalConns {
		t.Fatalf("global active = %d, want %d", pool.active(), GlobalConns)
	}

	// A ninth relay cannot take a global slot.
	ninthDir := filepath.Join(dir, "t9")
	_ = os.MkdirAll(ninthDir, 0o700)
	ninth := startFakeTarget(t, ninthDir, nil)
	ninthRelay, _, err := Start(Config{extID: "ext.ninth", socketPath: filepath.Join(dir, "r9.sock"),
		target: ninth.dial(), auth: auth, pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	defer ninthRelay.Close()
	extra := dialRelay(t, filepath.Join(dir, "r9.sock"))
	_ = extra.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := extra.Read(make([]byte, 1)); err == nil {
		t.Fatal("connection beyond the global 128 cap must be rejected")
	}
}

// Closing a run tears down the listener, all in-flight connections and the
// socket file, and withdraws the grant (lease expiry / stop / replacement).
func TestRelayCloseTearsDown(t *testing.T) {
	dir := shortDir(t)
	auth := NewAuthority()
	target := startFakeTarget(t, dir, auth)
	sock := filepath.Join(dir, "r.sock")
	relay, ticket, err := Start(Config{extID: "ext.stop", installID: "i", revision: 1,
		socketPath: sock, target: target.dial(), auth: auth})
	if err != nil {
		t.Fatal(err)
	}
	clients := []net.Conn{dialRelay(t, sock), dialRelay(t, sock)}
	targetConns := target.waitConns(t, 2)

	if err := relay.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("socket file must be removed on close, stat err=%v", err)
	}
	if _, err := auth.Verify(ticket); err == nil {
		t.Fatal("ticket must be withdrawn when the run closes")
	}
	for _, c := range clients {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Fatal("client connection must be closed after relay close")
		}
	}
	for _, c := range targetConns {
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 1)
		if _, err := c.Read(buf); err == nil {
			t.Fatal("upstream connection should be closed after relay close")
		}
	}
	// A new dial fails because the listener and file are gone.
	if c, err := net.DialTimeout("unix", sock, time.Second); err == nil {
		_ = c.Close()
		t.Fatal("dial after close must fail")
	}
}
