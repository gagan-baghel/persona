package pinneddial

import (
	"context"
	"io"
	"net"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestThroughProxyRejectsZonedIPv6BeforeDialingProxy(t *testing.T) {
	var dials atomic.Int32
	dial := unexpectedDial(&dials)

	zonedTargets := []string{
		"[fe80::1%en0]:443",
		"[2001:db8::1%evil.test]:443",
		"[2001:db8::1%a b]:443",
		"[fe80::1%en0\r\nX-Injected: 1]:443",
	}
	for _, scheme := range []string{"http", "https", "socks5", "socks5h"} {
		upstream := &url.URL{Scheme: scheme, Host: "127.0.0.1:8080"}
		for _, target := range zonedTargets {
			if _, err := ThroughProxy(context.Background(), upstream, "tcp", target, dial); err == nil {
				t.Fatalf("scheme %s accepted zoned IPv6 target %q", scheme, target)
			}
		}
	}
	if got := dials.Load(); got != 0 {
		t.Fatalf("zoned IPv6 proxy targets triggered %d upstream proxy dials, want 0", got)
	}
}

func TestThroughProxySOCKS5NeverSendsDomainNameForZonedIPv6(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	requiref(t, err == nil, "Listen: %v", err)
	defer ln.Close()

	seenATYP := make(chan byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		// SOCKS5 greeting: VER, NMETHODS, METHODS...
		hdr := make([]byte, 2)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			return
		}
		methods := make([]byte, int(hdr[1]))
		if _, err := io.ReadFull(conn, methods); err != nil {
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00})
		// SOCKS5 request header: VER, CMD, RSV, ATYP
		req := make([]byte, 4)
		if _, err := io.ReadFull(conn, req); err != nil {
			return
		}
		seenATYP <- req[3]
	}()

	upstream := &url.URL{Scheme: "socks5", Host: ln.Addr().String()}
	var dialer net.Dialer
	conn, err := ThroughProxy(context.Background(), upstream, "tcp", "[2001:db8::1%evil.test]:443", dialer.DialContext)
	if conn != nil {
		_ = conn.Close()
	}
	requiref(t, err != nil, "ThroughProxy succeeded for zoned IPv6 target through SOCKS5")
	select {
	case atyp := <-seenATYP:
		t.Fatalf("SOCKS5 proxy received CONNECT request with ATYP=0x%02x for zoned IPv6 target (expected pre-dial rejection)", atyp)
	default:
	}
}

func TestThroughProxyDirectAllowsValidZoneRejectsControlChars(t *testing.T) {
	var gotTarget string
	c1, c2 := net.Pipe()
	defer c2.Close()

	conn, err := ThroughProxy(context.Background(), nil, "tcp", "[fe80::1%en0]:443", func(_ context.Context, _, target string) (net.Conn, error) {
		gotTarget = target
		return c1, nil
	})
	requiref(t, err == nil, "direct ThroughProxy rejected valid zoned link-local IPv6: %v", err)
	_ = conn.Close()
	requiref(t, gotTarget == "[fe80::1%en0]:443", "direct ThroughProxy dialed %q, want %q", gotTarget, "[fe80::1%en0]:443")

	var badDials atomic.Int32
	rejectDial := unexpectedDial(&badDials)
	for _, bad := range []string{
		"[fe80::1%en0\r\nX-Injected: 1]:443",
		"[fe80::1%a b]:443",
		"[fe80::1%en0/bad]:443",
	} {
		if _, err := ThroughProxy(context.Background(), nil, "tcp", bad, rejectDial); err == nil {
			t.Fatalf("direct ThroughProxy accepted malformed zone target %q", bad)
		}
	}
	if _, err := Pinned(context.Background(), "tcp", "443", []net.IPAddr{{IP: net.ParseIP("fe80::1"), Zone: "en0\r\n"}}, rejectDial); err == nil {
		t.Fatal("Pinned accepted IPv6 zone containing control characters")
	}
	if got := badDials.Load(); got != 0 {
		t.Fatalf("malformed zone inputs dialed %d times, want 0", got)
	}
}
