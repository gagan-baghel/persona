package proxyproto

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

const historyStream = 0x4e45542d41554431

func TestPrivateSlotDefaultHeaderTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := netip.AddrPortFrom(netip.IPv6Loopback(), 443)
		for _, timeout := range []time.Duration{0, -1} {
			a, b := net.Pipe()
			c := WrapConn(a, timeout)
			time.AfterFunc(time.Second, func() { _, _ = b.Write(AppendV2(nil, src, src)) })
			if got := c.RemoteAddr().String(); got != src.String() {
				t.Fatalf("timeout %v: got %s, want %s", timeout, got, src)
			}
			c.Close()
			b.Close()
			a, b = net.Pipe()
			c = WrapRelay(a, timeout)
			start := time.Now()
			if _, err := c.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) || time.Since(start) != 2*time.Second {
				t.Fatalf("timeout %v: %v after %s", timeout, err, time.Since(start))
			}
			c.Close()
			b.Close()
		}
	})
}

// PROXYPROTO-SOURCE (#1759, #17093). The trust decision always uses the socket
// peer. LOCAL, UNKNOWN, a claimed loopback, and a routed source have different
// outcomes on a public listener, an ordinary listener, and a private slot.
func TestProxySourceHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0xa40e9ffefac2cd91, historyStream))
	src := netip.MustParseAddrPort("203.0.113.5:5032")
	loop := netip.MustParseAddrPort("127.0.0.4:5")
	dst := netip.MustParseAddrPort("198.51.100.6:8443")
	physical := net.TCPAddrFromAddrPort(netip.MustParseAddrPort("192.0.2.2:443"))
	for i := range 192 {
		flags := i
		if i >= 64 {
			flags = rng.IntN(64)
		}
		trusted, public, near := flags&1 != 0, flags&2 != 0, flags&4 != 0
		source := src
		if flags&8 != 0 {
			source = loop
		}
		var frame []byte
		var wantErr error
		peer := netip.MustParseAddrPort("192.0.2.9:64321")
		if near {
			peer = netip.MustParseAddrPort("127.0.0.1:64321")
		}
		remote := source
		switch flags >> 4 {
		case 0:
			frame = AppendV1(nil, source, dst)
		case 1:
			frame = AppendV2(nil, source, dst)
		case 2:
			frame = AppendV2(nil, netip.AddrPort{}, dst)
			remote = peer
		case 3:
			frame = []byte("PROXY UNKNOWN\r\n")
			wantErr = ErrNoAddress
		}
		if public && (flags>>4 == 2 || source == loop && flags>>4 < 2) {
			wantErr = ErrLocalAddress
		}
		if source == loop && !near {
			remote = peer
		}
		a, b := net.Pipe()
		under := pipeConn{Conn: a, local: physical, remote: net.TCPAddrFromAddrPort(peer)}
		reports := 0
		l := Listener{Listener: &oneConnListener{c: under}, RejectLocal: public, Report: func(got netip.AddrPort, _ Header, err error) {
			reports++
			if got != peer || !errors.Is(err, wantErr) {
				t.Errorf("case %d report %v %v", flags, got, err)
			}
		}}
		if trusted {
			l.Trusted = []netip.Prefix{netip.PrefixFrom(peer.Addr(), peer.Addr().BitLen())}
		}
		c, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		wire := append(slices.Clone(frame), 'x')
		go func() { _, _ = b.Write(wire) }()
		if trusted {
			w, ok := c.(*Conn)
			if !ok || w.NetConn() != under {
				t.Fatalf("case %d lost transport", flags)
			}
			if _, err := w.Header(); !errors.Is(err, wantErr) {
				t.Fatalf("case %d: %v, expected %v", flags, err, wantErr)
			}
			if wantErr != nil {
				remote = peer
			}
			if c.RemoteAddr().String() != remote.String() || c.LocalAddr() != physical || reports != 1 {
				t.Fatalf("case %d: remote %v, local %v, reports %d; expected remote %v", flags, c.RemoteAddr(), c.LocalAddr(), reports, remote)
			}
			if wantErr == nil {
				var p [1]byte
				if _, err := io.ReadFull(c, p[:]); err != nil || p[0] != 'x' {
					t.Fatal(flags, err, p)
				}
			}
		} else {
			p := make([]byte, len(wire))
			if c != under || c.RemoteAddr().String() != peer.String() || reports != 0 {
				t.Fatal("untrusted peer was wrapped", flags)
			}
			if _, err := io.ReadFull(c, p); err != nil || !bytes.Equal(p, wire) {
				t.Fatal(flags, err)
			}
		}
		c.Close()
		b.Close()
	}
}

