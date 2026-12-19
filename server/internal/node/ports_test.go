package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/localport"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// lsof -a -p … -nP -iTCP -sTCP:LISTEN -Fpcn on macOS: vite on IPv6 localhost, a Python server on every address,
// next on both stacks (two sockets, one port).
const lsofOut = `p4242
cnode
f23
n[::1]:5173
p4300
cPython
f3
n*:8000
p4401
cnext-server (v15.2.0)
f20
n*:3000
f21
n[::]:3000
`

func TestParseLsof(t *testing.T) {
	got := parseLsof(lsofOut)
	want := []listener{
		{pid: 4242, port: 5173, addr: "::1", cmd: "node"},
		{pid: 4300, port: 8000, addr: "*", cmd: "Python"},
		{pid: 4401, port: 3000, addr: "*", cmd: "next-server (v15.2.0)"},
		{pid: 4401, port: 3000, addr: "::", cmd: "next-server (v15.2.0)"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("parseLsof:\n got %+v\nwant %+v", got, want)
	}
}

// ps -Ao pid=,ppid=,tty=,comm= on macOS: daemons have no terminal (??); comm is a path.
func TestParsePs(t *testing.T) {
	procs := parsePs(`    1     0 ??       /sbin/launchd
  900     1 ttys003  -zsh
  950   900 ttys003  /Users/me/.local/bin/claude
  960   950 ttys003  /opt/homebrew/bin/node
  970     1 ttys003  /usr/bin/python3
  980     1 ??       /usr/libexec/some daemon
`)
	if p := procs[960]; p.ppid != 950 || p.tty != "ttys003" || p.cmd != "node" {
		t.Fatalf("960 = %+v", p)
	}
	if procs[1].tty != "" || procs[980].cmd != "some daemon" {
		t.Fatalf("launchd %+v, daemon %+v", procs[1], procs[980])
	}
}

// parseStatFields is the strings.Fields parser parseStat replaced, kept as its reference.
func parseStatFields(s string) (proc, bool) {
	open, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if open < 0 || end < open {
		return proc{}, false
	}
	f := strings.Fields(s[end+1:])
	if len(f) < 5 {
		return proc{}, false
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return proc{}, false
	}
	tty := f[4]
	if tty == "0" {
		tty = ""
	}
	return proc{ppid: ppid, tty: tty, cmd: s[open+1 : end]}, true
}

// /proc/<pid>/stat on Linux: comm may hold spaces and parentheses; tty_nr 0 is no terminal.
// The byte parser reads every line the way the strings.Fields one did, odd names and broken lines included.
func TestParseStatBytes(t *testing.T) {
	for _, tc := range []struct {
		line string
		want proc
		ok   bool
	}{
		{"4242 (node) S 4200 4242 4100 34817 4242 4194304\n", proc{ppid: 4200, tty: "34817", cmd: "node"}, true},
		{"7 (my server) R 1 7 7 0 -1\n", proc{ppid: 1, cmd: "my server"}, true},
		{"8 (a) S 1 (b) S 2 8 8 34818 -1", proc{ppid: 2, tty: "34818", cmd: "a) S 1 (b"}, true},
		{"9 ((sd-pam)) S 1 9 9 0 -1", proc{ppid: 1, cmd: "(sd-pam)"}, true},
		{"10 () Z 3 10 10 0", proc{ppid: 3, cmd: ""}, true},
		{"11 (tab\tname)\tS\t5\t11 11  \t34816\n", proc{ppid: 5, tty: "34816", cmd: "tab\tname"}, true},
		{"12 (x)S 6 12 12 00", proc{ppid: 6, tty: "00", cmd: "x"}, true},
		{"13 (x) S +6 13 13 0 -1 extra fields 1 2 3 4 5 6 7 8 9", proc{ppid: 6, cmd: "x"}, true},
		{"14 (x) S 6 14 14", proc{}, false},             // truncated before tty_nr
		{"15 (x) S 6 15 15 \n", proc{}, false},          // tty_nr missing, trailing space
		{"16 (x) S notapid 16 16 0", proc{}, false},     // ppid not a number
		{"17 (unterminated S 1 17 17 0", proc{}, false}, // no ')'
		{"18 x) S 1 18 18 0", proc{}, false},            // no '('
		{"19 )x( S 1 19 19 0", proc{}, false},           // ')' before '('
		{"", proc{}, false},
	} {
		got, ok := parseStat([]byte(tc.line))
		if got != tc.want || ok != tc.ok {
			t.Errorf("parseStat(%q) = %+v %v, want %+v %v", tc.line, got, ok, tc.want, tc.ok)
		}
		if ref, refOK := parseStatFields(tc.line); got != ref || ok != refOK {
			t.Errorf("parseStat(%q) = %+v %v, the Fields parser %+v %v", tc.line, got, ok, ref, refOK)
		}
	}
}

// /proc/net/tcp and tcp6: only LISTEN (0A) sockets, addresses in little-endian words.
func TestParseProcNet(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:1435 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 111 1 0000000000000000 100 0 0 10 0
   1: 00000000:1F40 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 222 1 0000000000000000 100 0 0 10 0
   2: 0100007F:1435 0100007F:C350 01 00000000:00000000 00:00000000 00000000  1000        0 333 1 0000000000000000 20 4 30 10 -1
`
	tcp6 := `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:0BB8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 444 1 0000000000000000 100 0 0 10 0
   1: 00000000000000000000000000000000:0BB8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 555 1 0000000000000000 100 0 0 10 0
   2: 0000000000000000FFFF00000100007F:22B8 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 666 1 0000000000000000 100 0 0 10 0
`
	got := parseProcNet(tcp)
	if len(got) != 2 || got[111] != (listener{port: 5173, addr: "127.0.0.1"}) || got[222] != (listener{port: 8000, addr: "0.0.0.0"}) {
		t.Fatalf("tcp = %+v", got)
	}
	got6 := parseProcNet(tcp6)
	if got6[444] != (listener{port: 3000, addr: "::1"}) || got6[555] != (listener{port: 3000, addr: "::"}) ||
		got6[666] != (listener{port: 8888, addr: "127.0.0.1"}) {
		t.Fatalf("tcp6 = %+v", got6)
	}
}

// A fake /proc: the pids' descriptors point at socket inodes; only listening ones count.
func TestProcfsListeners(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("net/tcp", "header\n   0: 0100007F:1435 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 111 1 0 100 0 0 10 0\n")
	write("net/tcp6", "header\n")
	_ = os.MkdirAll(filepath.Join(root, "42", "fd"), 0o755)
	_ = os.Symlink("socket:[111]", filepath.Join(root, "42", "fd", "20"))
	_ = os.Symlink("socket:[999]", filepath.Join(root, "42", "fd", "21")) // a connected socket
	_ = os.Symlink("/dev/null", filepath.Join(root, "42", "fd", "0"))
	got := procfsListeners(root, []int{42, 43})
	if len(got) != 1 || got[0] != (listener{pid: 42, port: 5173, addr: "127.0.0.1"}) {
		t.Fatalf("procfsListeners = %+v", got)
	}
}

// The agent's processes: what runs under it, and what runs on its terminal after its parent exited.
func TestOwned(t *testing.T) {
	procs := map[int]proc{
		1:   {ppid: 0},
		900: {ppid: 1, tty: "ttys003"},   // the pane's shell
		950: {ppid: 900, tty: "ttys003"}, // claude
		955: {ppid: 950},                 // a Bash tool's shell, no terminal
		960: {ppid: 955},                 // npm run dev
		961: {ppid: 960},                 // vite
		970: {ppid: 1, tty: "ttys003"},   // `python -m http.server &` whose shell exited
		980: {ppid: 1, tty: "ttys004"},   // another terminal
		990: {ppid: 1},                   // a daemon
	}
	got := owned([]int{950}, procs)
	for _, pid := range []int{950, 955, 960, 961, 970, 900} {
		if !got[pid] {
			t.Errorf("%d should be the agent's", pid)
		}
	}
	for _, pid := range []int{1, 980, 990} {
		if got[pid] {
			t.Errorf("%d is not the agent's", pid)
		}
	}
}

func TestPageTitle(t *testing.T) {
	for page, want := range map[string]string{
		`<html><head><title>Vite + React</title></head>`: "Vite + React",
		"<TITLE lang=en>\n  My &amp; App\n</TITLE>":      "My & App",
		`<html><body>no title</body>`:                    "",
		"<title>" + strings.Repeat("长", 80) + "</title>": strings.Repeat("长", 60) + "…",
	} {
		if got := localport.PageTitle(page); got != want {
			t.Errorf("localport.PageTitle(%.30q) = %q, want %q", page, got, want)
		}
	}
}

// The probe: an HTML page gives its title, a JSON API is HTTP without one, a socket speaking something else is
// not listed, one that accepts and says nothing yet is pending, and a closed port is nothing.
func TestProbePort(t *testing.T) {
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "localhost:") {
			http.Error(w, "blocked host "+r.Host, http.StatusForbidden) // vite's host check
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>Dev page</title>")
	}))
	defer page.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{}`)
	}))
	defer api.Close()
	other := rawServer(t, func(c net.Conn) { _, _ = c.Write([]byte("SSH-2.0-OpenSSH_9\r\n")) })
	silent := rawServer(t, func(c net.Conn) { time.Sleep(localport.Wait + time.Second) })

	ctx := context.Background()
	if got := localport.Probe(ctx, portOf(t, page.URL), "127.0.0.1"); !got.HTTP() || got.Title() != "Dev page" {
		t.Errorf("page: %+v", got)
	}
	if got := localport.Probe(ctx, portOf(t, api.URL), "127.0.0.1"); !got.HTTP() || got.Title() != "" {
		t.Errorf("api: %+v", got)
	}
	if got := localport.Probe(ctx, other, "0.0.0.0"); got.HTTP() {
		t.Errorf("ssh: %+v", got)
	}
	if got := localport.Probe(ctx, silent, "127.0.0.1"); !got.HTTP() || !got.Pending() {
		t.Errorf("silent: %+v", got)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if got := localport.Probe(ctx, closed, ""); got.HTTP() {
		t.Errorf("closed: %+v", got)
	}
}

