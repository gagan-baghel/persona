package proxyproto

import (
	"bufio"
	"bytes"
	"net"
	"net/netip"
	"testing"
	"time"
)

func BenchmarkReadHeader(b *testing.B) {
	s4, d4 := netip.MustParseAddrPort("203.0.113.7:51234"), netip.MustParseAddrPort("192.0.2.10:443")
	s6, d6 := netip.MustParseAddrPort("[2001:db8::7]:51234"), netip.MustParseAddrPort("[2001:db8::10]:443")
	maxPayload := make([]byte, V2MaxPayload)
	copy(maxPayload, v2inet(s4, d4))
	for _, tc := range []struct {
		name string
		wire []byte
		size int
	}{
		{"V1IPv4", []byte("PROXY TCP4 203.0.113.7 192.0.2.10 51234 443\r\n"), 512},
		{"V1IPv6", []byte("PROXY TCP6 2001:db8::7 2001:db8::10 51234 443\r\n"), 512},
		{"V1Longest", []byte("PROXY TCP6 ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff 65535 65535\r\n"), 512},
		{"V1Unknown", []byte("PROXY UNKNOWN\r\n"), 16},
		{"V2IPv4", AppendV2(nil, s4, d4), 512},
		{"V2IPv6", AppendV2(nil, s6, d6), 512},
		{"V2Fragmented", AppendV2(nil, s6, d6), 16},
		{"V2MaxTLV", v2(1, 0x11, maxPayload), 512},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var src bytes.Reader
			r := bufio.NewReaderSize(&src, tc.size)
			b.SetBytes(int64(len(tc.wire)))
			for b.Loop() {
				src.Reset(tc.wire)
				r.Reset(&src)
				if _, err := Read(r); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAppendV2(b *testing.B) { benchmarkAppend(b, AppendV2, 52) }
func BenchmarkAppendV1(b *testing.B) { benchmarkAppend(b, AppendV1, V1MaxLen) }

func benchmarkAppend(b *testing.B, write func([]byte, netip.AddrPort, netip.AddrPort) []byte, size int) {
	s, d := netip.MustParseAddrPort("[2001:db8::7]:51234"), netip.MustParseAddrPort("[2001:db8::10]:443")
	for _, tc := range []struct {
		name string
		buf  []byte
	}{{"Reuse", make([]byte, 0, size)}, {"Nil", nil}} {
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(write(tc.buf, s, d))))
			for b.Loop() {
				_ = write(tc.buf, s, d)
			}
		})
	}
}

type benchTransport struct {
	net.Conn
	wire []byte
	addr *net.TCPAddr
}

func (c *benchTransport) Read(p []byte) (int, error) {
	if len(c.wire) > 0 {
		n := copy(p, c.wire)
		c.wire = c.wire[n:]
		return n, nil
	}
	clear(p)
	return len(p), nil
}
func (c *benchTransport) RemoteAddr() net.Addr            { return c.addr }
func (c *benchTransport) SetReadDeadline(time.Time) error { return nil }

func BenchmarkProxyConn(b *testing.B) {
	peer := netip.MustParseAddrPort("127.0.0.1:443")
	src := netip.MustParseAddrPort("192.0.2.1:5022")
	wire := append(AppendV2(nil, src, peer), 'x')
	b.Run("HeaderAndPayload", func(b *testing.B) {
		raw := &benchTransport{addr: net.TCPAddrFromAddrPort(peer)}
		var p [1]byte
		for b.Loop() {
			raw.wire = wire
			c := Conn{Conn: raw, peer: peer, timeout: DefaultTimeout}
			if _, err := c.Read(p[:]); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SteadyRead", func(b *testing.B) {
		raw := &benchTransport{wire: wire, addr: net.TCPAddrFromAddrPort(peer)}
		c := Conn{Conn: raw, peer: peer, timeout: DefaultTimeout}
		var p [16]byte
		if _, err := c.Read(p[:]); err != nil {
			b.Fatal(err)
		}
		b.SetBytes(int64(len(p)))
		for b.Loop() {
			if _, err := c.Read(p[:]); err != nil {
				b.Fatal(err)
			}
		}
	})
}
