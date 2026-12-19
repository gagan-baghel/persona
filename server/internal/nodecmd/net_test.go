package nodecmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/netdiag"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/osproc"
)

// shortSockPath returns a unix socket path short enough for sun_path limits on Linux and macOS.
func shortSockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "pnet-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "node.sock")
}

// startFakeNodeSock serves a fake node.sock using handler for each accepted connection.
func startFakeNodeSock(t *testing.T, handler func(req nodeproto.NetSockRequest, c *net.UnixConn, rest *bufio.Reader)) (string, *atomic.Int32) {
	t.Helper()
	path := shortSockPath(t)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(uc *net.UnixConn) {
				defer wg.Done()
				defer uc.Close()
				calls.Add(1)
				br := bufio.NewReader(uc)
				line, err := br.ReadBytes('\n')
				if err != nil {
					return
				}
				var req nodeproto.NetSockRequest
				if err := json.Unmarshal(line, &req); err != nil {
					return
				}
				handler(req, uc, br)
			}(c.(*net.UnixConn))
		}
	}()
	return path, &calls
}

func writeSockReply(t *testing.T, w io.Writer, rep nodeproto.NetSockReply) {
	t.Helper()
	b, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(append(b, '\n')); err != nil {
		t.Errorf("write sock reply: %v", err)
	}
}