// A live scan on this machine: a server this test process runs is found as the pane's, with its title; pushed
// again only when that changes; gone once it stops.
func TestScanPortsFindsTheAgentsServer(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ports are scanned on Linux and macOS")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<title>Scanned</title>")
	}))
	port := portOf(t, srv.URL)
	// The pane's agent (its first process) is not there; the test process is the pane's other process, as the
	// shell a server runs under would be.
	h := &procHost{bareHost: bareHost{kind: host.Herdr}, pids: []int{1 << 30, os.Getpid()}}
	n := &Node{hosts: host.NewRegistry(h), agents: map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1"}},
		logger: log.New(os.Stderr, "", 0)}
	ctx := context.Background()
	if !n.scanPorts(ctx, false) {
		t.Fatal("the first scan with a server should be a change")
	}
	ps := n.portsOf("w1:p1")
	i := slices.IndexFunc(ps, func(p proto.Port) bool { return p.Port == port })
	if i < 0 {
		t.Fatalf("port %d not found in %+v", port, ps)
	}
	if ps[i].Title != "Scanned" || ps[i].PID != os.Getpid() {
		t.Fatalf("port = %+v", ps[i])
	}
	if n.scanPorts(ctx, false) {
		t.Fatal("nothing changed: no push")
	}
	srv.Close()
	n.scanPorts(ctx, false)
	if slices.ContainsFunc(n.portsOf("w1:p1"), func(p proto.Port) bool { return p.Port == port }) {
		t.Fatal("a stopped server is still listed")
	}
}

