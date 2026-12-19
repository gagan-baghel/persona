package screenlink

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func ipNet(ip net.IP, prefix int) *net.IPNet {
	bits := 32
	if ip.To4() == nil {
		bits = 128
	}
	return &net.IPNet{IP: ip, Mask: net.CIDRMask(prefix, bits)}
}

// The node offers LAN and Tailscale addresses only: never loopback, link-local, a proxy's tunnel or fake-IP range, a
// VM or container bridge, another VPN, or a global address (v1). Addresses are built in code: the privacy scan
// refuses private address literals even in tests.
func TestCandidates(t *testing.T) {
	up := net.FlagUp | net.FlagBroadcast | net.FlagMulticast
	tun := net.FlagUp | net.FlagPointToPoint | net.FlagMulticast
	lan1 := net.IPv4(192, 168, 1, 20)
	lan2 := net.IPv4(10, 0, 0, 7)
	ts4 := net.IPv4(100, 101, 102, 103)
	ts6 := net.ParseIP("fd7a:115c:a1e0::1234")
	ula := net.ParseIP("fd00:1:2:3::5")
	got := Candidates([]Iface{
		{Name: "lo0", Flags: net.FlagUp | net.FlagLoopback, Addrs: []*net.IPNet{ipNet(net.IPv4(127, 0, 0, 1), 8)}},
		{Name: "en0", Flags: up, Addrs: []*net.IPNet{ipNet(lan1, 24), ipNet(net.ParseIP("fe80::1"), 64), ipNet(net.ParseIP("2001:db8::7"), 64), ipNet(ula, 64)}},
		{Name: "en1", Flags: up, Addrs: []*net.IPNet{ipNet(lan2, 8)}},
		{Name: "en2", Flags: net.FlagBroadcast, Addrs: []*net.IPNet{ipNet(net.IPv4(172, 16, 0, 9), 16)}}, // down
		{Name: "utun3", Flags: tun, Addrs: []*net.IPNet{ipNet(ts4, 32), ipNet(ts6, 128)}},
		{Name: "utun4", Flags: tun, Addrs: []*net.IPNet{ipNet(net.IPv4(198, 18, 0, 1), 16)}},      // a proxy's fake-IP tunnel
		{Name: "utun5", Flags: tun, Addrs: []*net.IPNet{ipNet(net.IPv4(10, 8, 0, 2), 24)}},        // another VPN
		{Name: "bridge100", Flags: up, Addrs: []*net.IPNet{ipNet(net.IPv4(192, 168, 64, 1), 24)}}, // VMs on this Mac
		{Name: "docker0", Flags: up, Addrs: []*net.IPNet{ipNet(net.IPv4(172, 17, 0, 1), 16)}},
		{Name: "tailscale0", Flags: tun, Addrs: []*net.IPNet{ipNet(net.IPv4(100, 64, 0, 5), 32)}}, // Linux
	})
	want := []Candidate{
		{Kind: "lan", Addr: lan1.String(), Prefix: 24},
		{Kind: "lan", Addr: lan2.String(), Prefix: 8},
		{Kind: "tailscale", Addr: ts4.String()},
		{Kind: "tailscale", Addr: "100.64.0.5"},
		{Kind: "lan", Addr: ula.String(), Prefix: 64},
		{Kind: "tailscale", Addr: ts6.String()},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("candidate %d: %v, want %v (all: %v)", i, got[i], want[i], got)
		}
	}
	var many []Iface
	for i := 0; i < 20; i++ {
		many = append(many, Iface{Name: "en" + strconv.Itoa(i), Flags: up, Addrs: []*net.IPNet{ipNet(net.IPv4(10, 1, byte(i), 1), 24)}})
	}
	if n := len(Candidates(many)); n != maxCandidates {
		t.Fatalf("%d candidates, want at most %d", n, maxCandidates)
	}
}

