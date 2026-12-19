package pinneddial

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func unexpectedDial(calls *atomic.Int32) ContextDial {
	return func(_ context.Context, _, target string) (net.Conn, error) {
		calls.Add(1)
		return nil, errors.New("unexpected dial to " + target)
	}
}

func TestUnsupportedProxyNeedsExplicitPort(t *testing.T) {
	var calls atomic.Int32
	for host, want := range map[string]string{"proxy.example": "invalid proxy", "proxy.example:21": "unsupported proxy scheme"} {
		_, err := ThroughProxy(t.Context(), &url.URL{Scheme: "ftp", Host: host}, "tcp", "[::1]:443", unexpectedDial(&calls))
		if err == nil || err.Error() != want || calls.Load() != 0 {
			t.Fatalf("host %q: %v, dials %d", host, err, calls.Load())
		}
	}
}

func TestPinnedPreservesIPv6Zone(t *testing.T) {
	var gotTarget string
	c1, c2 := net.Pipe()
	defer c2.Close()

	conn, err := Pinned(
		context.Background(),
		"tcp",
		"443",
		[]net.IPAddr{{IP: net.ParseIP("fe80::1"), Zone: "en0"}},
		func(_ context.Context, _, target string) (net.Conn, error) {
			gotTarget = target
			return c1, nil
		},
	)
	requiref(t, err == nil, "Pinned returned unexpected error: %v", err)
	defer conn.Close()

	requiref(t, gotTarget == "[fe80::1%en0]:443", "Pinned dial target = %q, want %q", gotTarget, "[fe80::1%en0]:443")
}

func TestPinnedRejectsNilConnNilErrDialer(t *testing.T) {
	conn, err := Pinned(
		context.Background(),
		"tcp",
		"443",
		[]net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}},
		func(_ context.Context, _, _ string) (net.Conn, error) {
			return nil, nil
		},
	)
	requiref(t, conn == nil && err != nil, "Pinned with (nil, nil) dialer = (%v, %v), want (nil, non-nil error)", conn, err)
}

func TestThroughProxyNormalizesUppercaseScheme(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requiref(t, err == nil, "Listen: %v", err)
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		srv, err := ln.Accept()
		if err != nil {
			return
		}
		defer srv.Close()
		req, err := http.ReadRequest(bufio.NewReader(srv))
		if err != nil || req.Method != http.MethodConnect {
			return
		}
		_, _ = io.WriteString(srv, "HTTP/1.1 200 Connection Established\r\n\r\ntunnel-ready")
	}()

	upstream := &url.URL{Scheme: "HTTP", Host: ln.Addr().String()}
	var dialer net.Dialer
	conn, err := ThroughProxy(context.Background(), upstream, "tcp", "93.184.216.34:443", dialer.DialContext)
	requiref(t, err == nil, "ThroughProxy with uppercase HTTP scheme failed: %v", err)
	defer conn.Close()

	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, len("tunnel-ready"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("reading tunnel payload: %v", err)
	}
	if string(buf) != "tunnel-ready" {
		t.Fatalf("tunnel payload = %q, want %q", string(buf), "tunnel-ready")
	}
	<-done
}

func TestPinnedRejectsEmptyIPAddrInvalidPortAndCanceledContext(t *testing.T) {
	var dials atomic.Int32
	dial := unexpectedDial(&dials)

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Pinned(canceled, "tcp", "443", []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}}, dial); !errors.Is(err, context.Canceled) {
		t.Fatalf("Pinned with pre-canceled ctx err = %v, want context.Canceled", err)
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("Pinned with pre-canceled ctx dialed %d times, want 0", got)
	}

	if _, err := Pinned(context.Background(), "tcp", "443", []net.IPAddr{{}}, dial); err == nil {
		t.Fatal("Pinned with empty net.IPAddr{} succeeded, want error")
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("Pinned with empty net.IPAddr{} dialed %d times, want 0", got)
	}

	for _, badPort := range []string{"", "0", "70000", "https"} {
		if _, err := Pinned(context.Background(), "tcp", badPort, []net.IPAddr{{IP: net.IPv4(93, 184, 216, 34)}}, dial); err == nil {
			t.Fatalf("Pinned with invalid port %q succeeded, want error", badPort)
		}
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("Pinned with invalid ports dialed %d times, want 0", got)
	}
}