func testNetEnv(sockPath, dataDir string, stdin io.Reader, stdout, stderr io.Writer) netEnv {
	return netEnv{
		prog:          "persona-node",
		stdin:         stdin,
		stdout:        stdout,
		stderr:        stderr,
		socketPath:    func() string { return sockPath },
		dataDir:       func() (string, error) { return dataDir, nil },
		checkSameUser: func(context.Context, net.Conn) error { return nil },
		canCheckUser:  true,
		dialTimeout:   5 * time.Second,
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// --- Usage and argument parsing -----------------------------------------------------------------------------------

func TestNetUsageListsAllSubcommands(t *testing.T) {
	usage := Usage()
	for _, sub := range []string{"net ls", "net expose", "net ssh-proxy", "net forward", "net socks", "net audit"} {
		if !strings.Contains(usage, sub) {
			t.Errorf("Usage() missing %q:\n%s", sub, usage)
		}
	}

	var stdout, stderr bytes.Buffer
	env := testNetEnv("", "", strings.NewReader(""), &stdout, &stderr)

	if code := runNet(t.Context(), env, nil); code != 2 || !strings.Contains(stderr.String(), "persona-node net ssh-proxy") {
		t.Fatalf("no args: code=%d stderr=%q", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"--help"}); code != 0 || !strings.Contains(stdout.String(), "persona-node net socks") || stderr.Len() != 0 {
		t.Fatalf("--help: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"unknown"}); code != 2 || !strings.Contains(stderr.String(), "unknown subcommand") {
		t.Fatalf("unknown: code=%d stderr=%q", code, stderr.String())
	}
	for _, sub := range []string{"ls", "expose", "ssh-proxy", "forward", "socks", "audit"} {
		stdout.Reset()
		stderr.Reset()
		if code := runNet(t.Context(), env, []string{sub, "--help"}); code != 0 || !strings.Contains(stdout.String(), "persona-node net "+sub) || stderr.Len() != 0 {
			t.Errorf("%s --help: code=%d stdout=%q stderr=%q", sub, code, stdout.String(), stderr.String())
		}
	}
}

func TestParseNetSSHProxyArgs(t *testing.T) {
	good := []struct {
		args        []string
		wantMachine nodeproto.NetMachineID
		wantPort    int
	}{
		{[]string{"box"}, "box", 22},
		{[]string{"box.persona"}, "box", 22},
		{[]string{"BOX.PERSONA"}, "box", 22},
		{[]string{"Box-1_a.Persona", "2222"}, "box-1_a", 2222},
		{[]string{"lab", "1"}, "lab", 1},
		{[]string{"lab", "65535"}, "lab", 65535},
	}
	for _, tc := range good {
		m, p, help, err := parseNetSSHProxyArgs(tc.args)
		if err != nil || help || m != tc.wantMachine || p != tc.wantPort {
			t.Errorf("parseNetSSHProxyArgs(%q) = (%q, %d, %v, %v), want (%q, %d, false, nil)",
				tc.args, m, p, help, err, tc.wantMachine, tc.wantPort)
		}
	}

	bad := [][]string{
		nil,
		{".persona"},
		{"box", "0"},
		{"box", "65536"},
		{"box", "-1"},
		{"box", "ssh"},
		{"box", "22", "extra"},
		{"--unknown"},
		{"box name"},
	}
	for _, args := range bad {
		if _, _, _, err := parseNetSSHProxyArgs(args); err == nil {
			t.Errorf("parseNetSSHProxyArgs(%q) succeeded, want error", args)
		}
	}
}

func TestParseNetForwardArgs(t *testing.T) {
	good := []struct {
		args        []string
		wantMachine nodeproto.NetMachineID
		wantPort    int
		wantNet     string
		wantAddr    string
	}{
		{[]string{"box:8080", "--listen", "127.0.0.1:8080"}, "box", 8080, "tcp4", "127.0.0.1:8080"},
		{[]string{"--listen", "[::1]:9000", "BOX.PERSONA:443"}, "box", 443, "tcp6", "[::1]:9000"},
		{[]string{"lab.persona:5432", "--listen=localhost:15432"}, "lab", 5432, "tcp4", "127.0.0.1:15432"},
	}
	for _, tc := range good {
		m, p, netw, addr, help, err := parseNetForwardArgs(tc.args)
		if err != nil || help || m != tc.wantMachine || p != tc.wantPort || netw != tc.wantNet || addr != tc.wantAddr {
			t.Errorf("parseNetForwardArgs(%q) = (%q, %d, %q, %q, %v, %v)", tc.args, m, p, netw, addr, help, err)
		}
	}

	bad := [][]string{
		nil,
		{"box:8080"}, // missing --listen
		{"--listen", "127.0.0.1:8080"},
		{"box:8080", "--listen", "0.0.0.0:8080"},
		{"box:8080", "--listen", "[::]:8080"},
		{"box:8080", "--listen", "192.0.2.1:8080"},
		{"box:8080", "--listen", netip.AddrFrom4([4]byte{192, 168, 1, 2}).String() + ":8080"},
		{"box:8080", "--listen", "example.com:8080"},
		{"box", "--listen", "127.0.0.1:8080"},
		{"box:0", "--listen", "127.0.0.1:8080"},
		{"box:8080", "--listen"},
		{"box:8080", "--listen", "127.0.0.1:8080", "--listen", "127.0.0.1:8081"},
		{"box:8080", "extra", "--listen", "127.0.0.1:8080"},
	}
	for _, args := range bad {
		if _, _, _, _, _, err := parseNetForwardArgs(args); err == nil {
			t.Errorf("parseNetForwardArgs(%q) succeeded, want error", args)
		}
	}
}

func TestParseNetExposeAndAuditArgs(t *testing.T) {
	adds, removes, help, err := parseNetExposeArgs([]string{"22", "8080", "--remove", "3000", "4000"})
	if err != nil || help || !slices.Equal(adds, []int{22, 8080}) || !slices.Equal(removes, []int{3000, 4000}) {
		t.Fatalf("expose mixed: adds=%v removes=%v help=%v err=%v", adds, removes, help, err)
	}
	adds, removes, help, err = parseNetExposeArgs([]string{"--remove=22", "--remove", "8080"})
	if err != nil || help || len(adds) != 0 || !slices.Equal(removes, []int{22, 8080}) {
		t.Fatalf("expose removes: adds=%v removes=%v help=%v err=%v", adds, removes, help, err)
	}
	for _, bad := range [][]string{{"--remove"}, {"--remove="}, {"--remove", "--remove", "22"}, {"0"}, {"65536"}, {"abc"}, {"--bad"}} {
		if _, _, _, err := parseNetExposeArgs(bad); err == nil {
			t.Errorf("parseNetExposeArgs(%q) succeeded, want error", bad)
		}
	}

	if lim, help, err := parseNetAuditArgs(nil); err != nil || help || lim != 0 {
		t.Fatalf("audit empty: lim=%d help=%v err=%v", lim, help, err)
	}
	if lim, help, err := parseNetAuditArgs([]string{"--limit", "25"}); err != nil || help || lim != 25 {
		t.Fatalf("audit --limit 25: lim=%d help=%v err=%v", lim, help, err)
	}
	if lim, help, err := parseNetAuditArgs([]string{"--limit=500"}); err != nil || help || lim != 500 {
		t.Fatalf("audit --limit=500: lim=%d help=%v err=%v", lim, help, err)
	}
	for _, bad := range [][]string{{"--limit"}, {"--limit", "0"}, {"--limit", "501"}, {"--limit", "-1"}, {"--limit", "x"}, {"extra"}} {
		if _, _, err := parseNetAuditArgs(bad); err == nil {
			t.Errorf("parseNetAuditArgs(%q) succeeded, want error", bad)
		}
	}
}

// --- Listen addresses and same-user peer verification -------------------------------------------------------------

func TestParseLoopbackListenAddr(t *testing.T) {
	accepted := []struct {
		raw      string
		wantNet  string
		wantAddr string
	}{
		{"127.0.0.1:1", "tcp4", "127.0.0.1:1"},
		{"[::1]:1", "tcp6", "[::1]:1"},
		{"localhost:1", "tcp4", "127.0.0.1:1"},
		{"LOCALHOST:1080", "tcp4", "127.0.0.1:1080"},
		{"127.0.0.1:0", "tcp4", "127.0.0.1:0"},
		{"[::1]:0", "tcp6", "[::1]:0"},
	}
	for _, tc := range accepted {
		gotNet, gotAddr, err := parseLoopbackListenAddr(tc.raw)
		if err != nil || gotNet != tc.wantNet || gotAddr != tc.wantAddr {
			t.Errorf("parseLoopbackListenAddr(%q) = (%q, %q, %v), want (%q, %q, nil)",
				tc.raw, gotNet, gotAddr, err, tc.wantNet, tc.wantAddr)
		}
	}

	refused := []string{
		"0.0.0.0:1",
		"[::]:1",
		"192.0.2.1:1",
		netip.AddrFrom4([4]byte{192, 168, 1, 2}).String() + ":1",
		"example.com:1",
		":1",
		"127.0.0.2:1",
		"[::ffff:127.0.0.1]:1",
		"127.0.0.1:65536",
		"127.0.0.1:-1",
		"127.0.0.1:http",
		"127.0.0.1",
		"[fe80::1%eth0]:1",
	}
	for _, raw := range refused {
		if netw, addr, err := parseLoopbackListenAddr(raw); err == nil {
			t.Errorf("parseLoopbackListenAddr(%q) = (%q, %q), want error", raw, netw, addr)
		}
	}
}

func TestCheckProcNetSameUserFixtures(t *testing.T) {
	// 127.0.0.1 = 0100007F; client port 54321 = 0xD431; listen port 1080 = 0x0438.
	const tcp4Header = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	const tcp6Header = "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"

	client4 := netip.MustParseAddrPort("127.0.0.1:54321")
	listen4 := netip.MustParseAddrPort("127.0.0.1:1080")

	// Server's own accepted end (local=listen, rem=client) has uid 1000; must NEVER satisfy the client check alone.
	serverRow4 := "   0: 0100007F:0438 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 11111 1 0000000000000000\n"
	clientOwn4 := "   1: 0100007F:D431 0100007F:0438 01 00000000:00000000 00:00000000 00000000  1000        0 22222 1 0000000000000000\n"
	clientOther4 := "   1: 0100007F:D431 0100007F:0438 01 00000000:00000000 00:00000000 00000000  2000        0 22222 1 0000000000000000\n"
	clientListenState := "   1: 0100007F:D431 0100007F:0438 0A 00000000:00000000 00:00000000 00000000  1000        0 22222 1 0000000000000000\n"

	if err := checkProcNetSameUser(tcp4Header+serverRow4+clientOwn4, tcp6Header, client4, listen4, 1000); err != nil {
		t.Errorf("IPv4 own uid refused: %v", err)
	}
	if err := checkProcNetSameUser(tcp4Header+serverRow4+clientOther4, tcp6Header, client4, listen4, 1000); err == nil {
		t.Errorf("IPv4 another uid accepted")
	}
	if err := checkProcNetSameUser(tcp4Header+serverRow4, tcp6Header, client4, listen4, 1000); err == nil {
		t.Errorf("IPv4 missing client row (only server row present) accepted")
	}
	if err := checkProcNetSameUser(tcp4Header+clientListenState, tcp6Header, client4, listen4, 1000); err == nil {
		t.Errorf("IPv4 non-ESTABLISHED state accepted")
	}

	// IPv6 ::1 = 00000000000000000000000001000000.
	client6 := netip.MustParseAddrPort("[::1]:54321")
	listen6 := netip.MustParseAddrPort("[::1]:1080")
	serverRow6 := "   0: 00000000000000000000000001000000:0438 00000000000000000000000001000000:D431 01 00000000:00000000 00:00000000 00000000  1000        0 33333 1 0\n"
	clientOwn6 := "   1: 00000000000000000000000001000000:D431 00000000000000000000000001000000:0438 01 00000000:00000000 00:00000000 00000000  1000        0 44444 1 0\n"
	clientOther6 := "   1: 00000000000000000000000001000000:D431 00000000000000000000000001000000:0438 01 00000000:00000000 00:00000000 00000000  9999        0 44444 1 0\n"

	if err := checkProcNetSameUser(tcp4Header, tcp6Header+serverRow6+clientOwn6, client6, listen6, 1000); err != nil {
		t.Errorf("IPv6 own uid refused: %v", err)
	}
	if err := checkProcNetSameUser(tcp4Header, tcp6Header+serverRow6+clientOther6, client6, listen6, 1000); err == nil {
		t.Errorf("IPv6 another uid accepted")
	}
	if err := checkProcNetSameUser(tcp4Header, tcp6Header+serverRow6, client6, listen6, 1000); err == nil {
		t.Errorf("IPv6 missing client row accepted")
	}

	// IPv4-mapped IPv6 (::ffff:127.0.0.1 = 0000000000000000FFFF00000100007F) in tcp6 matches IPv4 client/listen.
	clientMapped := "   2: 0000000000000000FFFF00000100007F:D431 0000000000000000FFFF00000100007F:0438 01 00000000:00000000 00:00000000 00000000  1000        0 55555 1 0\n"
	if err := checkProcNetSameUser(tcp4Header, tcp6Header+clientMapped, client4, listen4, 1000); err != nil {
		t.Errorf("IPv4-mapped IPv6 own uid refused: %v", err)
	}
}

func TestLsofHasPeerFixtures(t *testing.T) {
	client4 := netip.MustParseAddrPort("127.0.0.1:54321")
	listen4 := netip.MustParseAddrPort("127.0.0.1:1080")
	client6 := netip.MustParseAddrPort("[::1]:54321")
	listen6 := netip.MustParseAddrPort("[::1]:1080")

	ownV4 := "p1234\nf5\nn127.0.0.1:1080->127.0.0.1:54321\np5678\nf3\nn127.0.0.1:54321->127.0.0.1:1080\n"
	onlyServerV4 := "p1234\nf5\nn127.0.0.1:1080->127.0.0.1:54321\n"
	ownV6 := "p5678\nf3\nn[::1]:54321->[::1]:1080\n"
	ownMapped := "p5678\nf3\nn[::ffff:127.0.0.1]:54321->[::ffff:127.0.0.1]:1080\n"

	if !lsofHasPeer(ownV4, client4, listen4) {
		t.Errorf("lsof IPv4 own peer refused")
	}
	if lsofHasPeer(onlyServerV4, client4, listen4) {
		t.Errorf("lsof with only server side accepted")
	}
	if lsofHasPeer("", client4, listen4) {
		t.Errorf("lsof empty output accepted")
	}
	if !lsofHasPeer(ownV6, client6, listen6) {
		t.Errorf("lsof IPv6 own peer refused")
	}
	if !lsofHasPeer(ownMapped, client4, listen4) {
		t.Errorf("lsof IPv4-mapped IPv6 own peer refused")
	}
}

func TestCheckSameUserPeerLiveLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux /proc/net/tcp live test")
	}
	ln, err := osproc.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			accepted <- c
		}
	}()
	cli, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	srv := <-accepted
	defer srv.Close()

	if err := checkSameUserPeer(t.Context(), srv); err != nil {
		t.Fatalf("live same-user check on 127.0.0.1 failed: %v", err)
	}
}