func TestFirewallVerdict(t *testing.T) {
	for _, tc := range []struct {
		global, blockAll, app string
		blocks                bool
	}{
		{"Firewall is disabled. (State = 0)", "", "", false},
		{"Firewall is enabled. (State = 1)", "Firewall has block all state set to disabled.", "Incoming connection to /x/personad is permitted.", false},
		{"Firewall is enabled. (State = 1)", "Firewall has block all state set to enabled.", "Incoming connection to /x/personad is permitted.", true},
		{"Firewall is enabled. (State = 1)", "Firewall has block all state set to disabled.", "Incoming connection to /x/personad is blocked.", true},
		{"Firewall is enabled. (State = 1)", "Firewall has block all state set to disabled.", "", true},
		{"", "", "", true}, // nothing readable: don't risk a prompt on the Mac
	} {
		if got := firewallVerdict(tc.global, tc.blockAll, tc.app); got != tc.blocks {
			t.Errorf("%q / %q / %q: blocks %v", tc.global, tc.blockAll, tc.app, got)
		}
	}
}

// directRig is a registry whose direct routes listen on loopback.
type directRig struct {
	reg   *Registry
	d     *Direct
	mu    sync.Mutex
	cands []Candidate
	block bool
}

func newDirectRig(t *testing.T) *directRig {
	d, err := NewDirect(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	r := &directRig{d: d, cands: []Candidate{{Kind: "lan", Addr: "127.0.0.1", Prefix: 8}}}
	d.interfaces = func() ([]Iface, error) { return nil, nil }
	d.pick = func([]Iface) []Candidate {
		r.mu.Lock()
		defer r.mu.Unlock()
		return append([]Candidate(nil), r.cands...)
	}
	d.blocked = func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.block }
	d.recheck = 20 * time.Millisecond
	d.firewallEvery = 0
	d.attachWait = testLimits.AttachWait
	r.reg = NewRegistry(testLimits, t.Logf)
	r.reg.EnableDirect(d)
	return r
}

// dialDirect connects as the phone does: TLS 1.3, ALPN, and only the certificate whose hash paths carries.
func dialDirect(t *testing.T, p Paths, alpn []string) (*tls.Conn, error) {
	t.Helper()
	c, err := tls.Dial("tcp", net.JoinHostPort(p.Candidates[0].Addr, strconv.Itoa(p.Port)), &tls.Config{
		MinVersion: tls.VersionTLS13, NextProtos: alpn, InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
			if base64.RawURLEncoding.EncodeToString(sum[:]) != p.Cert {
				return errors.New("not the pinned certificate")
			}
			return nil
		},
	})
	return c, err
}

func readPaths(t *testing.T, m msg) Paths {
	t.Helper()
	var p Paths
	if err := json.Unmarshal(m.body, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// A direct connection with the session's token carries the session: pongs, the RFB channel moved onto it with use,
// and back on the relay by itself, byte for byte, when it drops. Wrong tokens and other clients are closed, and the
// listener goes with the last session.
func TestADirectRouteCarriesTheSession(t *testing.T) {
	r := newDirectRig(t)
	local, ss := screenSharing(t)
	s, relay := r.reg.Open("pair1", local)
	p := newPhone(t, true)
	p.carry(relay)
	paths := readPaths(t, p.next(TypePaths))
	if len(paths.Candidates) != 1 || paths.Port == 0 || paths.Cert == "" || paths.Token == "" {
		t.Fatalf("paths %+v", paths)
	}

	// Without ALPN, or with a wrong token, the connection is closed.
	if c, err := dialDirect(t, paths, nil); err == nil {
		c.Write(frame(TypeAttach, attachBody(paths.Token)))
		c.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			t.Fatal("a connection without ALPN was answered")
		}
		c.Close()
	}
	bad, err := dialDirect(t, paths, []string{ALPN})
	if err != nil {
		t.Fatal(err)
	}
	bad.Write(frame(TypeAttach, attachBody("nope")))
	bad.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := bad.Read(make([]byte, 1)); err == nil {
		t.Fatal("a wrong token was answered")
	}

	dc, err := dialDirect(t, paths, []string{ALPN})
	if err != nil {
		t.Fatal(err)
	}
	direct := p.carry(dc)
	direct.send(TypeAttach, attachBody(paths.Token))
	if m := p.next(TypeAttached); m.via != direct {
		t.Fatal("attached came on another transport")
	}
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], 42)
	direct.send(TypePing, stamp[:])
	pong := p.next(TypePong)
	if len(pong.body) != 16 || binary.BigEndian.Uint64(pong.body) != 42 {
		t.Fatalf("pong %v", pong.body)
	}

	down := pattern(200 << 10)
	go ss.Write(down[:1000])
	waitFor(t, "bytes over the relay", func() bool { return len(p.received(RFB)) == 1000 })
	direct.send(TypeUse, chanOffset(RFB, p.offset(RFB)))
	p.next(TypeResumed)
	go ss.Write(down[1000 : 100<<10])
	waitFor(t, "bytes over the direct route", func() bool { return len(p.received(RFB)) == 100<<10 })

	dc.Close() // the direct route drops: RFB goes on over the relay by itself
	go ss.Write(down[100<<10:])
	waitFor(t, "the rest over the relay", func() bool { return len(p.received(RFB)) == len(down) })
	if !bytes.Equal(p.received(RFB), down) {
		t.Fatal("bytes lost or repeated across the moves")
	}

	s.End()
	waitFor(t, "the listener to close", func() bool {
		c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(paths.Port)), 200*time.Millisecond)
		if err == nil {
			c.Close()
		}
		return err != nil
	})
}