// The same real HTTP listener must stay hidden on the Agent and visible on a child server (#14681, #32001).
func TestScanPortsLeavesOutAgentBehindAWrapper(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ports are scanned on Linux and macOS")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	port := portOf(t, srv.URL)
	const wrapper = 1 << 30
	for _, child := range []bool{false, true} {
		agent, server := os.Getpid(), wrapper+1
		if child {
			agent, server = server, agent
		}
		front := []herdr.Process{
			{PID: wrapper, Name: "wrapper", Argv: []string{"/opt/claude-tools/bin/wrapper", "run", "--"}},
			{PID: agent, Name: "2.1.330", Argv: []string{"/home/me/.local/bin/claude"}},
			{PID: server, Name: "node", Argv: []string{"node", "server.js"}},
		}
		n, f, _ := herdrNode(t)
		f.reply("pane.process_info", map[string]any{"process_info": map[string]any{"pane_id": "w1:p1", "foreground_processes": front}})
		n.mu.Lock()
		n.agents = map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1"}}
		n.mu.Unlock()
		n.scanPorts(context.Background(), false)
		if ps := n.portsOf("w1:p1"); slices.ContainsFunc(ps, func(p proto.Port) bool { return p.Port == port }) != child {
			t.Errorf("foreground child=%t: ports = %v", child, ps)
		}
		// Only the wrapper is reported. Resolve the Agent from the process tree before listing sockets.
		for _, cmd := range []string{"agy", "codex", "traex", "omp", "claude", "2.1.330"} {
			procs := map[int]proc{wrapper: {cmd: "bwrap"}, agent: {ppid: wrapper, cmd: cmd}, server: {ppid: agent, cmd: "node"}}
			found, err := scanListeners(context.Background(), procs, map[string][]int{"pane": {wrapper}}, nil, defaultOSListeners)
			if err != nil || slices.ContainsFunc(found["pane"], func(l listener) bool { return l.port == port }) != child {
				t.Errorf("%s child=%t: listeners = %v, %v", cmd, child, found, err)
			}
		}
	}
}