func TestForwardAndSOCKSRefuseUnsupportedPlatform(t *testing.T) {
	var stdout, stderr bytes.Buffer
	env := testNetEnv("", "", strings.NewReader(""), &stdout, &stderr)
	env.canCheckUser = false

	if code := runNet(t.Context(), env, []string{"forward", "box:22", "--listen", "127.0.0.1:0"}); code != 1 || !strings.Contains(stderr.String(), "same-user") {
		t.Fatalf("forward unsupported: code=%d stderr=%q", code, stderr.String())
	}
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"socks", "--listen", "127.0.0.1:0"}); code != 1 || !strings.Contains(stderr.String(), "same-user") {
		t.Fatalf("socks unsupported: code=%d stderr=%q", code, stderr.String())
	}
}

// --- SOCKS5 server ------------------------------------------------------------------------------------------------

func startTestSOCKS(t *testing.T, sockPath string, checkUser func(context.Context, net.Conn) error) (addr string, stderr *lockedBuffer) {
	t.Helper()
	stderr = &lockedBuffer{}
	var stdout lockedBuffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, stderr)
	if checkUser != nil {
		env.checkSameUser = checkUser
	}
	ready := make(chan string, 1)
	env.onListen = func(a net.Addr) { ready <- a.String() }

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() {
		done <- runNet(ctx, env, []string{"socks", "--listen", "127.0.0.1:0"})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return <-ready, stderr
}