// PROXYPROTO-DEADLINE (#9449). Change the caller deadline while parsing; its
// latest value survives success, and failure is sticky across later setters.
func TestProxyDeadlineHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x5cbcd51a0473a100, historyStream))
	synctest.Test(t, func(t *testing.T) {
		for i := range 128 {
			a, b := net.Pipe()
			obs := &observedDeadlineConn{Conn: a, deadlines: make(chan time.Time, 12), reads: make(chan struct{}, 1)}
			c := &Conn{Conn: obs, timeout: time.Second}
			done := make(chan error, 1)
			go func() { _, err := c.Header(); done <- err }()
			cap := <-obs.deadlines
			<-obs.reads
			var caller time.Time
			for range 1 + rng.IntN(5) {
				switch rng.IntN(3) {
				case 0:
					caller = time.Time{}
				case 1:
					caller = cap.Add(-time.Millisecond)
				case 2:
					caller = cap.Add(time.Second)
				}
				if err := c.SetReadDeadline(caller); err != nil {
					t.Fatal(err)
				}
				want := cap
				if !caller.IsZero() && caller.Before(cap) {
					want = caller
				}
				if got := <-obs.deadlines; got != want {
					t.Fatalf("trace %d: deadline %v, expected %v", i, got, want)
				}
			}
			if i%3 == 0 {
				_ = c.SetDeadline(time.Now())
				if err := <-done; !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal(i, err)
				}
				_ = c.SetReadDeadline(time.Time{})
				if _, err := c.Header(); !errors.Is(err, os.ErrDeadlineExceeded) {
					t.Fatal(i, err)
				}
			} else {
				go func() { _, _ = b.Write([]byte("PROXY TCP4 192.0.2.2 192.0.2.1 1 2\r\nx")) }()
				if err := <-done; err != nil {
					t.Fatal(i, err)
				}
				if got := <-obs.deadlines; got != caller {
					t.Fatalf("trace %d restored %v, expected %v", i, got, caller)
				}
				var p [1]byte
				if _, err := io.ReadFull(c, p[:]); err != nil || p[0] != 'x' {
					t.Fatal(i, err, p)
				}
			}
			c.Close()
			b.Close()
		}
	})
}

type historyQueue struct {
	net.Listener
	conns []net.Conn
}

func (q *historyQueue) Accept() (net.Conn, error) {
	c := q.conns[0]
	q.conns = q.conns[1:]
	return c, nil
}

// PROXYPROTO-PARALLEL-ACCEPT (#1759). Service a complete second peer while
// the first has sent an arbitrary incomplete prefix and remains blocked.
func TestProxyParallelAcceptHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0xff40be0c0a248ce8, historyStream))
	synctest.Test(t, func(t *testing.T) {
		tcp := net.TCPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:443"))
		wire := AppendV2(nil, tcp.AddrPort(), tcp.AddrPort())
		for i := range 128 {
			a, b := net.Pipe()
			c, d := net.Pipe()
			q := &historyQueue{conns: []net.Conn{pipeConn{a, tcp, tcp}, pipeConn{c, tcp, tcp}}}
			l := Listener{Listener: q, Trusted: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}
			first, e := l.Accept()
			if e != nil {
				t.Fatal(e)
			}
			done := make(chan error, 1)
			go func() { _, err := first.(*Conn).Header(); done <- err }()
			at := rng.IntN(len(wire))
			if i == 0 {
				at = 0
			}
			if at > 0 {
				if _, e := b.Write(wire[:at]); e != nil {
					t.Fatal(i, e)
				}
			}
			second, e := l.Accept()
			if e != nil {
				t.Fatal(e)
			}
			go func() { _, _ = d.Write(append(slices.Clone(wire), 'y')) }()
			var out [1]byte
			if _, e := io.ReadFull(second, out[:]); e != nil || out[0] != 'y' {
				t.Fatal(i, e, out)
			}
			select {
			case err := <-done:
				t.Fatal("first finished before its gate", i, err)
			default:
			}
			if i%2 == 0 {
				_, _ = b.Write(wire[at:])
			} else {
				b.Close()
			}
			err := <-done
			if i%2 == 0 && err != nil || i%2 != 0 && !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(i, at, err)
			}
			first.Close()
			second.Close()
			b.Close()
			d.Close()
		}
	})
}

