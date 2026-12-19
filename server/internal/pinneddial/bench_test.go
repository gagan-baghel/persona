package pinneddial

import (
	"context"
	"net"
	"testing"
)

func BenchmarkPinned(b *testing.B) {
	ips := []net.IPAddr{{IP: net.IPv4(192, 0, 2, 1)}}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	dial := func(context.Context, string, string) (net.Conn, error) { return conn, nil }
	for b.Loop() {
		if _, err := Pinned(context.Background(), "tcp", "443", ips, dial); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNumericTarget(b *testing.B) {
	for b.Loop() {
		if !validNumericTarget("[fe80::1%eth0]:443", true) {
			b.Fatal("invalid target")
		}
	}
}