func socksHandshakeNoAuth(t *testing.T, c net.Conn) {
	t.Helper()
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		t.Fatal(err)
	}
	var rep [2]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatal(err)
	}
	if rep != [2]byte{0x05, 0x00} {
		t.Fatalf("greeting reply = %x, want 0500", rep)
	}
}

func buildSOCKS5DomainReq(cmd byte, host string, port uint16) []byte {
	b := make([]byte, 0, 4+1+len(host)+2)
	b = append(b, 0x05, cmd, 0x00, 0x03, byte(len(host)))
	b = append(b, host...)
	b = binary.BigEndian.AppendUint16(b, port)
	return b
}

func TestNetSOCKSRefusalsWithoutContactingNode(t *testing.T) {
	sockPath, calls := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		t.Errorf("unexpected contact to node.sock: %+v", req)
		writeSockReply(t, c, nodeproto.NetSockReply{OK: false, Error: &nodeproto.NetFailure{Code: nodeproto.NetCodeFailed, Message: "unexpected"}})
	})
	addr, _ := startTestSOCKS(t, sockPath, nil)

	// 1. Greeting without no-auth (0x00) -> 05 FF and close.
	for _, greeting := range [][]byte{{0x05, 0x01, 0x02}, {0x05, 0x00}} {
		c, err := net.Dial("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		_, _ = c.Write(greeting)
		var rep [2]byte
		if _, err := io.ReadFull(c, rep[:]); err != nil {
			t.Fatalf("greeting %x: read reply: %v", greeting, err)
		}
		if rep != [2]byte{0x05, 0xFF} {
			t.Errorf("greeting %x: reply = %x, want 05ff", greeting, rep)
		}
		_ = c.Close()
	}

	// 2. Request-level local refusals: BIND/UDP -> 0x07, IPv4/IPv6 -> 0x08, non-.persona / invalid -> 0x02.
	ipv4Req := []byte{0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, 0x00, 0x16}
	ipv6Req := append([]byte{0x05, 0x01, 0x00, 0x04}, append(net.IPv6loopback, 0x00, 0x16)...)
	udpReq := []byte{0x05, 0x03, 0x00, 0x01, 0, 0, 0, 0, 0, 0}

	cases := []struct {
		name    string
		req     []byte
		wantRep byte
	}{
		{"BIND domain", buildSOCKS5DomainReq(0x02, "box.persona", 22), 0x07},
		{"UDP ASSOCIATE", udpReq, 0x07},
		{"IPv4", ipv4Req, 0x08},
		{"IPv6", ipv6Req, 0x08},
		{"example.com", buildSOCKS5DomainReq(0x01, "example.com", 80), 0x02},
		{"box.persona.evil", buildSOCKS5DomainReq(0x01, "box.persona.evil", 80), 0x02},
		{"a.b.persona", buildSOCKS5DomainReq(0x01, "a.b.persona", 80), 0x02},
		{"empty label .persona", buildSOCKS5DomainReq(0x01, ".persona", 80), 0x02},
		{"port 0", buildSOCKS5DomainReq(0x01, "box.persona", 0), 0x02},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := net.Dial("tcp4", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			socksHandshakeNoAuth(t, c)
			if _, err := c.Write(tc.req); err != nil {
				t.Fatal(err)
			}
			var rep [10]byte
			if _, err := io.ReadFull(c, rep[:]); err != nil {
				t.Fatalf("read reply: %v", err)
			}
			if rep[0] != 0x05 || rep[1] != tc.wantRep {
				t.Fatalf("reply = %x, want ver=05 rep=%02x", rep, tc.wantRep)
			}
		})
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("fake node was contacted %d times for locally-refused SOCKS5 requests", got)
	}
}

func TestNetSOCKSRefusalCodeMapping(t *testing.T) {
	cases := []struct {
		code    nodeproto.NetCode
		wantRep byte
	}{
		{nodeproto.NetCodeNotExposed, 0x02},
		{nodeproto.NetCodeWork, 0x02}, // no longer produced (#18462); an older manager may still send it
		{nodeproto.NetCodePending, 0x02},
		{nodeproto.NetCodeSameComputer, 0x02},
		{nodeproto.NetCodeLimit, 0x02},
		{nodeproto.NetCodeBadRequest, 0x02},
		{nodeproto.NetCodeOffline, 0x04},
		{nodeproto.NetCodeUnknownMachine, 0x04},
		{nodeproto.NetCodePortClosed, 0x05},
		{nodeproto.NetCodeOutdated, 0x01},
		{nodeproto.NetCodeFailed, 0x01},
	}

	var mu sync.Mutex
	var nextCode nodeproto.NetCode
	var lastReq nodeproto.NetSockRequest
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		mu.Lock()
		code := nextCode
		lastReq = req
		mu.Unlock()
		writeSockReply(t, c, nodeproto.NetSockReply{
			OK:    false,
			Error: &nodeproto.NetFailure{Code: code, Message: "refused for test"},
		})
	})
	addr, _ := startTestSOCKS(t, sockPath, nil)

	for _, tc := range cases {
		t.Run(string(tc.code), func(t *testing.T) {
			mu.Lock()
			nextCode = tc.code
			mu.Unlock()

			c, err := net.Dial("tcp4", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			socksHandshakeNoAuth(t, c)
			if _, err := c.Write(buildSOCKS5DomainReq(0x01, "BOX.PERSONA", 22)); err != nil {
				t.Fatal(err)
			}
			var rep [10]byte
			if _, err := io.ReadFull(c, rep[:]); err != nil {
				t.Fatal(err)
			}
			if rep[0] != 0x05 || rep[1] != tc.wantRep {
				t.Fatalf("code %s: SOCKS5 reply = %x, want rep=%02x", tc.code, rep, tc.wantRep)
			}
			mu.Lock()
			gotReq := lastReq
			mu.Unlock()
			wantReq := nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 22, Via: nodeproto.NetViaSOCKS}
			if gotReq != wantReq {
				t.Fatalf("node request = %+v, want %+v", gotReq, wantReq)
			}
		})
	}
}