// A change of the node's addresses, or the firewall starting to block, gives the phone new paths.
func TestPathsFollowTheNodesAddresses(t *testing.T) {
	r := newDirectRig(t)
	local, _ := screenSharing(t)
	s, relay := r.reg.Open("pair1", local)
	defer s.End()
	p := newPhone(t, true)
	p.carry(relay)
	first := readPaths(t, p.next(TypePaths))

	r.mu.Lock()
	r.cands = append(r.cands, Candidate{Kind: "tailscale", Addr: "::1"})
	r.mu.Unlock()
	second := readPaths(t, p.next(TypePaths))
	if len(second.Candidates) != 2 || second.Port != first.Port || second.Token != first.Token {
		t.Fatalf("after a new address: %+v", second)
	}

	r.mu.Lock()
	r.block = true
	r.mu.Unlock()
	third := readPaths(t, p.next(TypePaths))
	if third.Unavailable != "firewall" || len(third.Candidates) != 0 || third.Port != 0 {
		t.Fatalf("with the firewall blocking: %+v", third)
	}
	if c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(first.Port)), 200*time.Millisecond); err == nil {
		c.Close()
		t.Fatal("still listening while the firewall blocks")
	}
}

func TestDirectFallsBackToEphemeralPortWhenRememberedPortIsTaken(t *testing.T) {
	r := newDirectRig(t)
	local, _ := screenSharing(t)
	s, relay := r.reg.Open("pair1", local)
	defer s.End()
	p := newPhone(t, true)
	p.carry(relay)
	first := readPaths(t, p.next(TypePaths))
	if len(first.Candidates) != 1 || first.Port == 0 {
		t.Fatalf("initial paths: %+v", first)
	}

	// Block the firewall so Direct closes its listener while keeping the remembered port.
	r.mu.Lock()
	r.block = true
	r.mu.Unlock()
	blocked := readPaths(t, p.next(TypePaths))
	if blocked.Unavailable != "firewall" || blocked.Port != 0 {
		t.Fatalf("blocked paths: %+v", blocked)
	}

	// Another process claims the remembered port before the firewall unblocks.
	hog, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(first.Port)))
	if err != nil {
		t.Fatalf("claim remembered port %d: %v", first.Port, err)
	}
	defer hog.Close()

	r.mu.Lock()
	r.block = false
	r.mu.Unlock()
	recovered := readPaths(t, p.next(TypePaths))
	if recovered.Unavailable != "" || len(recovered.Candidates) != 1 || recovered.Port == 0 || recovered.Port == first.Port {
		t.Fatalf("recovered paths stayed wedged on taken port %d: %+v", first.Port, recovered)
	}

	dc, err := dialDirect(t, recovered, []string{ALPN})
	if err != nil {
		t.Fatalf("dial recovered direct route on port %d: %v", recovered.Port, err)
	}
	direct := p.carry(dc)
	direct.send(TypeAttach, attachBody(recovered.Token))
	if m := p.next(TypeAttached); m.via != direct {
		t.Fatal("attached came on another transport")
	}
	dc.Close()

	// If listeners rebind onto a new port while the candidate list stays the same, watch must notify open sessions.
	r.d.mu.Lock()
	r.d.closeListenersLocked()
	hog2, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(recovered.Port)))
	r.d.mu.Unlock()
	if err != nil {
		t.Fatalf("claim second port %d: %v", recovered.Port, err)
	}
	defer hog2.Close()

	rebound := readPaths(t, p.next(TypePaths))
	if len(rebound.Candidates) != 1 || rebound.Port == 0 || rebound.Port == recovered.Port {
		t.Fatalf("rebound paths with unchanged candidates: %+v (prev port %d)", rebound, recovered.Port)
	}
}