// lsof exits 1 when a pid it was given is gone or a zombie (an agent's short command that exited between ps and
// lsof); the others' listeners are still found (#541).
func TestLsofListenersWithAGonePid(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("lsof lists listeners on macOS")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	reaped := exec.Command("true")
	if err := reaped.Run(); err != nil {
		t.Fatal(err)
	}
	zombie := exec.Command("true")
	if err := zombie.Start(); err != nil {
		t.Fatal(err)
	}
	defer zombie.Wait()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(zombie.Process.Pid)).Output()
		if strings.HasPrefix(strings.TrimSpace(string(out)), "Z") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d is not a zombie: %q", zombie.Process.Pid, out)
		}
	}
	ls, err := lsofListeners(context.Background(), []int{os.Getpid(), zombie.Process.Pid, reaped.Process.Pid})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(ls, func(l listener) bool { return l.pid == os.Getpid() && l.port == port }) {
		t.Fatalf("port %d not found in %+v", port, ls)
	}
}

// A scan that keeps failing logs once, and once more when scans work again (#541: a line every 4 seconds).
func TestScanPortsLogsAFailureOnce(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("on Linux the scan reads /proc and has no command to fail")
	}
	var logs strings.Builder
	h := &procHost{bareHost: bareHost{kind: host.Herdr}, pids: []int{1 << 30, os.Getpid()}}
	n := &Node{hosts: host.NewRegistry(h), agents: map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1"}},
		logger: log.New(&logs, "", 0)}
	ctx := context.Background()
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir()) // no ps, no lsof
	for range 3 {
		n.scanPorts(ctx, false)
	}
	if got := strings.Count(logs.String(), "\n"); got != 1 {
		t.Fatalf("3 failed scans logged %d lines:\n%s", got, logs.String())
	}
	t.Setenv("PATH", path)
	n.scanPorts(ctx, false)
	n.scanPorts(ctx, false)
	if lines := strings.Split(strings.TrimSpace(logs.String()), "\n"); len(lines) != 2 || lines[1] != "ports: scanning again" {
		t.Fatalf("after recovering:\n%s", logs.String())
	}
}