func TestNetSOCKSSuccessPumpsWithHalfClose(t *testing.T) {
	reqCh := make(chan nodeproto.NetSockRequest, 1)
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, br *bufio.Reader) {
		reqCh <- req
		// Pipeline initial tunnel bytes right after the JSON reply line to prove buffered bytes are preserved.
		_, _ = io.WriteString(c, `{"ok":true}`+"\n"+"banner:")
		got, err := io.ReadAll(br)
		if err != nil {
			t.Errorf("node read tunnel: %v", err)
			return
		}
		_, _ = io.WriteString(c, "echo:"+string(got))
		_ = c.CloseWrite()
	})
	addr, _ := startTestSOCKS(t, sockPath, nil)

	c, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))

	// Offer both method 0x02 and 0x00; server must select 0x00.
	if _, err := c.Write([]byte{0x05, 0x02, 0x02, 0x00}); err != nil {
		t.Fatal(err)
	}
	var mrep [2]byte
	if _, err := io.ReadFull(c, mrep[:]); err != nil {
		t.Fatal(err)
	}
	if mrep != [2]byte{0x05, 0x00} {
		t.Fatalf("method reply = %x, want 0500", mrep)
	}
	if _, err := c.Write(buildSOCKS5DomainReq(0x01, "box.persona", 22)); err != nil {
		t.Fatal(err)
	}
	var rep [10]byte
	if _, err := io.ReadFull(c, rep[:]); err != nil {
		t.Fatal(err)
	}
	wantRep := [10]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}
	if rep != wantRep {
		t.Fatalf("connect reply = %x, want %x", rep, wantRep)
	}

	// Send payload and half-close client write side; server must still deliver full reply after seeing EOF.
	if _, err := io.WriteString(c, "hello-socks"); err != nil {
		t.Fatal(err)
	}
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "banner:echo:hello-socks" {
		t.Fatalf("tunnel payload = %q, want %q", got, "banner:echo:hello-socks")
	}

	gotReq := <-reqCh
	wantReq := nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 22, Via: nodeproto.NetViaSOCKS}
	if gotReq != wantReq {
		t.Fatalf("node request = %+v, want %+v", gotReq, wantReq)
	}
}

func TestNetSOCKSRefusesOtherUserWithoutContactingNode(t *testing.T) {
	sockPath, calls := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		t.Errorf("unexpected contact to node.sock: %+v", req)
	})
	addr, stderr := startTestSOCKS(t, sockPath, func(context.Context, net.Conn) error {
		return errors.New("peer socket belongs to uid 2000, not 1000")
	})

	c, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = c.Write([]byte{0x05, 0x01, 0x00})
	buf, _ := io.ReadAll(c)
	if len(buf) != 0 {
		t.Fatalf("expected immediate close for rejected user, got %x", buf)
	}
	if calls.Load() != 0 {
		t.Fatalf("node contacted %d times for rejected user", calls.Load())
	}
	if !strings.Contains(stderr.String(), "refused connection") {
		t.Errorf("stderr %q does not log refused connection", stderr.String())
	}
}

// --- ssh-proxy ----------------------------------------------------------------------------------------------------

func TestNetSSHProxyHalfCloseAndReplyOrdering(t *testing.T) {
	reqCh := make(chan nodeproto.NetSockRequest, 1)
	allowReply := make(chan struct{})
	preReplyBytes := make(chan int, 1)

	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, br *bufio.Reader) {
		reqCh <- req
		<-allowReply
		// Nothing may have arrived on the socket before we write the reply line.
		preReplyBytes <- br.Buffered()
		_, _ = io.WriteString(c, `{"ok":true}`+"\n"+"SSH-2.0-test\n")
		got, err := io.ReadAll(br)
		if err != nil {
			t.Errorf("fake node read stdin: %v", err)
			return
		}
		_, _ = io.WriteString(c, "after-eof:"+string(got))
		_ = c.CloseWrite()
	})

	// Stdin already holds data before the reply arrives; ssh-proxy must NOT write it before reading {"ok":true}.
	var stdout, stderr bytes.Buffer
	env := testNetEnv(sockPath, "", strings.NewReader("client-payload"), &stdout, &stderr)

	done := make(chan int, 1)
	go func() {
		done <- runNet(t.Context(), env, []string{"ssh-proxy", "BOX.PERSONA"})
	}()

	gotReq := <-reqCh
	wantReq := nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 22, Via: nodeproto.NetViaSSHProxy}
	if gotReq != wantReq {
		t.Fatalf("ssh-proxy request = %+v, want %+v", gotReq, wantReq)
	}
	close(allowReply)
	if buffered := <-preReplyBytes; buffered != 0 {
		t.Fatalf("ssh-proxy sent %d tunnel bytes before reading reply line", buffered)
	}

	if code := <-done; code != 0 {
		t.Fatalf("ssh-proxy exit=%d stderr=%q", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("ssh-proxy unexpected stderr=%q", stderr.String())
	}
	if stdout.String() != "SSH-2.0-test\nafter-eof:client-payload" {
		t.Fatalf("ssh-proxy stdout=%q, want %q", stdout.String(), "SSH-2.0-test\nafter-eof:client-payload")
	}
}