// B8/B9. Check every truncation of a fixed header, the payload cap and the
// first application byte against an independently built wire tuple.
func TestProxyWireBoundsHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0xa40e9ffefac2cd91, historyStream))
	for i := range 128 {
		var ab [16]byte
		for k := range ab {
			ab[k] = byte(rng.Uint32())
		}
		src := netip.AddrPortFrom(netip.AddrFrom16(ab), uint16(rng.Uint32()))
		dst := netip.MustParseAddrPort("[2001:db8::1]:443")
		payload := v2inet(src, dst)
		n := []int{36, 37, 511, 512, 513, V2MaxPayload - 1, V2MaxPayload, V2MaxPayload + 1}[i%8]
		payload = append(payload, make([]byte, n-len(payload))...)
		frame := v2(1, 0x21, payload)
		cut := len(frame)
		if i%3 != 0 {
			cut = rng.IntN(len(frame))
			if i < 16 {
				cut = i
			}
		}
		r := bufio.NewReaderSize(bytes.NewReader(append(slices.Clone(frame[:cut]), '!')), 16+rng.IntN(512))
		if cut < len(frame) {
			r.Reset(bytes.NewReader(frame[:cut]))
		}
		h, err := Read(r)
		switch {
		case n > V2MaxPayload && cut >= 16:
			if !errors.Is(err, ErrTooLong) {
				t.Fatal(i, err)
			}
		case cut < len(frame):
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatal(i, cut, err)
			}
		default:
			b, e := r.ReadByte()
			if err != nil || h.Source != src || h.Destination != dst || b != '!' || e != nil {
				t.Fatal(i, h, err, b, e)
			}
		}
	}
}

func FuzzProxyV1Address(f *testing.F) {
	for _, s := range []string{"", "::", "::1", "1::2", "1::2::3", "1:2:3:4:5:6:7:8", "1:2:3:4:5:6:7:8::", "::ffff:" + netip.AddrFrom4([4]byte{192, 0, 2, 2}).String(), "fe80::1%en0", "::ffff:192." + "00.2.1", netip.IPv4Unspecified().String(), netip.AddrFrom4([4]byte{255, 255, 255, 255}).String(), "00.1" + ".2.3"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > V1MaxLen {
			return
		}
		want, err := netip.ParseAddr(s)
		for _, v4 := range []bool{false, true} {
			got := textAddr([]byte(s), v4)
			valid := err == nil && want.Zone() == "" && want.Is4() == v4
			if got.IsValid() != valid || valid && got != want {
				t.Fatalf("%q v4=%t: %v vs %v (%v)", s, v4, got, want, err)
			}
		}
	})
}

type keepAliveProbe struct {
	net.Conn
	applied net.KeepAliveConfig
}

func (p *keepAliveProbe) SetKeepAliveConfig(c net.KeepAliveConfig) error { p.applied = c; return nil }

func TestProxyTransportTuning(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	probe := &keepAliveProbe{Conn: a}
	// The hub unwraps TLS once and then asks the result to configure TCP.
	proxy := &Conn{Conn: probe}
	want := net.KeepAliveConfig{Enable: true, Count: 3}
	if proxy.NetConn() != probe {
		t.Fatal("unwrapping replaced the underlying connection")
	}
	if err := proxy.SetKeepAliveConfig(want); err != nil || probe.applied != want {
		t.Fatal(probe.applied, err)
	}
	relay := WrapRelay(probe, time.Second)
	if relay.(interface{ NetConn() net.Conn }).NetConn() != probe {
		t.Fatal("slot transport changed on unwrap")
	}
}

func TestProxyAppendWireHistory(t *testing.T) {
	rng := rand.New(rand.NewPCG(0xa40e9ffefac2cd91, historyStream))
	addr := func(kind int) netip.Addr {
		var a [16]byte
		for j := range a {
			a[j] = byte(rng.Uint32())
		}
		v4 := netip.AddrFrom4([4]byte(a[:4]))
		switch kind {
		case 0:
			return v4
		case 1:
			return netip.AddrFrom16(v4.As16())
		case 2:
			return netip.AddrFrom16(a).WithZone("zone")
		default:
			return netip.AddrFrom16(a)
		}
	}
	for i := range 128 {
		src, dst := netip.AddrPortFrom(addr(i%4), uint16(rng.Uint32())), netip.AddrPortFrom(addr(i/4%4), uint16(rng.Uint32()))
		for _, writer := range []func([]byte, netip.AddrPort, netip.AddrPort) []byte{AppendV1, AppendV2} {
			buf := make([]byte, 3, V1MaxLen+16)
			copy(buf, "abc")
			wire := append(writer(buf, src, dst), 'x')
			r := bufio.NewReaderSize(bytes.NewReader(wire[3:]), 16+rng.IntN(110))
			h, err := Read(r)
			b, e := r.ReadByte()
			if string(wire[:3]) != "abc" || err != nil || e != nil || b != 'x' || h.Source.Addr().Unmap() != src.Addr().WithZone("").Unmap() || h.Destination.Addr().Unmap() != dst.Addr().WithZone("").Unmap() || h.Source.Port() != src.Port() || h.Destination.Port() != dst.Port() {
				t.Fatal(i, h, err, e, b)
			}
		}
	}
	if got := string(AppendV1(nil, netip.AddrPort{}, netip.AddrPort{})); got != "PROXY UNKNOWN\r\n" {
		t.Fatal(got)
	}
}