func newDirectRefreshTest(t *testing.T) *Direct {
	t.Helper()
	d, err := NewDirect(nil)
	if err != nil {
		t.Fatal(err)
	}
	d.recheck = time.Hour
	return d
}

func refreshDirectForTest(d *Direct) {
	d.refreshMu.Lock()
	d.mu.Lock()
	stop := d.stop
	d.mu.Unlock()
	d.refresh(stop)
	d.refreshMu.Unlock()
}

func waitDirectRefreshSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A periodic probe owns refreshMu, not the packet and session state lock. While each system hook is gated, a real
// authenticated UDP packet is answered and the last session can leave. Releasing the late probe must not reopen the
// old generation, restore its cache, or log a listener; a later join starts cleanly.
func TestDirectRefreshProbesDoNotStallUDPOrShutdown(t *testing.T) {
	for _, probe := range []string{"blocked", "interfaces"} {
		t.Run(probe, func(t *testing.T) {
			d := newDirectRefreshTest(t)
			d.recheck = time.Millisecond
			started := make(chan struct{})
			release := make(chan struct{})
			var startOnce, releaseOnce sync.Once
			releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
			calls := 0
			gateSecond := func() {
				calls++
				if calls == 2 {
					startOnce.Do(func() { close(started) })
					<-release
				}
			}
			d.blocked = func() bool {
				if probe == "blocked" {
					gateSecond()
				}
				return false
			}
			d.interfaces = func() ([]Iface, error) {
				if probe == "interfaces" {
					gateSecond()
				}
				return nil, nil
			}
			d.pick = func([]Iface) []Candidate {
				return []Candidate{{Kind: "lan", Addr: "127.0.0.1", Prefix: 8}}
			}
			if probe == "blocked" {
				d.firewallEvery = 0
			} else {
				d.firewallEvery = time.Hour
			}
			var logMu sync.Mutex
			logs := 0
			d.logf = func(string, ...any) {
				logMu.Lock()
				logs++
				logMu.Unlock()
			}

			s := &Session{token: "probe-" + probe}
			paths := d.join(s)
			defer func() {
				releaseProbe()
				d.leave(s)
			}()
			if len(paths.Candidates) != 1 || paths.Port == 0 || paths.UDP != 1 {
				t.Fatalf("initial paths %+v", paths)
			}
			logMu.Lock()
			logsBeforeStaleProbe := logs
			logMu.Unlock()
			waitDirectRefreshSignal(t, started, "the gated periodic probe")
			if !d.mu.TryLock() {
				t.Fatal("the system probe still holds Direct.mu")
			}
			d.mu.Unlock()

			keys, err := newUDPKeys(make([]byte, udpKeyMaterial))
			if err != nil {
				t.Fatal(err)
			}
			id := [8]byte{0x0a, 0x1b, 0x2c, 0x3d, 0x4e, 0x5f, 0x60, 0x71}
			f := &udpFlow{id: id, d: d, s: s, keys: keys, challenges: map[string]uint64{},
				out: &udpSealer{aead: keys.toPhone, iv: keys.ivPhone, flow: id}}
			d.mu.Lock()
			udpConns := len(d.udpConns)
			if udpConns != 1 {
				d.mu.Unlock()
				t.Fatalf("got %d UDP sockets, want one", udpConns)
			}
			server := d.udpConns[0]
			d.flows[id] = f
			d.mu.Unlock()
			client, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			body := make([]byte, 1+udpHelloMin)
			body[0] = udpHello
			packet := sealUDP(keys.toNode, keys.ivNode, id, 0, body)
			if err := client.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := client.WriteToUDP(packet, server.LocalAddr().(*net.UDPAddr)); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, 2048)
			n, _, err := client.ReadFromUDP(buf)
			if err != nil {
				t.Fatalf("UDP receive stalled behind the %s probe: %v", probe, err)
			}
			_, pn, ok := udpHeader(buf[:n])
			if !ok {
				t.Fatalf("invalid UDP hello answer header %x", buf[:n])
			}
			answer, err := openUDP(keys.toPhone, keys.ivPhone, buf[:n], pn)
			if err != nil || len(answer) == 0 || answer[0] != udpHello {
				t.Fatalf("invalid UDP hello answer %x: %v", buf[:n], err)
			}

			left := make(chan struct{})
			go func() {
				d.leave(s)
				close(left)
			}()
			waitDirectRefreshSignal(t, left, "the last session to leave")
			releaseProbe()
			d.refreshMu.Lock()
			d.mu.Lock()
			listeners, udpConns, flows := len(d.listeners), len(d.udpConns), len(d.flows)
			cands, port, unavailable, stop, blockedAt := len(d.cands), d.port, d.unavailable, d.stop, d.blockedAt
			d.mu.Unlock()
			d.refreshMu.Unlock()
			logMu.Lock()
			logsAfterStaleProbe := logs
			logMu.Unlock()
			if listeners != 0 || udpConns != 0 || flows != 0 || cands != 0 || port != 0 || unavailable != "" || stop != nil || !blockedAt.IsZero() {
				t.Fatalf("late %s probe restored closed state: listeners=%d udp=%d flows=%d candidates=%d port=%d unavailable=%q stop=%v blockedAt=%v",
					probe, listeners, udpConns, flows, cands, port, unavailable, stop, blockedAt)
			}
			if logsAfterStaleProbe != logsBeforeStaleProbe {
				t.Fatalf("late %s probe logged %d messages, want none", probe, logsAfterStaleProbe-logsBeforeStaleProbe)
			}

			restarted := &Session{token: "restarted-" + probe}
			restartedPaths := d.join(restarted)
			defer d.leave(restarted)
			if len(restartedPaths.Candidates) != 1 || restartedPaths.Port == 0 || restartedPaths.UDP != 1 {
				t.Fatalf("restarted paths %+v", restartedPaths)
			}
			d.leave(restarted)
		})
	}
}