func TestNetSSHProxyExitsWhenSocketClosesWhileStdinOpen(t *testing.T) {
	sockPath, _ := startFakeNodeSock(t, func(_ nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		_, _ = io.WriteString(c, `{"ok":true}`+"\n"+"done-from-remote")
		_ = c.CloseWrite()
	})

	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()
	var stdout, stderr bytes.Buffer
	env := testNetEnv(sockPath, "", pr, &stdout, &stderr)

	code := runNet(t.Context(), env, []string{"ssh-proxy", "box", "2222"})
	if code != 0 || stdout.String() != "done-from-remote" || stderr.Len() != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestNetSSHProxyRefusalPrintsManagerMessageAndExits1(t *testing.T) {
	sockPath, _ := startFakeNodeSock(t, func(_ nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		writeSockReply(t, c, nodeproto.NetSockReply{
			OK:    false,
			Error: &nodeproto.NetFailure{Code: nodeproto.NetCodePending, Message: "Lab is waiting to be confirmed and cannot open tunnels."},
		})
	})

	var stdout, stderr bytes.Buffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)

	code := runNet(t.Context(), env, []string{"ssh-proxy", "box.persona"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	wantErr := "persona-node net: Lab is waiting to be confirmed and cannot open tunnels. (net_pending)\n"
	if stderr.String() != wantErr {
		t.Fatalf("stderr = %q, want %q", stderr.String(), wantErr)
	}
}

// --- forward ------------------------------------------------------------------------------------------------------

func TestNetForwardRefusalThenSuccessWithHalfClose(t *testing.T) {
	var attempt atomic.Int32
	reqCh := make(chan nodeproto.NetSockRequest, 2)
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, br *bufio.Reader) {
		reqCh <- req
		if attempt.Add(1) == 1 {
			writeSockReply(t, c, nodeproto.NetSockReply{
				OK:    false,
				Error: &nodeproto.NetFailure{Code: nodeproto.NetCodeNotExposed, Message: "Port 8080 is not exposed on box."},
			})
			return
		}
		_, _ = io.WriteString(c, `{"ok":true}`+"\n")
		got, _ := io.ReadAll(br)
		_, _ = io.WriteString(c, "fwd:"+string(got))
		_ = c.CloseWrite()
	})

	var userReject atomic.Bool
	var stdout, stderr lockedBuffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)
	env.checkSameUser = func(context.Context, net.Conn) error {
		if userReject.Load() {
			return errors.New("other user")
		}
		return nil
	}
	ready := make(chan string, 1)
	env.onListen = func(a net.Addr) { ready <- a.String() }

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() {
		done <- runNet(ctx, env, []string{"forward", "box.persona:8080", "--listen", "127.0.0.1:0"})
	}()
	addr := <-ready

	// 1. Connection refused by manager: closes only that connection and keeps listening.
	c1, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	_ = c1.SetDeadline(time.Now().Add(5 * time.Second))
	b1, _ := io.ReadAll(c1)
	_ = c1.Close()
	if len(b1) != 0 {
		t.Fatalf("refused forward got bytes %q", b1)
	}
	if r1 := <-reqCh; r1 != (nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 8080, Via: nodeproto.NetViaForward}) {
		t.Fatalf("req1 = %+v", r1)
	}

	// 2. Connection refused by same-user check: never hits node.sock, listener stays alive.
	userReject.Store(true)
	c2, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	_ = c2.SetDeadline(time.Now().Add(5 * time.Second))
	b2, _ := io.ReadAll(c2)
	_ = c2.Close()
	if len(b2) != 0 {
		t.Fatalf("same-user rejected forward got bytes %q", b2)
	}
	userReject.Store(false)

	// 3. Accepted connection pumps both ways with half-close.
	c3, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c3.Close()
	_ = c3.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c3, "ping"); err != nil {
		t.Fatal(err)
	}
	if err := c3.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	b3, err := io.ReadAll(c3)
	if err != nil {
		t.Fatal(err)
	}
	if string(b3) != "fwd:ping" {
		t.Fatalf("forward reply = %q, want %q", b3, "fwd:ping")
	}
	if r2 := <-reqCh; r2 != (nodeproto.NetSockRequest{Kind: nodeproto.SockNetDial, Machine: "box", Port: 8080, Via: nodeproto.NetViaForward}) {
		t.Fatalf("req2 = %+v", r2)
	}

	cancel()
	if code := <-done; code != 0 {
		t.Fatalf("forward exit=%d stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "net_not_exposed") {
		t.Errorf("stderr missing manager refusal log:\n%s", stderr.String())
	}
}

// --- expose -------------------------------------------------------------------------------------------------------

