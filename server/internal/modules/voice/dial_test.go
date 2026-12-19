package voice

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/osproc"
)

// stallListener takes TCP connections and never says a word, like an address that accepts TCP but never answers the
// TLS handshake. It counts the connections it took.
func stallListener(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var (
		n     atomic.Int32
		mu    sync.Mutex
		conns []net.Conn
	)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return ln.Addr().String(), &n
}

// refusedAddr is an address nothing listens on.
func refusedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// tlsServer is an httptest TLS server that keeps quiet about handshakes a test makes fail on purpose.
func tlsServer(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// upstreamAt makes example.com resolve to addrs, in that order, trusts srv's certificate (none: the system's pool) and
// shortens the per-address budget; all put back, and the shared client's pool and memory emptied, after the test.
func upstreamAt(t *testing.T, srv *httptest.Server, addrs ...string) {
	t.Helper()
	lookup, roots, addrBudget, lastBudget := lookupUpstream, upstreamRoots, tlsAddrBudget, tlsLastBudget
	transport := directClient.Transport.(*http.Transport)
	proxy := transport.Proxy
	// ProxyFromEnvironment may already have cached the runner's proxy. These
	// synthetic upstreams must always use their local listeners directly.
	transport.Proxy = nil
	directClient.CloseIdleConnections()
	t.Cleanup(func() {
		transport.Proxy = proxy
		directClient.CloseIdleConnections()
	})
	t.Cleanup(func() {
		lookupUpstream, upstreamRoots, tlsAddrBudget, tlsLastBudget = lookup, roots, addrBudget, lastBudget
		lastGood.Clear()
		directClient.CloseIdleConnections()
	})
	lookupUpstream = func(_ context.Context, host, _ string) ([]string, error) {
		if host != "example.com" {
			return nil, fmt.Errorf("unexpected lookup of %s", host)
		}
		return addrs, nil
	}
	upstreamRoots = nil
	if srv != nil {
		pool := x509.NewCertPool()
		pool.AddCert(srv.Certificate())
		upstreamRoots = pool
	}
	tlsAddrBudget, tlsLastBudget = 300*time.Millisecond, 5*time.Second
}

func TestModelsSkipAnAddressThatNeverAnswersTLS(t *testing.T) {
	srv := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/live/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"id":"live-1"}]}`))
	}))
	stall, stalled := stallListener(t)
	upstreamAt(t, srv, stall, srv.Listener.Addr().String())
	p := &Provider{ID: "up", URL: "wss://example.com:7001/v1/live"}

	start := time.Now()
	var out struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := getJSON(context.Background(), p, "/models", nil, &out); err != nil {
		t.Fatalf("GET /models: %v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("GET /models took %s: the stalled address held it past its budget", took)
	}
	if len(out.Models) != 1 || out.Models[0].ID != "live-1" {
		t.Errorf("models = %+v", out.Models)
	}
	// At least: other programs on a developer's machine may probe a listening port too.
	if n := stalled.Load(); n < 1 {
		t.Errorf("the stalled address was not tried first")
	}

	// A new connection goes to the address that worked first: with the stalled one first again, the request would
	// wait out a budget longer than its deadline.
	directClient.CloseIdleConnections()
	tlsAddrBudget = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := getJSON(ctx, p, "/models", nil, &out); err != nil {
		t.Fatalf("second GET /models: %v", err)
	}
}

func TestSessionDialSkipsAnAddressThatNeverAnswersTLS(t *testing.T) {
	srv := tlsServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		typ, b, err := c.Read(r.Context())
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), typ, b)
		_, _, _ = c.Read(r.Context())
	}))
	stall, _ := stallListener(t)
	upstreamAt(t, srv, stall, srv.Listener.Addr().String())
	p := &Provider{ID: "up", URL: "wss://example.com:7002/v1/live"}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	up, err := (&conversation{}).dial(ctx, p, liveWire{}, "")
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer up.CloseNow()
	if err := up.Write(ctx, websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, b, err := up.Read(ctx); err != nil || string(b) != "hello" {
		t.Fatalf("read = %q, %v", b, err)
	}
}

func TestDialTLSNamesEveryFailedAddress(t *testing.T) {
	srv := tlsServer(t, http.NotFoundHandler())
	stall, _ := stallListener(t)
	refused := refusedAddr(t)
	untrusted := srv.Listener.Addr().String()
	upstreamAt(t, nil, stall, refused, untrusted) // srv's certificate is not trusted

	_, err := dialTLS(context.Background(), "tcp", "example.com:7003")
	if err == nil {
		t.Fatal("dial succeeded with no address that works")
	}
	msg := err.Error()
	for _, want := range []string{stall + ": no TLS handshake within", refused + ": ", untrusted + ": TLS handshake: ", "certificate"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not mention %q", msg, want)
		}
	}
}

func TestDialTLSStopsWhenCanceled(t *testing.T) {
	stall, _ := stallListener(t)
	other, _ := stallListener(t)
	upstreamAt(t, nil, stall, other)
	tlsAddrBudget, tlsLastBudget = 10*time.Second, 10*time.Second

	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err := dialTLS(ctx, "tcp", "example.com:7004")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("canceled dial returned after %s", took)
	}
}

func TestDialTLSToAnAddressLiteral(t *testing.T) {
	srv := tlsServer(t, http.NotFoundHandler())
	upstreamAt(t, srv) // a lookup would fail the test: an address literal is dialed as it is
	lookupUpstream = func(_ context.Context, host, _ string) ([]string, error) {
		t.Errorf("looked up %s", host)
		return nil, errors.New("no lookup")
	}

	conn, err := dialTLS(context.Background(), "tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
}

func installFakeSSH(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fake ssh")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "ssh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSSHDialerCmdConnDeadlinesAndClose(t *testing.T) {
	t.Run("close_kills_child_group_and_does_not_hang", func(t *testing.T) {
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		// Simulate ssh with a ProxyJump/ProxyCommand child that inherits stderr.
		script := fmt.Sprintf(
			"sh -c 'echo $$ > %q; exec sleep 30' </dev/null >/dev/null &\n"+
				"while [ ! -s %q ]; do :; done\n"+
				"printf 'ready\\n'\n"+
				"exec cat >/dev/null",
			pidFile, pidFile,
		)
		installFakeSSH(t, script)

		conn, err := sshDialer("test-box")(context.Background(), "tcp", "example.com:443")
		if err != nil {
			t.Fatalf("sshDialer: %v", err)
		}
		ready := make([]byte, 6)
		if _, err := io.ReadFull(conn, ready); err != nil || string(ready) != "ready\n" {
			_ = conn.Close()
			t.Fatalf("initial read = %q, %v", ready, err)
		}
		rawPID, err := os.ReadFile(pidFile)
		if err != nil {
			_ = conn.Close()
			t.Fatalf("read child pid: %v", err)
		}
		childPID, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
		if err != nil || childPID <= 0 {
			_ = conn.Close()
			t.Fatalf("invalid child pid %q: %v", rawPID, err)
		}
		t.Cleanup(func() {
			_ = osproc.Kill(childPID)
		})

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- conn.Close()
		}()
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
		case <-time.After(1 * time.Second):
			_ = osproc.Kill(childPID)
			<-closeDone
			t.Fatal("cmdConn.Close hung while child process held stderr open")
		}
		if osproc.Alive(childPID) {
			t.Fatalf("child process %d leaked after cmdConn.Close", childPID)
		}
	})

	t.Run("read_deadline_interrupts_and_recovers", func(t *testing.T) {
		installFakeSSH(t, "IFS= read -r _ && printf 'pong\\n'")
		conn, err := sshDialer("test-box")(context.Background(), "tcp", "example.com:443")
		if err != nil {
			t.Fatalf("sshDialer: %v", err)
		}
		defer conn.Close()

		if err := conn.SetReadDeadline(time.Now().Add(30 * time.Millisecond)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		done := make(chan error, 1)
		go func() {
			buf := make([]byte, 16)
			_, err := conn.Read(buf)
			done <- err
		}()
		select {
		case err := <-done:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("Read err = %v, want os.ErrDeadlineExceeded", err)
			}
		case <-time.After(1 * time.Second):
			_ = conn.Close()
			t.Fatal("Read ignored SetReadDeadline and hung")
		}

		if err := conn.SetReadDeadline(time.Time{}); err != nil {
			t.Fatalf("clear SetReadDeadline: %v", err)
		}
		if _, err := conn.Write([]byte("ping\n")); err != nil {
			t.Fatalf("Write: %v", err)
		}
		buf := make([]byte, 5)
		if _, err := io.ReadFull(conn, buf); err != nil {
			t.Fatalf("Read after clearing deadline: %v", err)
		}
		if string(buf) != "pong\n" {
			t.Fatalf("got %q, want %q", buf, "pong\\n")
		}
	})

	t.Run("close_unblocks_concurrent_read", func(t *testing.T) {
		installFakeSSH(t, "printf 'ready\\n'; exec cat >/dev/null")
		conn, err := sshDialer("test-box")(context.Background(), "tcp", "example.com:443")
		if err != nil {
			t.Fatalf("sshDialer: %v", err)
		}
		ready := make([]byte, 6)
		if _, err := io.ReadFull(conn, ready); err != nil || string(ready) != "ready\n" {
			_ = conn.Close()
			t.Fatalf("initial read = %q, %v", ready, err)
		}

		readDone := make(chan error, 1)
		go func() {
			buf := make([]byte, 16)
			_, err := conn.Read(buf)
			readDone <- err
		}()
		closeDone := make(chan error, 1)
		go func() {
			closeDone <- conn.Close()
		}()
		select {
		case err := <-closeDone:
			if err != nil {
				t.Fatalf("Close: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Close hung")
		}
		select {
		case err := <-readDone:
			if err == nil {
				t.Fatal("Read after Close returned nil error")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Read did not unblock after Close")
		}
	})
}

func TestSSHArgs(t *testing.T) {
	validCases := []struct {
		addr       string
		target     string
		wantTarget string
	}{
		{"example.com:443", "bastion.example.com", "bastion.example.com"},
		{"127.0.0.1:8443", "alice@host.example.com", "alice@host.example.com"},
		{"[::1]:443", "[::1]", "::1"},
		{"[::1]:443", "alice@[::1]", "alice@::1"},
		{"[::1]:443", "alice@::1", "alice@::1"},
		{"[fe80::1%en0]:443", "alice@[fe80::1%en0]", "alice@fe80::1%en0"},
		{"[fe80::1%en0]:443", "alice@fe80::1%en0", "alice@fe80::1%en0"},
	}
	for _, tc := range validCases {
		got, err := sshArgs(tc.addr, tc.target)
		if err != nil {
			t.Fatalf("sshArgs(%q, %q) = %v, want nil", tc.addr, tc.target, err)
		}
		want := []string{
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=10",
			"-o", "ServerAliveInterval=15",
			"-W", tc.addr,
			"--", tc.wantTarget,
		}
		if !slices.Equal(got, want) {
			t.Errorf("sshArgs(%q, %q) = %q, want %q", tc.addr, tc.target, got, want)
		}
	}

	invalidTargets := []string{
		"",
		"-oProxyCommand=id",
		"-v",
		"user@-oProxyCommand=id",
		"{alice,-oProxyCommand=id}@host.example.com",
		"{host,-e,sh}",
		"[a-z]@host.example.com",
		"#host",
		"~root",
		"=sh",
		"!host",
		"bad host",
		"bad\nhost",
		"bad\x00host",
		"host\u200b",
		"ssh://host.example.com",
	}
	for _, target := range invalidTargets {
		if args, err := sshArgs("example.com:443", target); err == nil {
			t.Errorf("sshArgs(valid, %q) = (%q, nil), want error", target, args)
		}
	}

	invalidAddrs := []string{
		"",
		"-oProxyCommand=id",
		"-oProxyCommand=id:443",
		"[-evil]:443",
		"{a,b}:443",
		"/var/run/docker.sock",
		"/tmp/sock:443",
		"example.com",
		":443",
		"example.com:",
		"example.com:0",
		"example.com:0443",
		"example.com:65536",
		"example.com:+443",
		"example.com:-443",
		"example.com:https",
		"[not-ipv6]:443",
		"[127.0.0.1]:443",
		"[fe80::1%-bad]:443",
		"example.com:443 extra",
		"example.com:443\n",
		"example.com:443\x00",
		"example.com:443\u200b",
		"user@example.com:443",
		"ex%h:443",
		"::1:443",
	}
	for _, addr := range invalidAddrs {
		if args, err := sshArgs(addr, "bastion.example.com"); err == nil {
			t.Errorf("sshArgs(%q, valid) = (%q, nil), want error", addr, args)
		}
	}
}

func TestSSHDialerRejectsInvalidInputsWithoutSpawningSSH(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "ssh-spawned")
	installFakeSSH(t, fmt.Sprintf("touch %q\nprintf 'ran\\n'", sentinel))

	cases := []struct {
		target string
		addr   string
	}{
		{"", "example.com:443"},
		{"-oProxyCommand=id", "example.com:443"},
		{"-v", "example.com:443"},
		{"user@-oProxyCommand=id", "example.com:443"},
		{"{alice,-oProxyCommand=id}@host.example.com", "example.com:443"},
		{"bad host", "example.com:443"},
		{"bad\nhost", "example.com:443"},
		{"bad\x00host", "example.com:443"},
		{"bastion.example.com", ""},
		{"bastion.example.com", "-oProxyCommand=id:443"},
		{"bastion.example.com", "/var/run/docker.sock"},
		{"bastion.example.com", "example.com:443\n"},
	}
	for _, tc := range cases {
		conn, err := sshDialer(tc.target)(context.Background(), "tcp", tc.addr)
		if err == nil {
			_ = conn.Close()
			t.Fatalf("sshDialer(%q)(%q) succeeded, want error", tc.target, tc.addr)
		}
	}

	// Unvalidated Providers with unsafe SSH target or host-in-URL fail closed without spawning ssh or caching invalid targets.
	badSSH := "-oProxyCommand=id"
	badProv := &Provider{ID: "bad", URL: "ws://example.com:443/v1/live", SSH: badSSH}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://example.com:443/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := badProv.httpClient().Do(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("httpClient().Do succeeded with unsafe Provider.SSH")
	}
	if _, cached := sshClients.Load(badSSH); cached {
		t.Fatal("invalid Provider.SSH was cached in sshClients")
	}

	badURLProv := &Provider{ID: "badurl", URL: "ws://-oProxyCommand=id/v1/live", SSH: "bastion.example.com"}
	t.Cleanup(func() { sshClients.Delete("bastion.example.com") })
	badURLReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://-oProxyCommand=id:443/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := badURLProv.httpClient().Do(badURLReq); err == nil {
		_ = resp.Body.Close()
		t.Fatal("httpClient().Do succeeded with unsafe forward host")
	}

	if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fake ssh was spawned for invalid input (stat err = %v)", err)
	}
}

func TestSSHDialerPassesOptionTerminatorBeforeTarget(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "ssh-args.txt")
	installFakeSSH(t, fmt.Sprintf("printf '%%s\\n' \"$@\" > %q\nprintf 'ok\\n'", argsFile))

	conn, err := sshDialer("alice@host.example.com")(context.Background(), "tcp", "[::1]:443")
	if err != nil {
		t.Fatalf("sshDialer: %v", err)
	}
	buf := make([]byte, 3)
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ok\n" {
		_ = conn.Close()
		t.Fatalf("read = %q, %v", buf, err)
	}
	_ = conn.Close()

	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read recorded args: %v", err)
	}
	got := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	want := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15",
		"-W", "[::1]:443",
		"--", "alice@host.example.com",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ssh argv = %q, want %q", got, want)
	}
}