func directRefreshGoroutineID() string {
	buf := make([]byte, 64)
	header, _, _ := strings.Cut(string(buf[:runtime.Stack(buf, false)]), " [")
	return header
}

// directRefreshState is goroutine id's state, the bracketed part of its stack header ("select (durable), synctest
// bubble 1", "sync.Mutex.Lock, synctest bubble 1"), while it runs (*Direct).method; "" while it does not.
func directRefreshState(id, method string) string {
	buf := make([]byte, 1<<16)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	for _, g := range strings.Split(string(buf), "\n\n") {
		header, stack, _ := strings.Cut(g, "\n")
		if !strings.HasPrefix(header, id+" [") || !strings.Contains(stack, "(*Direct)."+method+"(") {
			continue
		}
		state, _, _ := strings.Cut(strings.TrimPrefix(header, id+" ["), "]")
		return state
	}
	return ""
}

// Concurrent watch triggers hold no state lock while waiting for refreshMu. The probe gate records that no two
// production refreshes overlap, and the second verdict is the last committed one rather than the older blocked answer.
func TestDirectConcurrentRefreshesAreSerialized(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := newDirectRefreshTest(t)
		stop := make(chan struct{})
		d.stop = stop
		d.recheck = time.Millisecond
		d.firewallEvery = 0
		d.interfaces = func() ([]Iface, error) { return nil, nil }
		secondCommitted := make(chan struct{})
		var commitOnce sync.Once
		d.pick = func([]Iface) []Candidate {
			commitOnce.Do(func() { close(secondCommitted) })
			return nil
		}
		started := make(chan int, 2)
		release := []chan bool{make(chan bool, 1), make(chan bool, 1)}
		var stopOnce sync.Once
		stopWatchers := func() {
			stopOnce.Do(func() {
				d.mu.Lock()
				close(stop)
				d.stop = nil
				d.mu.Unlock()
			})
		}
		defer func() {
			close(release[0])
			close(release[1])
			stopWatchers()
			d.mu.Lock()
			d.closeListenersLocked()
			d.mu.Unlock()
		}()
		var probeMu sync.Mutex
		calls, active, maxActive := 0, 0, 0
		d.blocked = func() bool {
			probeMu.Lock()
			n := calls
			calls++
			active++
			maxActive = max(maxActive, active)
			probeMu.Unlock()
			verdict := false
			if n < len(release) {
				started <- n
				verdict = <-release[n]
			}
			probeMu.Lock()
			active--
			probeMu.Unlock()
			return verdict
		}
		done := make(chan struct{}, 2)
		go func() {
			d.watch(stop)
			done <- struct{}{}
		}()
		select {
		case n := <-started:
			if n != 0 {
				t.Fatalf("first probe index %d", n)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the first watch probe")
		}
		secondID := make(chan string, 1)
		go func() {
			secondID <- directRefreshGoroutineID()
			d.watch(stop)
			done <- struct{}{}
		}()
		id := <-secondID
		// Let this exact watch reach its refreshMu wait; otherwise the test would not know which watch performs the second
		// probe. Its ticker runs on fake time, which moves only while every goroutine of the bubble waits durably, and a
		// mutex wait is not durable: fake time is advanced only while the watch waits durably (on its ticker), and the
		// test yields while it runs. Waiting on fake time while the watch sat on refreshMu never ended.
		waiting := false
		for range 10000 {
			state := directRefreshState(id, "watch")
			if strings.Contains(state, "sync.Mutex.Lock") {
				waiting = true
				break
			}
			if strings.Contains(state, "(durable)") {
				<-time.After(time.Millisecond)
			} else {
				runtime.Gosched()
			}
		}
		if !waiting {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			t.Fatalf("second watch %q did not reach refreshMu\n%s", id, buf[:n])
		}
		probeMu.Lock()
		blockedCalls, blockedMaxActive := calls, maxActive
		probeMu.Unlock()
		if blockedCalls != 1 || blockedMaxActive != 1 {
			t.Fatalf("before release: calls=%d maxActive=%d; the second watch was not serialized", blockedCalls, blockedMaxActive)
		}
		if !d.mu.TryLock() {
			t.Fatal("a watch waiting on refreshMu holds Direct.mu")
		}
		d.mu.Unlock()
		release[0] <- true
		select {
		case n := <-started:
			if n != 1 {
				t.Fatalf("second probe index %d", n)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the serialized second watch probe")
		}
		release[1] <- false
		waitDirectRefreshSignal(t, secondCommitted, "the second refresh to commit its unblocked state")
		stopWatchers()
		waitDirectRefreshSignal(t, done, "the first watch to finish")
		waitDirectRefreshSignal(t, done, "the second watch to finish")
		probeMu.Lock()
		gotCalls, gotMaxActive := calls, maxActive
		probeMu.Unlock()
		d.mu.Lock()
		blockedWas, unavailable := d.blockedWas, d.unavailable
		d.mu.Unlock()
		if gotCalls < 2 || gotMaxActive != 1 || blockedWas || unavailable != "" {
			t.Fatalf("calls=%d maxActive=%d blockedWas=%v unavailable=%q; production refreshes overlapped or the older result won",
				gotCalls, gotMaxActive, blockedWas, unavailable)
		}
	})
}