func TestNetExposeAddRemoveListWithTempHome(t *testing.T) {
	dataDir := t.TempDir()
	missingSock := filepath.Join(t.TempDir(), "missing.sock")

	// 1. Empty list when no file exists yet.
	var stdout, stderr bytes.Buffer
	env := testNetEnv(missingSock, dataDir, strings.NewReader(""), &stdout, &stderr)
	if code := runNet(t.Context(), env, []string{"expose"}); code != 0 || strings.TrimSpace(stdout.String()) != "no ports exposed" {
		t.Fatalf("empty expose: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// 2. Add ports while node is stopped: file saved, clear notice on stderr, list on stdout, exit 0.
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"expose", "8080", "22", "22"}); code != 0 {
		t.Fatalf("expose add stopped: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "22\n8080\n" {
		t.Fatalf("stdout = %q, want %q", stdout.String(), "22\n8080\n")
	}
	if !strings.Contains(stderr.String(), "saved") || !strings.Contains(stderr.String(), "when it starts") {
		t.Fatalf("stderr = %q, want offline saved notice", stderr.String())
	}
	saved, err := netdiag.LoadNetExpose(netdiag.NetExposePath(dataDir))
	if err != nil || !slices.Equal(saved, []int{22, 8080}) {
		t.Fatalf("LoadNetExpose = %v, %v; want [22 8080]", saved, err)
	}

	// 3. List without arguments prints the saved ports without touching node.sock.
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"expose"}); code != 0 || stdout.String() != "22\n8080\n" || stderr.Len() != 0 {
		t.Fatalf("expose list: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}

	// 4. With a running fake node: add + remove (including a port not listed) notifies node.sock with SockNetExpose.
	var notified atomic.Int32
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		if req.Kind != nodeproto.SockNetExpose {
			t.Errorf("expected SockNetExpose, got %+v", req)
		}
		notified.Add(1)
		ports, err := netdiag.LoadNetExpose(netdiag.NetExposePath(dataDir))
		if err != nil {
			t.Errorf("fake node LoadNetExpose: %v", err)
		}
		writeSockReply(t, c, nodeproto.NetSockReply{OK: true, Exposed: &nodeproto.NetExposed{Ports: ports}})
	})
	env.socketPath = func() string { return sockPath }

	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"expose", "3000", "--remove", "8080", "9999"}); code != 0 {
		t.Fatalf("expose add+remove: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "22\n3000\n" || stderr.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if notified.Load() != 1 {
		t.Fatalf("notified = %d, want 1", notified.Load())
	}

	// 5. Removing all remaining ports prints "no ports exposed".
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"expose", "--remove", "22", "3000"}); code != 0 {
		t.Fatalf("expose remove all: code=%d stderr=%q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "no ports exposed" {
		t.Fatalf("stdout=%q, want no ports exposed", stdout.String())
	}

	// 6. Standby node returning {"away":true} is treated as no node answered (saved & exit 0).
	awaySock, _ := startFakeNodeSock(t, func(_ nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		_, _ = io.WriteString(c, `{"away":true}`+"\n")
	})
	env.socketPath = func() string { return awaySock }
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"expose", "22"}); code != 0 || stdout.String() != "22\n" || !strings.Contains(stderr.String(), "saved") {
		t.Fatalf("expose away: code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

// --- ls and audit -------------------------------------------------------------------------------------------------

func TestNetLsOutputAndRefusal(t *testing.T) {
	var failNext atomic.Bool
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		if req.Kind != nodeproto.SockNetList {
			t.Errorf("got kind %q, want %q", req.Kind, nodeproto.SockNetList)
		}
		if failNext.Load() {
			writeSockReply(t, c, nodeproto.NetSockReply{
				OK:    false,
				Error: &nodeproto.NetFailure{Code: nodeproto.NetCodePending, Message: "This computer is waiting to be confirmed."},
			})
			return
		}
		writeSockReply(t, c, nodeproto.NetSockReply{
			OK: true,
			List: &nodeproto.NetList{
				Self: "laptop",
				Computers: []nodeproto.NetComputer{
					{ID: "box", Name: "Build Box", Online: true, Ports: []int{22, 8080}},
					{ID: "lab", Name: "Lab Host", Online: false, Ports: nil},
				},
			},
		})
	})

	var stdout, stderr bytes.Buffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)
	if code := runNet(t.Context(), env, []string{"ls"}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("ls: code=%d stderr=%q", code, stderr.String())
	}
	out := stdout.String()
	for _, want := range []string{"ID", "NAME", "ONLINE", "PORTS", "box", "Build Box", "yes", "22,8080", "lab", "Lab Host", "no", "-"} {
		if !strings.Contains(out, want) {
			t.Errorf("ls output missing %q:\n%s", want, out)
		}
	}

	failNext.Store(true)
	stdout.Reset()
	stderr.Reset()
	if code := runNet(t.Context(), env, []string{"ls"}); code != 1 {
		t.Fatalf("ls refusal: code=%d", code)
	}
	wantErr := "persona-node net: This computer is waiting to be confirmed. (net_pending)\n"
	if stderr.String() != wantErr {
		t.Fatalf("ls refusal stderr=%q, want %q", stderr.String(), wantErr)
	}
}

func TestNetAuditOutputAndLimit(t *testing.T) {
	reqCh := make(chan nodeproto.NetSockRequest, 2)
	sockPath, _ := startFakeNodeSock(t, func(req nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		reqCh <- req
		writeSockReply(t, c, nodeproto.NetSockReply{
			OK: true,
			Audit: &nodeproto.NetAudit{
				Rows: []nodeproto.NetAuditRow{
					{
						ID:          "t-1",
						StartedAt:   "2026-11-29T12:00:00Z",
						EndedAt:     "2026-11-29T12:05:00Z",
						FromMachine: "laptop",
						ToMachine:   "box",
						Port:        22,
						Via:         nodeproto.NetViaSSHProxy,
						BytesOut:    1024,
						BytesIn:     4096,
						State:       nodeproto.NetStateDone,
					},
					{
						ID:          "t-2",
						StartedAt:   "2026-11-29T12:06:00Z",
						EndedAt:     "2026-11-29T12:06:00Z",
						FromMachine: "laptop",
						ToMachine:   "lab",
						Port:        8080,
						Via:         nodeproto.NetViaSOCKS,
						State:       nodeproto.NetStateRefused,
						Failure:     &nodeproto.NetFailure{Code: nodeproto.NetCodeNotExposed, Message: "Port 8080 is not exposed on lab."},
					},
				},
			},
		})
	})

	var stdout, stderr bytes.Buffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)
	if code := runNet(t.Context(), env, []string{"audit", "--limit", "10"}); code != 0 || stderr.Len() != 0 {
		t.Fatalf("audit: code=%d stderr=%q", code, stderr.String())
	}
	gotReq := <-reqCh
	if gotReq != (nodeproto.NetSockRequest{Kind: nodeproto.SockNetAudit, Limit: 10}) {
		t.Fatalf("audit req = %+v", gotReq)
	}
	out := stdout.String()
	for _, want := range []string{
		"STARTED", "ENDED", "FROM", "TO", "PORT", "VIA", "STATE", "OUT", "IN", "FAILURE",
		"2026-11-29T12:00:00Z", "laptop", "box", "22", "ssh-proxy", "done", "1024", "4096",
		"lab", "8080", "socks", "refused", "net_not_exposed: Port 8080 is not exposed on lab.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("audit output missing %q:\n%s", want, out)
		}
	}
}