// On macOS a kicked scan lists the sockets only while a process the agents own is new (#21939): the sweep always
// lists, a kick lists for portQuiet after a new process (a dev server about to listen) and once the last listing is
// portSweep old, and otherwise the last listing does, minus the processes that exited.
func TestListenerCacheListsOnSweepsAndNewProcesses(t *testing.T) {
	procs := map[int]proc{10: {ppid: 1, tty: "ttys001", cmd: "zsh"}, 11: {ppid: 10, tty: "ttys001", cmd: "node"}}
	pids := func() []int { return slices.Sorted(maps.Keys(procs)) }
	var listed int
	open := []listener{{pid: 11, port: 5173, addr: "::1", cmd: "node"}}
	list := func(pids []int) ([]listener, error) {
		listed++
		var out []listener
		for _, l := range open {
			if slices.Contains(pids, l.pid) {
				out = append(out, l)
			}
		}
		return out, nil
	}
	var c listenerCache
	t0 := time.Unix(1_800_000_000, 0)
	step := func(name string, at time.Duration, kicked bool, wantListed int, wantPorts ...int) {
		t.Helper()
		ls, err := c.listeners(pids(), procs, kicked, t0.Add(at), list)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var ports []int
		for _, l := range ls {
			ports = append(ports, l.port)
		}
		slices.Sort(ports)
		if listed != wantListed || !slices.Equal(ports, wantPorts) {
			t.Fatalf("%s: listed %d times, ports %v; want %d, %v", name, listed, ports, wantListed, wantPorts)
		}
	}
	s := time.Second
	step("first sweep", 0, false, 1, 5173)
	step("kick while the processes are new", 4*s, true, 2, 5173)
	step("kick, nothing new for portQuiet, the listing portSweep old", portQuiet, true, 3, 5173)
	step("kick, nothing new", portQuiet+4*s, true, 3, 5173)
	step("sweep", portQuiet+5*s, false, 4, 5173)
	step("kick after the sweep", portQuiet+9*s, true, 4, 5173)

	// A dev server starts: listed on the kicks after it appears, also once it listens a few seconds later.
	procs[12] = proc{ppid: 10, tty: "ttys001", cmd: "next-server"}
	step("kick, a new process", 50*s, true, 5, 5173)
	open = append(open, listener{pid: 12, port: 3000, addr: "127.0.0.1", cmd: "next-server"})
	step("kick, the new process listens", 54*s, true, 6, 3000, 5173)
	step("kick, quiet again", 50*s+portQuiet, true, 7, 3000, 5173) // the listing is 26 s old
	step("kick, quiet, the listing new", 84*s, true, 7, 3000, 5173)

	// An old process opens a port: the kicks reuse the listing until it is portSweep old.
	open = append(open, listener{pid: 10, port: 8080, addr: "0.0.0.0", cmd: "zsh"})
	step("kick, an old process listens", 88*s, true, 7, 3000, 5173)
	step("kick, the listing portSweep old", 80*s+portSweep, true, 8, 3000, 5173, 8080)

	// A process that exits takes its listeners out of the reused listing without a new one.
	delete(procs, 12)
	step("kick, a process exited", 99*s, true, 8, 5173, 8080)

	// A pid seen again as another process is new.
	procs[11] = proc{ppid: 10, tty: "ttys001", cmd: "python3"}
	step("kick, a reused pid", 103*s, true, 9, 5173, 8080)

	// A failed listing is not reused: the next kick lists again, though the good one before it is new.
	step("sweep", 140*s, false, 10, 5173, 8080)
	fail := errors.New("lsof: exit status 2")
	if _, err := c.listeners(pids(), procs, false, t0.Add(145*s), func([]int) ([]listener, error) {
		return nil, fail
	}); err != fail {
		t.Fatalf("failed listing: %v", err)
	}
	step("kick after a failure", 146*s, true, 11, 5173, 8080)
}