// The firewall answer retains its original timestamp and logs only on a transition. Aging the timestamp directly
// exercises expiry without sleeping; unblocked refreshes still enumerate interfaces every time.
func TestDirectRefreshFirewallCacheAndLogDebounce(t *testing.T) {
	d := newDirectRefreshTest(t)
	d.stop = make(chan struct{})
	d.firewallEvery = time.Hour
	verdicts := []bool{true, false, true}
	blockedCalls, interfacesCalls, firewallLogs := 0, 0, 0
	d.blocked = func() bool {
		n := min(blockedCalls, len(verdicts)-1)
		blockedCalls++
		return verdicts[n]
	}
	d.interfaces = func() ([]Iface, error) {
		interfacesCalls++
		return nil, nil
	}
	d.logf = func(msg string, _ ...any) {
		if msg == "screenlink: the firewall blocks incoming connections: no direct routes" {
			firewallLogs++
		}
	}
	refreshDirectForTest(d)
	cachedAt := d.blockedAt
	if blockedCalls != 1 || interfacesCalls != 0 || firewallLogs != 1 || d.unavailable != "firewall" {
		t.Fatalf("first blocked refresh: calls=%d interfaces=%d logs=%d unavailable=%q", blockedCalls, interfacesCalls, firewallLogs, d.unavailable)
	}
	refreshDirectForTest(d)
	if blockedCalls != 1 || interfacesCalls != 0 || firewallLogs != 1 || !d.blockedAt.Equal(cachedAt) {
		t.Fatalf("cached blocked refresh: calls=%d interfaces=%d logs=%d timestamp=%v, want %v", blockedCalls, interfacesCalls, firewallLogs, d.blockedAt, cachedAt)
	}
	d.blockedAt = time.Now().Add(-2 * time.Hour)
	refreshDirectForTest(d)
	unblockedAt := d.blockedAt
	if blockedCalls != 2 || interfacesCalls != 1 || firewallLogs != 1 || d.unavailable != "" {
		t.Fatalf("unblocked refresh: calls=%d interfaces=%d logs=%d unavailable=%q", blockedCalls, interfacesCalls, firewallLogs, d.unavailable)
	}
	refreshDirectForTest(d)
	if blockedCalls != 2 || interfacesCalls != 2 || !d.blockedAt.Equal(unblockedAt) {
		t.Fatalf("cached unblocked refresh: calls=%d interfaces=%d timestamp=%v, want %v", blockedCalls, interfacesCalls, d.blockedAt, unblockedAt)
	}
	d.blockedAt = time.Now().Add(-2 * time.Hour)
	refreshDirectForTest(d)
	blockedAgainAt := d.blockedAt
	refreshDirectForTest(d)
	if blockedCalls != 3 || interfacesCalls != 2 || firewallLogs != 2 || d.unavailable != "firewall" || !d.blockedAt.Equal(blockedAgainAt) {
		t.Fatalf("reblocked refresh: calls=%d interfaces=%d logs=%d unavailable=%q timestamp=%v, want %v",
			blockedCalls, interfacesCalls, firewallLogs, d.unavailable, d.blockedAt, blockedAgainAt)
	}
}

