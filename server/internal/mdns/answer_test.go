package mdns

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/ipv4"
)

// countingRunner counts address reads on a nonexistent interface with IPv4 multicast propagation disabled.
func countingRunner(t *testing.T) (r *runner, l *link, reads *int) {
	t.Helper()
	svc := testService()
	r, err := newRunner(Options{Advertise: &svc, Logf: t.Logf})
	requireNoError(t, err)
	c, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no UDP socket here: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	r.p4 = ipv4.NewPacketConn(c)
	requireNoError(t, r.p4.SetMulticastTTL(0))
	requireNoError(t, r.p4.SetMulticastLoopback(false))
	ifi := net.Interface{Index: 1 << 30, Name: "none0", Flags: net.FlagUp | net.FlagRunning | net.FlagMulticast}
	if _, err := net.InterfaceByIndex(ifi.Index); err == nil {
		t.Skipf("interface index %d exists here", ifi.Index)
	}
	l = &link{ifi: ifi, on4: true}
	r.links[ifi.Index] = l
	reads = new(int)
	r.readAddrs = func(*net.Interface) []netip.Addr {
		*reads++
		return testAddrs()
	}
	return r, l, reads
}

func TestPackingDiagnosticsByMode(t *testing.T) {
	r, l, _ := legacyRunner(t)
	r.svc.meta.target = name{strings.Repeat("x", maxLabel+1)}
	p := queryPacket(t, l, metaName, typePTR)
	r.handle(p, time.Now())
	p.src = net.UDPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr("fe80::1"), 40000))
	r.handle(p, time.Now())
	if r.logged["pack reply"] == "" || r.logged["pack answer"] == "" {
		t.Fatalf("packing diagnostics: %v", r.logged)
	}
	r.note("pack query", errors.New("previous failure"))
	r.query(nil, p.data)
	if _, ok := r.logged["pack query"]; ok {
		t.Fatal("cached query left the previous packing error suppressed")
	}
}

func queryPacket(t testing.TB, l *link, n name, typ uint16) packet {
	t.Helper()
	b, err := packMessage(&message{questions: []question{{name: n, typ: typ, class: classIN}}})
	requireNoError(t, err)
	return packet{data: b, ifindex: l.ifi.Index, src: &net.UDPAddr{IP: net.IPv4(192, 0, 2, 7), Port: mdnsPort}}
}

// An irrelevant or throttled question must not trigger an interface address lookup.
func TestAnswerReadsAddressesOnlyWhenAnswering(t *testing.T) {
	r, l, reads := countingRunner(t)
	now := time.Now()
	check := func(desc string, wantReads int, wantSent bool) {
		t.Helper()
		if *reads != wantReads {
			t.Errorf("%s: %d address reads, want %d", desc, *reads, wantReads)
		}
		if sent := !r.lastSend.IsZero(); sent != wantSent {
			t.Errorf("%s: answered %v, want %v", desc, sent, wantSent)
		}
		*reads, r.lastSend = 0, time.Time{}
	}

	r.handle(queryPacket(t, l, mustType(t, "_airplay._tcp"), typePTR), now)
	check("query for another service", 0, false)

	own := queryPacket(t, l, r.svc.typ, typePTR)
	for i := range 5 {
		r.handle(own, now.Add(time.Duration(i)*100*time.Millisecond))
	}
	check("5 PTR queries within 1 s", 1, true)

	r.handle(own, now.Add(1100*time.Millisecond))
	check("PTR query 1.1 s after the answer", 1, true)

	r.handle(queryPacket(t, l, metaName, typePTR), now)
	check("service enumeration query", 0, true)
}

func TestLegacyQueriesLeaveMulticastAnswerAvailable(t *testing.T) {
	r, l, reads := countingRunner(t)
	base := netip.AddrFrom4([4]byte{192, 0, 2, 0})
	r.prefixes = func(*net.Interface) []netip.Prefix { return []netip.Prefix{netip.PrefixFrom(base, 24)} }
	unicasts := 0
	r.unicast = func([]byte, bool, *net.UDPAddr) error { unicasts++; return nil }
	now := time.Unix(100, 0)
	p := queryPacket(t, l, r.svc.typ, typePTR)
	ip := base.Next()
	for range 65 {
		p.src = net.UDPAddrFromAddrPort(netip.AddrPortFrom(ip, 40000))
		r.handle(p, now)
		ip = ip.Next()
	}
	if unicasts != 65 || *reads != 65 {
		t.Fatalf("legacy burst: %d replies, %d address reads", unicasts, *reads)
	}
	p.src.Port = mdnsPort
	r.handle(p, now)
	r.handle(p, now)
	if *reads != 66 || r.lastSend.IsZero() {
		t.Fatalf("wanted one multicast answer: %d address reads, last send %v", *reads, r.lastSend)
	}
}

// BenchmarkHandleForeignQuery is the cost of a query for another service on a served interface, which every
// advertising runner pays for each such query on the LAN.
func BenchmarkHandleForeignQuery(b *testing.B) {
	var lo *net.Interface
	ifs, _ := net.Interfaces()
	for i := range ifs {
		if ifs[i].Flags&net.FlagLoopback != 0 && ifs[i].Flags&net.FlagUp != 0 {
			lo = &ifs[i]
			break
		}
	}
	if lo == nil {
		b.Skip("no loopback interface")
	}
	svc := testService()
	r, err := newRunner(Options{Advertise: &svc})
	if err != nil {
		b.Fatal(err)
	}
	l := &link{ifi: *lo, on4: true}
	r.links[lo.Index] = l
	airplay, err := parseType("_airplay._tcp")
	if err != nil {
		b.Fatal(err)
	}
	p := queryPacket(b, l, airplay, typePTR)
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		r.handle(p, now)
	}
}