// Kicks can keep winning over the sweep's tick (a transcript grows every second while an agent works, and watchPorts'
// select picks either): the sockets are still listed whenever the last listing is portSweep old, so a port an old
// process opens is found within portSweep plus one kick gap.
func TestListenerCacheListsEveryPortSweepUnderKicks(t *testing.T) {
	procs := map[int]proc{10: {ppid: 1, tty: "ttys001", cmd: "zsh"}}
	var at []time.Duration
	var c listenerCache
	t0 := time.Unix(1_800_000_000, 0)
	end := 10 * time.Minute
	for now := time.Duration(0); now <= end; now += portKickGap {
		if _, err := c.listeners([]int{10}, procs, now > 0, t0.Add(now), func([]int) ([]listener, error) {
			at = append(at, now)
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i, next := range append(at[1:], end) {
		if gap := next - at[i]; gap >= portSweep+portKickGap {
			t.Fatalf("a listing at %v, the next at %v: %v apart", at[i], next, gap)
		}
	}
	if kicks := int(end/portKickGap) + 1; len(at) > kicks/3 {
		t.Fatalf("listed %d times in %d kicked scans", len(at), kicks)
	}
}

// A forward that finds nothing listening asks for a scan that lists the sockets again (a reused listing would keep
// the gone port); the ask lasts until a scan gets as far as the listing, and one that ends before it keeps it.
func TestAForwardToAGonePortAsksForAListing(t *testing.T) {
	swap(t, &portDialer, func(context.Context, int, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	})
	n := &Node{}
	n.ports.kick = make(chan struct{}, 1)
	if !n.mayReuseListing(true) || n.mayReuseListing(false) {
		t.Fatal("only a kicked scan may reuse the listing")
	}
	_, err := n.portDial(context.Background(), json.RawMessage(`{"id":"st1","port":3000}`))
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "port_gone" {
		t.Fatalf("port.dial = %v", err)
	}
	select {
	case <-n.ports.kick:
	default:
		t.Fatal("no scan asked for")
	}
	n.scanPorts(context.Background(), true) // no agents: it ends before listing anything
	if n.mayReuseListing(true) {
		t.Fatal("the scan after a gone port reused the listing")
	}
	if !n.mayReuseListing(true) {
		t.Fatal("the recheck outlived its scan")
	}
}

type procHost struct {
	bareHost
	pids []int
}

func (h *procHost) PaneProcesses(context.Context, host.PaneRef) ([]int, error) { return h.pids, nil }

func rawServer(t *testing.T, serve func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); serve(c) }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func portOf(t *testing.T, u string) int {
	t.Helper()
	i := strings.LastIndexByte(u, ':')
	p, err := strconv.Atoi(u[i+1:])
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Two panes, a server each: one scan asks each server once, and the next asks neither (docs/operations/ports.md: results are
// kept by pid:port until the process or the port goes). A pane's own pass must not drop another pane's results.
func TestProbePanesKeepsEveryPanesProbes(t *testing.T) {
	var hits [2]atomic.Int32
	var ports [2]int
	for i := range hits {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits[i].Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, "<title>pane %d</title>", i)
		}))
		t.Cleanup(srv.Close)
		ports[i] = portOf(t, srv.URL)
	}
	n := &Node{}
	found := map[string][]listener{
		"w1:p1": {{pid: 101, port: ports[0], addr: "127.0.0.1"}},
		"w1:p2": {{pid: 102, port: ports[1], addr: "127.0.0.1"}},
	}
	ctx := context.Background()
	for range 2 {
		got := n.probePanes(ctx, found)
		if len(got["w1:p1"]) != 1 || len(got["w1:p2"]) != 1 {
			t.Fatalf("ports = %+v", got)
		}
	}
	if a, b := hits[0].Load(), hits[1].Load(); a != 1 || b != 1 {
		t.Fatalf("two scans asked the servers %d and %d times, want once each", a, b)
	}

	// The second pane's server gone: its result goes, the first pane's stays.
	delete(found, "w1:p2")
	n.probePanes(ctx, found)
	n.ports.mu.Lock()
	_, kept := n.ports.probes["101:"+strconv.Itoa(ports[0])]
	_, stale := n.ports.probes["102:"+strconv.Itoa(ports[1])]
	n.ports.mu.Unlock()
	if !kept || stale {
		t.Fatalf("after the second pane went: first kept %v, second kept %v", kept, stale)
	}
	// No listener found anywhere: nothing is kept.
	n.probePanes(ctx, nil)
	n.ports.mu.Lock()
	left := len(n.ports.probes)
	n.ports.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d results kept with no listener left", left)
	}
	if hits[0].Load() != 1 {
		t.Fatalf("the first server was asked %d times", hits[0].Load())
	}
}

// countingProcHost reports pids as a pane's foreground processes and counts the asks.
type countingProcHost struct {
	bareHost
	mu    sync.Mutex
	pids  []int
	asked int
}

func (h *countingProcHost) PaneProcesses(context.Context, host.PaneRef) ([]int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked++
	return h.pids, nil
}

func (h *countingProcHost) set(pids ...int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pids = pids
}

func (h *countingProcHost) asks() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