func TestThroughProxyValidatesNumericTargetAndProxyPort(t *testing.T) {
	var dials atomic.Int32
	dial := unexpectedDial(&dials)

	for _, scheme := range []string{"http", "socks5"} {
		upstream := &url.URL{Scheme: scheme, Host: "127.0.0.1:8080"}
		for _, badTarget := range []string{
			"example.com:443",
			":443",
			"93.184.216.34",
			"93.184.216.34:0",
			"93.184.216.34:70000",
			"93.184.216.34:443\r\nX-Injected: 1",
		} {
			if _, err := ThroughProxy(context.Background(), upstream, "tcp", badTarget, dial); err == nil {
				t.Fatalf("scheme %s accepted invalid target %q", scheme, badTarget)
			}
		}
	}

	for _, badHost := range []string{"127.0.0.1:", "127.0.0.1:0", "127.0.0.1:70000", "127.0.0.1:abc"} {
		upstream := &url.URL{Scheme: "http", Host: badHost}
		if _, err := ThroughProxy(context.Background(), upstream, "tcp", "93.184.216.34:443", dial); err == nil {
			t.Fatalf("ThroughProxy accepted invalid proxy host %q", badHost)
		}
	}

	if got := dials.Load(); got != 0 {
		t.Fatalf("invalid target/proxy inputs dialed %d times, want 0", got)
	}
}

type sizeRecordingConn struct {
	net.Conn
	mu    sync.Mutex
	sizes []int
}

func (c *sizeRecordingConn) Read(b []byte) (int, error) {
	c.mu.Lock()
	c.sizes = append(c.sizes, len(b))
	c.mu.Unlock()
	return c.Conn.Read(b)
}

func TestThroughProxyUnbuffersWireAfterPrefetchedBytes(t *testing.T) {
	clientSide, proxySide := net.Pipe()
	defer proxySide.Close()
	rec := &sizeRecordingConn{Conn: clientSide}

	done := make(chan struct{})
	go func() {
		defer close(done)
		req, err := http.ReadRequest(bufio.NewReader(proxySide))
		if err != nil || req.Method != http.MethodConnect {
			return
		}
		_, _ = io.WriteString(proxySide, "HTTP/1.1 200 OK\r\n\r\nAB")
		_, _ = io.WriteString(proxySide, "12345")
	}()

	upstream := &url.URL{Scheme: "http", Host: "127.0.0.1:8080"}
	conn, err := ThroughProxy(context.Background(), upstream, "tcp", "93.184.216.34:443", func(_ context.Context, _, _ string) (net.Conn, error) {
		return rec, nil
	})
	requiref(t, err == nil, "ThroughProxy: %v", err)
	defer conn.Close()

	pre := make([]byte, 2)
	if _, err := io.ReadFull(conn, pre); err != nil || string(pre) != "AB" {
		t.Fatalf("prefetched read = (%q, %v), want AB", pre, err)
	}

	rec.mu.Lock()
	rec.sizes = nil
	rec.mu.Unlock()

	live := make([]byte, 5)
	if _, err := io.ReadFull(conn, live); err != nil || string(live) != "12345" {
		t.Fatalf("live read = (%q, %v), want 12345", live, err)
	}

	rec.mu.Lock()
	sizes := append([]int(nil), rec.sizes...)
	rec.mu.Unlock()
	if len(sizes) != 1 || sizes[0] != 5 {
		t.Fatalf("wire.Read buffer sizes after prefetched bytes = %v, want [5] (live wire remained wrapped in bufio/LimitReader)", sizes)
	}
	<-done
}

func requiref(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}
