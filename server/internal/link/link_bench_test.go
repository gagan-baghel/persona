package link

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/coder/websocket"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

func BenchmarkLinkError(b *testing.B) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{"refused", &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}},
		{"timeout", context.DeadlineExceeded},
		{"unknown", errors.New("peer closed before hello")},
	} {
		b.Run(test.name, func(b *testing.B) {
			for b.Loop() {
				_ = describeText(i18n.En, test.err)
			}
		})
	}
	b.Run("saved-refusal", func(b *testing.B) {
		text := defaultText("link-errors.connection_refused")
		for b.Loop() {
			_ = StatusErrorText(i18n.En, text)
		}
	})
}

func BenchmarkLinkRateLimit(b *testing.B) {
	now := time.Unix(100, 0)
	ip := netip.MustParseAddr("2001:db8:abcd::123")
	b.Run("known-source", func(b *testing.B) {
		l := newAuthLimiter()
		l.now = func() time.Time { return now }
		l.check(sourceKey(ip), func(time.Time) bool { return false })
		for b.Loop() {
			_, _ = l.check(sourceKey(ip), nil)
		}
	})
	b.Run("full-table", func(b *testing.B) {
		l := newAuthLimiter()
		l.now = func() time.Time { return now }
		source := func(n uint32) netip.Addr {
			return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
		}
		var n uint32
		for ; n < uint32(l.max); n++ {
			l.check(sourceKey(source(n)), func(time.Time) bool { return false })
		}
		for b.Loop() {
			l.check(sourceKey(source(n)), func(time.Time) bool { return false })
			n++
		}
	})
}

func BenchmarkLinkRouteMemory(b *testing.B) {
	var addrs []net.Addr
	for i := byte(0); i < 32; i++ {
		ip := net.ParseIP("2001:db8::1")
		ip[7] = i
		addrs = append(addrs, &net.IPNet{IP: ip, Mask: net.CIDRMask(64, 128)})
	}
	addresses := func() ([]net.Addr, error) { return addrs, nil }
	b.Run("interface-IP", func(b *testing.B) {
		for b.Loop() {
			_ = interfaceIP(addrs[0])
		}
	})
	b.Run("32-address-network", func(b *testing.B) {
		for b.Loop() {
			_ = routeNetwork(addresses())
		}
	})
}

func BenchmarkLinkProxyForward(b *testing.B) {
	// Match the generic Read/Write interfaces exposed by the WebSocket and Unix stream.
	data := []byte(strings.Repeat("x", 1024))
	source := bytes.NewReader(data)
	reader := struct{ io.Reader }{source}
	writer := struct{ io.Writer }{io.Discard}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		source.Reset(data)
		copyStream(writer, reader)
	}
}

func BenchmarkLinkProxyIOError(b *testing.B) {
	for b.Loop() {
		_ = withoutAddrs(nil)
	}
}

func BenchmarkLinkPresenceRead(b *testing.B) {
	now := time.Unix(100, 0)
	box := NewPresenceBox()
	box.Set(Presence{Active: true}, now)
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			_, _ = box.Latest(now)
		}
	})
}

// Include a new pinned TLS connection, WebSocket upgrade, resident Unix socket
// and a 1 KiB echo in each sample. The copy-only benchmark isolates the buffer cost.
func BenchmarkLinkWebSocketForward(b *testing.B) { benchmarkWebSocketForward(b, false) }
func BenchmarkLinkCONNECTForward(b *testing.B)   { benchmarkWebSocketForward(b, true) }

func benchmarkWebSocketForward(b *testing.B, viaProxy bool) {
	dir, err := os.MkdirTemp("", "link-bench-")
	if err != nil {
		b.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "node")
	ln, err := net.Listen("unix", path)
	if err != nil {
		b.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	s := &passive{o: Options{Target: path, Logf: func(string, ...any) {}, PingEvery: time.Hour, PingTimeout: time.Minute},
		rep: &reporter{}, lim: newAuthLimiter(), cfg: Passive{TokenSHA256: hashHex("example")},
		streams: map[*pstream]struct{}{}, stopped: make(chan struct{})}
	server := httptest.NewTLSServer(s)
	defer server.Close()
	pin := Pin(server.Certificate())
	var client *http.Client
	var proxy *connectProxy
	if viaProxy {
		proxy = newConnectProxy(b, server.Listener.Addr().String(), nil)
		p, err := ParseProxy(proxy.url)
		if err != nil {
			b.Fatal(err)
		}
		client = hubClient(&Config{FP: pin}, p, nil)
	} else {
		client = Pinned(pin)
	}
	defer client.CloseIdleConnections()
	addr := "wss" + strings.TrimPrefix(server.URL, "https") + ConnectorStreamPath
	options := &websocket.DialOptions{HTTPClient: client, HTTPHeader: bearer("example"), CompressionMode: StreamCompression}
	payload := bytes.Repeat([]byte("x"), 1024)
	recv := make([]byte, len(payload))
	b.SetBytes(int64(2 * len(payload)))
	for b.Loop() {
		ws, _, err := websocket.Dial(b.Context(), addr, options)
		if err != nil {
			b.Fatal(err)
		}
		c := websocket.NetConn(b.Context(), ws, websocket.MessageBinary)
		if _, err := c.Write(payload); err != nil {
			b.Fatal(err)
		}
		if _, err := io.ReadFull(c, recv); err != nil || !bytes.Equal(recv, payload) {
			b.Fatalf("echo: %v", err)
		}
		c.Close()
	}
	s.handlers.Wait()
	if proxy != nil && int(proxy.connects.Load()) != b.N {
		b.Fatalf("CONNECT count %d, want %d", proxy.connects.Load(), b.N)
	}
}

// One app refresh publishes one snapshot and coalesces one wake for the reader.
func BenchmarkLinkPresenceRefresh(b *testing.B) {
	now := time.Unix(100, 0)
	box := NewPresenceBox()
	for b.Loop() {
		box.Set(Presence{Active: true}, now)
		<-box.Poked()
		_, _ = box.Latest(now)
	}
}