// startProc runs name args until the test ends (or it is stopped); its pid.
func startProc(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

// A pane's foreground processes are asked for once while its first process stays the same, not on every scan (#5515:
// one herdr call per pane per scan, ~10 calls/s with 40 agents at work). A new first process, a shell first (the
// agent not started yet) or a pane no longer live is asked for (or forgotten) as before.
func TestScanPortsAsksForAPanesProcessesOnce(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ports are scanned on Linux and macOS")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<title>Kept</title>")
	}))
	defer srv.Close()
	port := portOf(t, srv.URL)
	lead := startProc(t, "sleep", "300") // the agent: not a shell, alive for the test
	h := &countingProcHost{bareHost: bareHost{kind: host.Herdr}}
	h.set(lead.Process.Pid, os.Getpid())
	n := &Node{hosts: host.NewRegistry(h), agents: map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1"}},
		logger: log.New(os.Stderr, "", 0)}
	ctx := context.Background()
	hasPort := func() bool {
		return slices.ContainsFunc(n.portsOf("w1:p1"), func(p proto.Port) bool { return p.Port == port })
	}
	for range 5 {
		n.scanPorts(ctx, false)
		if !hasPort() {
			t.Fatalf("port %d not found in %+v", port, n.portsOf("w1:p1"))
		}
	}
	if got := h.asks(); got != 1 {
		t.Fatalf("5 scans asked the host %d times, want 1", got)
	}

	// The agent exits (a new one starts in the pane): asked again, and then kept again.
	_ = lead.Process.Kill()
	_ = lead.Wait()
	next := startProc(t, "sleep", "300")
	h.set(next.Process.Pid, os.Getpid())
	n.scanPorts(ctx, false)
	n.scanPorts(ctx, false)
	if got := h.asks(); got != 2 {
		t.Fatalf("after the first process changed: %d asks, want 2", got)
	}
	if !hasPort() {
		t.Fatal("the server is no longer found after the new first process")
	}

	// A shell first is not kept: claude starting under it would be taken for one of the pane's servers.
	sh := startProc(t, "sh", "-c", "sleep 300; :")
	h.set(sh.Process.Pid, os.Getpid())
	n.ports.roots = nil
	n.scanPorts(ctx, false)
	n.scanPorts(ctx, false)
	if got := h.asks(); got != 4 {
		t.Fatalf("with a shell first: %d asks, want 4 (asked on every scan)", got)
	}

	// A pane no longer live is forgotten.
	n.mu.Lock()
	n.agents = map[string]host.Agent{}
	n.mu.Unlock()
	n.scanPorts(ctx, false)
	if len(n.ports.roots) != 0 {
		t.Fatalf("roots kept for a gone pane: %+v", n.ports.roots)
	}
}

// A pane's other foreground processes are reused only while each is unchanged: one that exited, or whose pid now
// belongs to another process, is dropped rather than walked as a root (its children and its terminal could be another
// pane's), while the first process keeps the pane's roots without asking the host again.
func TestScanPortsDropsAChangedCachedProcess(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("ports are scanned on Linux and macOS")
	}
	lead := startProc(t, "sleep", "300")
	other := startProc(t, "sleep", "300")
	h := &countingProcHost{bareHost: bareHost{kind: host.Herdr}}
	h.set(lead.Process.Pid, other.Process.Pid, os.Getpid())
	n := &Node{hosts: host.NewRegistry(h), agents: map[string]host.Agent{"s1": {Agent: "claude", PaneID: "w1:p1"}},
		logger: log.New(os.Stderr, "", 0)}
	ctx := context.Background()
	n.scanPorts(ctx, false)
	if got := n.ports.roots["w1:p1"].pids; len(got) != 3 {
		t.Fatalf("kept %v, want all 3 pids", got)
	}

	// The second exits: dropped.
	_ = other.Process.Kill()
	_ = other.Wait()
	n.scanPorts(ctx, false)
	if got, want := n.ports.roots["w1:p1"].pids, []int{lead.Process.Pid, os.Getpid()}; !slices.Equal(got, want) {
		t.Fatalf("after the second exited: kept %v, want %v", got, want)
	}

	// The test process's pid stood for another process when it was cached (a reused pid): dropped.
	r := n.ports.roots["w1:p1"]
	r.seen[1].cmd = "not-" + r.seen[1].cmd
	n.scanPorts(ctx, false)
	if got, want := n.ports.roots["w1:p1"].pids, []int{lead.Process.Pid}; !slices.Equal(got, want) {
		t.Fatalf("after a reused pid: kept %v, want %v", got, want)
	}
	if got := h.asks(); got != 1 {
		t.Fatalf("the host was asked %d times, want 1 (the first process never changed)", got)
	}
}