func TestNetSOCKSLocalhostAndIPv6LoopbackListeners(t *testing.T) {
	sockPath, _ := startFakeNodeSock(t, func(_ nodeproto.NetSockRequest, c *net.UnixConn, _ *bufio.Reader) {
		writeSockReply(t, c, nodeproto.NetSockReply{
			OK:    false,
			Error: &nodeproto.NetFailure{Code: nodeproto.NetCodeOffline, Message: "Computer box is offline."},
		})
	})

	for _, listen := range []string{"localhost:0", "[::1]:0"} {
		t.Run(listen, func(t *testing.T) {
			if strings.HasPrefix(listen, "[::1]") {
				probe, err := net.Listen("tcp6", "[::1]:0")
				if err != nil {
					t.Skipf("IPv6 loopback unavailable: %v", err)
				}
				_ = probe.Close()
			}
			var stdout, stderr lockedBuffer
			env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)
			ready := make(chan net.Addr, 1)
			env.onListen = func(a net.Addr) { ready <- a }

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() {
				done <- runNet(ctx, env, []string{"socks", "--listen", listen})
			}()
			t.Cleanup(func() {
				cancel()
				<-done
			})

			addr := <-ready
			if strings.HasPrefix(listen, "localhost") && !strings.HasPrefix(addr.String(), "127.0.0.1:") {
				t.Fatalf("localhost listened on %s, want 127.0.0.1:<port>", addr)
			}
			c, err := net.Dial("tcp", addr.String())
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			socksHandshakeNoAuth(t, c)
			if _, err := c.Write(buildSOCKS5DomainReq(0x01, "box.persona", 22)); err != nil {
				t.Fatal(err)
			}
			var rep [10]byte
			if _, err := io.ReadFull(c, rep[:]); err != nil {
				t.Fatal(err)
			}
			if rep[0] != 0x05 || rep[1] != 0x04 {
				t.Fatalf("reply = %x, want 05 04 (offline)", rep)
			}
		})
	}
}

func TestNetExposeUsesTempPersonaHome(t *testing.T) {
	home := t.TempDir()
	personaHome := filepath.Join(home, ".persona")
	t.Setenv("HOME", home)
	t.Setenv("PERSONA_HOME", personaHome)

	var stdout, stderr bytes.Buffer
	code := netCommand(t.Context(), []string{"expose", "22", "8080"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expose: code=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != "22\n8080\n" {
		t.Fatalf("stdout=%q, want 22\\n8080\\n", stdout.String())
	}
	ports, err := netdiag.LoadNetExpose(netdiag.NetExposePath(personaHome))
	if err != nil || !slices.Equal(ports, []int{22, 8080}) {
		t.Fatalf("LoadNetExpose(%s) = %v, %v; want [22 8080]", personaHome, ports, err)
	}
}

func TestNetForwardRemoteHalfCloseFirst(t *testing.T) {
	clientReceived := make(chan string, 1)
	sockPath, _ := startFakeNodeSock(t, func(_ nodeproto.NetSockRequest, c *net.UnixConn, br *bufio.Reader) {
		_, _ = io.WriteString(c, `{"ok":true}`+"\n"+"server-banner")
		_ = c.CloseWrite() // remote half-closes first while client still has bytes to send
		rest, _ := io.ReadAll(br)
		clientReceived <- string(rest)
	})

	var stdout, stderr lockedBuffer
	env := testNetEnv(sockPath, "", strings.NewReader(""), &stdout, &stderr)
	ready := make(chan string, 1)
	env.onListen = func(a net.Addr) { ready <- a.String() }

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() {
		done <- runNet(ctx, env, []string{"forward", "box:22", "--listen", "127.0.0.1:0"})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})

	c, err := net.Dial("tcp4", <-ready)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))

	got, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "server-banner" {
		t.Fatalf("client read %q, want server-banner", got)
	}
	if _, err := io.WriteString(c, "late-client-bytes"); err != nil {
		t.Fatal(err)
	}
	if err := c.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	if got := <-clientReceived; got != "late-client-bytes" {
		t.Fatalf("fake node read %q, want late-client-bytes", got)
	}
}

func TestNetSOCKSCancelUnblocksIdleHandshake(t *testing.T) {
	cases := []struct {
		name          string
		completeGreet bool
	}{
		{name: "idle before greeting", completeGreet: false},
		{name: "idle after greeting", completeGreet: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr lockedBuffer
			env := testNetEnv("", "", strings.NewReader(""), &stdout, &stderr)
			checked := make(chan struct{}, 1)
			env.checkSameUser = func(context.Context, net.Conn) error {
				select {
				case checked <- struct{}{}:
				default:
				}
				return nil
			}
			ready := make(chan string, 1)
			env.onListen = func(a net.Addr) { ready <- a.String() }

			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan int, 1)
			go func() {
				done <- runNet(ctx, env, []string{"socks", "--listen", "127.0.0.1:0"})
			}()

			c, err := net.Dial("tcp4", <-ready)
			if err != nil {
				cancel()
				<-done
				t.Fatal(err)
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))

			if tc.completeGreet {
				socksHandshakeNoAuth(t, c)
			} else {
				select {
				case <-checked:
				case <-time.After(2 * time.Second):
					_ = c.Close()
					cancel()
					<-done
					t.Fatal("server never accepted client connection")
				}
			}

			cancel()

			timer := time.NewTimer(1 * time.Second)
			defer timer.Stop()
			select {
			case code := <-done:
				if code != 0 {
					t.Fatalf("runNet exited %d, want 0", code)
				}
			case <-timer.C:
				_ = c.Close()
				<-done
				t.Fatalf("runNetSOCKS hung during shutdown while client was %s", tc.name)
			}
		})
	}
}