// When a candidate address cannot bind while another candidate succeeds, subsequent refreshes with the
// exact same interface candidate list must keep the working TCP listener and UDP socket intact instead
// of tearing down and rebinding them on every recheck tick.
func TestDirectRefreshSkipsRebindWhenPartialCandidatesUnchanged(t *testing.T) {
	d := newDirectRefreshTest(t)
	stop := make(chan struct{})
	d.stop = stop
	d.firewallEvery = time.Hour
	d.blocked = func() bool { return false }
	d.interfaces = func() ([]Iface, error) { return nil, nil }

	unbindable := net.IPv4(192, 0, 2, 1).String()
	want := []Candidate{
		{Kind: "lan", Addr: "127.0.0.1", Prefix: 8},
		{Kind: "tailscale", Addr: unbindable},
	}
	d.pick = func([]Iface) []Candidate { return append([]Candidate(nil), want...) }

	listenLogs := 0
	d.logf = func(msg string, _ ...any) {
		if strings.Contains(msg, "listening for direct routes") {
			listenLogs++
		}
	}
	defer func() {
		d.mu.Lock()
		d.closeListenersLocked()
		d.mu.Unlock()
	}()

	refreshDirectForTest(d)
	if len(d.listeners) != 1 || len(d.udpConns) != 1 || len(d.cands) != 1 || listenLogs != 1 {
		t.Fatalf("initial refresh: listeners=%d udp=%d cands=%d logs=%d", len(d.listeners), len(d.udpConns), len(d.cands), listenLogs)
	}
	firstTCP := d.listeners[0]
	firstUDP := d.udpConns[0]

	sink, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()

	// Unchanged candidates on the next tick must not tear down the healthy listener or UDP socket.
	refreshDirectForTest(d)
	if len(d.listeners) != 1 || d.listeners[0] != firstTCP {
		t.Fatalf("refresh tore down and rebound healthy TCP listener when candidates were unchanged")
	}
	if len(d.udpConns) != 1 || d.udpConns[0] != firstUDP {
		t.Fatalf("refresh tore down and rebound healthy UDP socket when candidates were unchanged")
	}
	if _, err := firstUDP.WriteToUDP([]byte{1}, sink.LocalAddr().(*net.UDPAddr)); err != nil {
		t.Fatalf("existing UDP socket was closed by unchanged refresh: %v", err)
	}
	if listenLogs != 1 {
		t.Fatalf("listen logs = %d after unchanged refresh, want 1", listenLogs)
	}

	// An actual change in the candidate list must still rebind.
	want = []Candidate{{Kind: "lan", Addr: "127.0.0.1", Prefix: 8}}
	refreshDirectForTest(d)
	if len(d.listeners) != 1 || d.listeners[0] == firstTCP || listenLogs != 2 {
		t.Fatalf("refresh after candidate change did not rebind: sameTCP=%v logs=%d", d.listeners[0] == firstTCP, listenLogs)
	}
}
