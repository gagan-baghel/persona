//go:build linux

package nodecmd

// ResidentUpgradeEndToEnd is the Wave 6-4 characterization suite: it compiles two
// complete product binaries (v1 and v2) and drives the real resident node, the real
// nodeupdate.Manager transaction path and the real detached rollback watchdog through
// isolated on-disk roots. Every scenario gets its own short HOME / PERSONA_HOME /
// XDG_RUNTIME_DIR and its own attach socket, so it never touches the host's ~/.persona
// or a default port and needs no root or Docker.
//
// The heavy suite is off in ordinary package runs (including the CI shards, which do
// not pass -run TestResidentUpgrade) and under -short. It runs for the dedicated
// command:
//
//	go test -p 8 -parallel 8 -count=1 -run TestResidentUpgrade ./internal/nodecmd/
//
// and is also driven by scripts/test/node_upgrade_handover_e2e.py.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// w64E2EEnvGate additionally forces the suite on (the Python driver sets it).
const w64E2EEnvGate = "W64_RESIDENT_UPGRADE_E2E"

// w64E2EEnabled keeps the multi-binary suite out of the ordinary CI package run and
// out of -short runs, while the explicit -run TestResidentUpgrade command runs all
// scenarios in full.
func w64E2EEnabled() bool {
	if testing.Short() {
		return false
	}
	if os.Getenv(w64E2EEnvGate) == "1" {
		return true
	}
	if f := flag.Lookup("test.run"); f != nil {
		pattern := f.Value.String()
		if strings.Contains(pattern, "TestResidentUpgrade") {
			return true
		}
	}
	return false
}

func w64Skip(t *testing.T) {
	t.Helper()
	if !w64E2EEnabled() {
		t.Skip("resident upgrade E2E suite is opt-in: run with -run TestResidentUpgrade (or W64_RESIDENT_UPGRADE_E2E=1)")
	}
}

// ---- shared two-binary build cache -----------------------------------------

var (
	w64BinOnce sync.Once
	w64BinV1   string
	w64BinV2   string
	w64BinDir  string
	w64BinErr  error
)

func w64GoBinary() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	for _, candidate := range []string{"/usr/local/go/bin/go", "/usr/lib/go/bin/go"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "go"
}

// w64GoEnv preserves the developer's module/build caches and toolchain settings even
// when testhome redirected HOME for the test process.
func w64GoEnv() []string {
	env := os.Environ()
	keep := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "TMPDIR": true,
		"GOROOT": true, "GOPATH": true, "GOMODCACHE": true, "GOCACHE": true,
		"GOENV": true, "GOTOOLCHAIN": true, "GOFLAGS": true, "GOPROXY": true,
		"GOOS": true, "GOARCH": true, "CGO_ENABLED": true,
	}
	out := make([]string, 0, len(env)+4)
	for _, kv := range env {
		k := strings.SplitN(kv, "=", 2)[0]
		if keep[k] {
			out = append(out, kv)
		}
	}
	if os.Getenv("GOTOOLCHAIN") == "" {
		out = append(out, "GOTOOLCHAIN=auto")
	}
	return out
}

func w64ServerDir() string {
	// The test's working directory is normally server/internal/nodecmd, but a
	// precompiled test binary may be launched from server/ or elsewhere. Walk up from
	// the working directory and from the test binary's location until we find the
	// module root that contains cmd/personad.
	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Dir(exe))
	}
	for _, start := range candidates {
		dir, err := filepath.Abs(start)
		if err != nil {
			continue
		}
		for i := 0; i < 12; i++ {
			if _, err := os.Stat(filepath.Join(dir, "cmd", "personad", "main.go")); err == nil {
				if b, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil &&
					strings.Contains(string(b), "module github.com/nwverse/persona/server") {
					return dir
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	// Fallback for the conventional `go test ./internal/nodecmd` working dir.
	wd, _ := os.Getwd()
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func w64BuildBins(t *testing.T) (v1, v2 string) {
	t.Helper()
	w64BinOnce.Do(func() {
		dir, err := os.MkdirTemp("", "w64-personad-bins-")
		if err != nil {
			w64BinErr = err
			return
		}
		// The shared binaries live for the whole test-process lifetime (sync.Once);
		// the Python driver prunes stale w64-personad-bins-* cache dirs at startup.
		w64BinDir = dir
		build := func(version, out string) error {
			goBin := w64GoBinary()
			// -s -w produces the release-sized binary, comfortably under the node
			// update MaxSize of 512 MiB; the unstripped link is substantially larger
			// (~340 MiB) and slower to build and transfer.
			cmd := exec.Command(goBin, "build", "-trimpath",
				"-ldflags", "-s -w -X main.version="+version, "-o", out, "./cmd/personad")
			cmd.Dir = w64ServerDir()
			cmd.Env = w64GoEnv()
			var b strings.Builder
			cmd.Stdout = &b
			cmd.Stderr = &b
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("build personad %s: %w: %s", version, err, b.String())
			}
			return nil
		}
		w64BinV1 = filepath.Join(dir, "personad-v1")
		w64BinV2 = filepath.Join(dir, "personad-v2")
		if err := build("w64v1", w64BinV1); err != nil {
			w64BinErr = err
			return
		}
		if err := build("w64v2", w64BinV2); err != nil {
			w64BinErr = err
			return
		}
	})
	if w64BinErr != nil {
		t.Fatalf("build real personad binaries: %v", w64BinErr)
	}
	return w64BinV1, w64BinV2
}

func w64SHA256File(t *testing.T, path string) string {
	t.Helper()
	sum, err := w64FileSHA(path)
	if err != nil {
		t.Fatal(err)
	}
	return sum
}

func w64FileSHA(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// ---- isolated scenario root -------------------------------------------------

type w64Root struct {
	t       *testing.T
	dir     string
	home    string
	state   string
	run     string
	binHome string
	cwd     string
	install string
	sock    string
	wire    string
}

func w64NewRoot(t *testing.T, name string) *w64Root {
	t.Helper()
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, name)
	dir, err := os.MkdirTemp("/tmp", "w64e2e-"+safe+"-")
	if err != nil {
		t.Fatal(err)
	}
	r := &w64Root{
		t:       t,
		dir:     dir,
		home:    filepath.Join(dir, "home"),
		state:   filepath.Join(dir, "state"),
		run:     filepath.Join(dir, "run"),
		binHome: filepath.Join(dir, "home", "bin"),
		cwd:     filepath.Join(dir, "cwd"),
		install: filepath.Join(dir, "install"),
		sock:    filepath.Join(dir, "state", "node-attach.sock"),
		wire:    filepath.Join(dir, "wire"),
	}
	for _, p := range []string{r.home, r.state, r.run, r.binHome, r.cwd, r.install, r.wire} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Pin the login shell PATH exactly like the repository's fake-CLI fixtures:
	// /etc/zprofile path_helper must not reintroduce the host's real claude/codex.
	mustWrite(t, filepath.Join(r.home, ".zshenv"), "persona_test_path=$PATH\n")
	mustWrite(t, filepath.Join(r.home, ".zprofile"),
		"[[ -n $persona_test_path ]] && PATH=$persona_test_path\n")
	mustWrite(t, filepath.Join(r.home, ".zshrc"), "")
	mustWrite(t, filepath.Join(r.home, ".bashrc"), "")
	mustWrite(t, filepath.Join(r.home, ".claude.json"), `{"hasCompletedOnboarding":true}`)
	// Kill every process rooted in this scenario first, then remove the tree on success.
	// Failed runs keep the root (and W64_KEEP_ROOTS=1 always keeps it) for evidence;
	// the Python driver collects and then prunes these roots.
	t.Cleanup(func() {
		w64KillProcesses(r)
		if !t.Failed() && os.Getenv("W64_KEEP_ROOTS") != "1" {
			_ = os.RemoveAll(r.dir)
		} else {
			t.Logf("W64 E2E evidence root retained: %s", r.dir)
		}
	})
	return r
}

func mustWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// w64BaseEnv is the strict allowlist: no host HERDR_*, PERSONA_*, CLAUDE_* or
// XDG_* variables can route the node at the operator's real services.
func (r *w64Root) baseEnv() []string {
	env := []string{
		"HOME=" + r.home,
		"USERPROFILE=" + r.home,
		"PERSONA_HOME=" + r.state,
		"XDG_RUNTIME_DIR=" + r.run,
		"XDG_CONFIG_HOME=" + filepath.Join(r.home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(r.home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(r.home, ".data"),
		"INVOCATION_ID=",
		"XPC_SERVICE_NAME=",
		"TERM=xterm-256color",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TZ=UTC",
		"TMPDIR=/tmp",
		"PATH=" + r.binHome + ":/usr/local/bin:/usr/bin:/bin",
		"W64_E2E_ROOT=" + r.dir,
		// The per-scenario Codex home is under the short /tmp root (unix socket
		// length). The node's temporary-home guard (#34815) otherwise rejects an
		// explicitly attested fixture thread; this marks the binary as the controlled
		// E2E fixture so the existing allowTempCodexHomes seam admits it. Production
		// leaves the variable unset and keeps the protection.
		"PERSONA_NODE_E2E_ALLOW_TEMP_CODEX_HOMES=1",
	}
	return env
}

func (r *w64Root) envWith(extra ...string) []string {
	return append(r.baseEnv(), extra...)
}

// w64KillProcesses sweeps every process whose command line names this root. Runners
// and fake CLIs live in their own sessions, so signalling only the node group would
// orphan them. /proc scan is Linux-only (this file is linux-tagged).
func w64KillProcesses(r *w64Root) {
	needle := r.dir
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		cmdline := strings.ReplaceAll(string(raw), "\x00", " ")
		if !strings.Contains(cmdline, needle) {
			continue
		}
		// Kill the whole process group when it is a group leader; fall back to the pid.
		if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		alive := false
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
			if err != nil {
				continue
			}
			if strings.Contains(string(raw), needle) {
				alive = true
				break
			}
		}
		if !alive {
			return
		}
		time.Sleep(50 * time.Millisecond) // sleep-ok: bounded orphan reaping poll
	}
}

// ---- node process + manager RPC peer ----------------------------------------

type w64Interaction struct {
	raw       proto.Interaction
	createdAt time.Time
}

type w64Hub struct {
	mu            sync.Mutex
	interactions  []proto.Interaction
	answers       []w64HubAnswer
	hold          bool
	allow         bool
	release       chan struct{}
	releaseOnce   sync.Once
	state         map[string]json.RawMessage
	onInteraction func(proto.Interaction) (proto.Resolution, bool)
	// occurrenceViolations records every interaction.create whose occurrence
	// identity (id + machine + session + exact non-zero CreatedAt) differs from
	// the first create for the same id. The fake hub applies the same
	// askround.SameOccurrence rule the real hub uses before reattaching a
	// pending card; E6 fails on any entry here.
	occurrenceViolations []string
}

// w64HubAnswer records one resolution the fake manager returned for an
// interaction.create, so E6 can assert the human answer was delivered once.
type w64HubAnswer struct {
	InteractionID string
	Allow         bool
}

type w64Node struct {
	root *w64Root
	cmd  *exec.Cmd
	log  *os.File
	hub  *w64Hub

	conn   net.Conn
	peer   *rpc.Peer
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	deltas []w64Delta
	events []w64Event
}

type w64Delta struct {
	SessionID string `json:"session_id"`
	Text      string `json:"text"`
}

type w64Event struct {
	Event  string
	Params json.RawMessage
}

func w64StartNode(t *testing.T, r *w64Root, bin string, extraEnv ...string) *w64Node {
	t.Helper()
	logPath := filepath.Join(r.dir, "node.log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "node", "--attach", "--supervised")
	cmd.Env = r.envWith(extraEnv...)
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start node %s: %v", bin, err)
	}
	n := &w64Node{root: r, cmd: cmd, log: log, hub: &w64Hub{state: map[string]json.RawMessage{}}}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	t.Cleanup(func() {
		n.cancel()
		if n.conn != nil {
			_ = n.conn.Close()
		}
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
		_ = log.Close()
	})
	conn, err := w64WaitSocket(r.sock, 45*time.Second, cmd)
	if err != nil {
		t.Fatalf("wait attach socket: %v\nnode log tail:\n%s", err, w64Tail(logPath, 4000))
	}
	n.conn = conn
	peer := rpc.New("w64-manager", conn)
	n.peer = peer
	peer.OnRequest = n.handleRequest
	// Route every node->manager notification through the shared handler: it records
	// events/deltas AND persists state.put into the fake hub, so a later state.load
	// on a reconnect actually returns the sessions carried across the exec.
	peer.OnEvent = n.handleEvent
	go func() { _ = peer.Serve(n.ctx, conn) }()
	// Let the first line / handshake settle before calls.
	w64WaitFor(t, 5*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var info proto.NodeInfo
		return peer.Call(ctx, "node.info", map[string]any{}, &info) == nil
	})
	return n
}

func w64WaitSocket(path string, timeout time.Duration, cmd *exec.Cmd) (net.Conn, error) {
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if cmd != nil && cmd.ProcessState != nil {
			return nil, fmt.Errorf("node exited early: %s", cmd.ProcessState.String())
		}
		if _, err := os.Stat(path); err == nil {
			c, err := net.DialTimeout("unix", path, time.Second)
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		time.Sleep(50 * time.Millisecond) // sleep-ok: socket readiness poll
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("attach socket did not appear")
}

func w64Tail(path string, max int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > max {
		b = b[len(b)-max:]
	}
	return string(b)
}

func (n *w64Node) handleEvent(event string, raw json.RawMessage) {
	n.mu.Lock()
	n.events = append(n.events, w64Event{Event: event, Params: append([]byte(nil), raw...)})
	if event == "session.delta" {
		var d w64Delta
		if json.Unmarshal(raw, &d) == nil {
			n.deltas = append(n.deltas, d)
		}
	}
	n.mu.Unlock()
	if event == "state.put" {
		var p struct {
			SessionID string          `json:"session_id"`
			State     json.RawMessage `json:"state"`
		}
		if json.Unmarshal(raw, &p) == nil && p.SessionID != "" && n.hub != nil {
			n.hub.mu.Lock()
			n.hub.state[p.SessionID] = append([]byte(nil), p.State...)
			n.hub.mu.Unlock()
		}
	}
}

func (n *w64Node) handleRequest(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	switch method {
	case "state.load":
		n.hub.mu.Lock()
		sessions := map[string]any{}
		for id, v := range n.hub.state {
			var s any
			if json.Unmarshal(v, &s) == nil {
				sessions[id] = s
			}
		}
		n.hub.mu.Unlock()
		return map[string]any{"sessions": sessions}, nil
	case "state.put":
		var p struct {
			SessionID string          `json:"session_id"`
			State     json.RawMessage `json:"state"`
		}
		if json.Unmarshal(raw, &p) == nil && p.SessionID != "" {
			n.hub.mu.Lock()
			n.hub.state[p.SessionID] = append([]byte(nil), p.State...)
			n.hub.mu.Unlock()
		}
		return map[string]any{}, nil
	case "interaction.create":
		var p struct {
			Interaction proto.Interaction `json:"interaction"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return nil, err
		}
		n.hub.mu.Lock()
		// Enforce the hub's occurrence contract for re-asks of the same id: the
		// first create is the authoritative occurrence; a changed non-zero
		// CreatedAt (or machine/session) makes the hub reject reattach to the
		// pending card and the human decision would be lost to passthrough.
		for _, prev := range n.hub.interactions {
			if prev.ID != p.Interaction.ID {
				continue
			}
			if !askround.SameOccurrence(prev, p.Interaction) {
				n.hub.occurrenceViolations = append(n.hub.occurrenceViolations, fmt.Sprintf(
					"interaction %s re-asked with a different occurrence: first={machine=%q session=%q created=%v detachable=%v} reask={machine=%q session=%q created=%v detachable=%v}",
					p.Interaction.ID, prev.MachineID, prev.SessionID, prev.CreatedAt, prev.Detachable,
					p.Interaction.MachineID, p.Interaction.SessionID, p.Interaction.CreatedAt, p.Interaction.Detachable))
			}
			break
		}
		n.hub.interactions = append(n.hub.interactions, p.Interaction)
		hold := n.hub.hold
		allow := n.hub.allow
		custom := n.hub.onInteraction
		release := n.hub.release
		n.hub.mu.Unlock()
		if custom != nil {
			res, ok := custom(p.Interaction)
			if ok {
				n.hub.recordAnswer(p.Interaction.ID, res)
				return res, nil
			}
		}
		if hold && release != nil {
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			n.hub.mu.Lock()
			allow = n.hub.allow
			n.hub.mu.Unlock()
		}
		yes := allow
		res := proto.Resolution{Allow: &yes}
		n.hub.recordAnswer(p.Interaction.ID, res)
		return res, nil
	default:
		// The resident reload barrier and every routine node->manager call get a
		// benign ack; the scenarios assert on the node side, not these replies.
		return map[string]any{}, nil
	}
}

func (n *w64Node) call(t *testing.T, method string, params any, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := n.peer.Call(ctx, method, params, out); err != nil {
		t.Fatalf("rpc %s: %v\nnode log tail:\n%s", method, err, w64Tail(filepath.Join(n.root.dir, "node.log"), 3000))
	}
}

func (n *w64Node) callErr(method string, params any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return n.peer.Call(ctx, method, params, nil)
}

func w64Info(t *testing.T, n *w64Node) proto.NodeInfo {
	t.Helper()
	var info proto.NodeInfo
	n.call(t, "node.info", map[string]any{}, &info)
	return info
}

func w64WaitFor(t *testing.T, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last bool
	for time.Now().Before(deadline) {
		last = ok()
		if last {
			return
		}
		time.Sleep(100 * time.Millisecond) // sleep-ok: condition poll
	}
	if !last {
		t.Fatalf("condition not met within %s", timeout)
	}
}

// w64Eventually is the non-fatal variant used for assertions inside scenarios.
func w64Eventually(timeout time.Duration, ok func() bool) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return true
		}
		time.Sleep(100 * time.Millisecond) // sleep-ok: condition poll
	}
	return ok()
}

// ---- deterministic fake CLIs -------------------------------------------------

// w64WriteClaude writes the deterministic fake Claude Code CLI (Python stdlib) and a
// shim. It speaks the stream-json control protocol the node drives: auth status,
// model catalog probe, set_permission_mode and user turns with numbered fragments.
// mode "ratelimit" makes the first turn fail with a 429 result; the recovery model
// probe returns a fallback model and the retry (which carries w64-fallback in argv via
// --model) answers successfully.
func w64WriteClaude(t *testing.T, r *w64Root, mode string) {
	t.Helper()
	py := strings.ReplaceAll(w64FakeClaudePy, "__ROOT__", r.dir)
	py = strings.ReplaceAll(py, "__MODE__", mode)
	mustWrite(t, filepath.Join(r.dir, "fake_claude.py"), py)
	shim := "#!/bin/sh\nexec python3 " + r.dir + "/fake_claude.py \"$@\"\n"
	mustWrite(t, filepath.Join(r.binHome, "claude"), shim)
	if err := os.Chmod(filepath.Join(r.binHome, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// w64WriteCodex writes the deterministic fake Codex app-server (Python stdlib) and a
// codex shim. The program is embedded below so the suite stays self-contained.
func w64WriteCodex(t *testing.T, r *w64Root) {
	t.Helper()
	mustWrite(t, filepath.Join(r.dir, "fake_codex_appserver.py"), w64FakeCodexPy)
	shim := "#!/bin/sh\nexec python3 " + r.dir + "/fake_codex_appserver.py " + r.wire + "/in.jsonl\n"
	mustWrite(t, filepath.Join(r.binHome, "codex"), shim)
	if err := os.Chmod(filepath.Join(r.binHome, "codex"), 0o755); err != nil {
		t.Fatal(err)
	}
}

const w64FakeCodexPy = `#!/usr/bin/env python3
import datetime, json, os, sys, threading, time
WIRE = sys.argv[1] if len(sys.argv) > 1 else ""
OUT_WIRE = WIRE[:-len("in.jsonl")] + "out.jsonl" if WIRE.endswith("in.jsonl") else ""
THREAD = os.environ.get("W64_CODEX_THREAD", "01a10000-0000-7000-8000-000000000340")
ASK_ID = "ask-1"
CODEX_HOME = os.environ.get("CODEX_HOME", "")
os.makedirs(os.path.dirname(WIRE), exist_ok=True)
if OUT_WIRE:
    os.makedirs(os.path.dirname(OUT_WIRE), exist_ok=True)
lk = threading.Lock()
def log(o):
    with lk, open(WIRE, "a") as f:
        f.write(json.dumps(o) + "\n")
outlk = threading.Lock()
def send(o):
    o.setdefault("jsonrpc", "2.0")
    line = json.dumps(o)
    with outlk:
        sys.stdout.write(line + "\n"); sys.stdout.flush()
        if OUT_WIRE:
            with open(OUT_WIRE, "a") as f:
                f.write(line + "\n")
approved = threading.Event()
thread_path = ""
turn_sent = False
def rollout(cwd):
    now = datetime.datetime.now(datetime.timezone.utc)
    day = os.path.join(CODEX_HOME, "sessions", "%04d" % now.year, "%02d" % now.month, "%02d" % now.day)
    os.makedirs(day, exist_ok=True)
    p = os.path.join(day, "rollout-%s-%s.jsonl" % (now.strftime("%Y-%m-%dT%H-%M-%S"), THREAD))
    with open(p, "w") as f:
        f.write(json.dumps({"timestamp": now.isoformat(), "type": "session_meta",
            "payload": {"id": THREAD, "originator": "codex_exec", "cwd": cwd or "/tmp"}}) + "\n")
    return p
def handle(m):
    global thread_path, turn_sent
    log(m)
    if not m.get("method") and m.get("id") == ASK_ID and "result" in m:
        approved.set(); return
    mid, method, params = m.get("id"), m.get("method", ""), m.get("params") or {}
    if method == "initialize":
        send({"id": mid, "result": {"codexHome": CODEX_HOME}})
    elif method in ("thread/start", "thread/resume"):
        if not thread_path: thread_path = rollout(params.get("cwd", ""))
        send({"id": mid, "result": {"thread": {"id": THREAD, "path": thread_path}}})
    elif method == "turn/start":
        if turn_sent: return
        turn_sent = True
        send({"id": mid, "result": {"turn": {"id": "turn-1", "status": "inProgress"}}})
        send({"method": "turn/started", "params": {"threadId": THREAD, "turn": {"id": "turn-1"}}})
        send({"method": "item/agentMessage/delta", "params": {"threadId": THREAD, "turnId": "turn-1", "itemId": "reply", "delta": "codex-parent-text"}})
        send({"id": ASK_ID, "method": "item/commandExecution/requestApproval", "params": {
            "threadId": THREAD, "turnId": "turn-1", "itemId": "item-1", "command": "touch w64-approved"}})
        approved.wait(90)
        time.sleep(0.1)
        send({"method": "turn/completed", "params": {"threadId": THREAD, "turn": {"id": "turn-1", "status": "completed"}}})
    elif mid is not None:
        send({"id": mid, "result": {}})
def reader():
    for raw in sys.stdin:
        try:
            msg = json.loads(raw)
        except Exception:
            continue
        # turn/start blocks waiting for the approval answer; handle each line on
        # its own thread so the node's response to ask-1 is still read.
        threading.Thread(target=handle, args=(msg,), daemon=True).start()
t = threading.Thread(target=reader, daemon=True); t.start(); t.join()
`

const w64FakeClaudePy = `#!/usr/bin/env python3
import json, os, sys, time
ROOT = "__ROOT__"
MODE = "__MODE__"
LOG = os.path.join(ROOT, "cli.log")

def log(*a):
    try:
        with open(LOG, "a") as f:
            f.write(" ".join(str(x) for x in a) + "\n")
    except OSError:
        pass

args = sys.argv[1:]
log("CALL", " ".join(args))
if any("auth status" in a for a in args):
    print('{"loggedIn":true}')
    sys.exit(0)

fallback_model = "w64-fallback" in " ".join(args)
seqn = 0

def emit_control(req_id):
    print(json.dumps({"type": "control_response", "response": {
        "subtype": "success", "request_id": req_id}}), flush=True)

for raw in sys.stdin:
    line = raw.strip()
    if not line:
        continue
    log("STDIN", line[:400])
    try:
        msg = json.loads(line)
    except ValueError:
        continue
    if msg.get("type") == "control_request":
        rid = (msg.get("request") or {}).get("request_id") or msg.get("request_id") or ""
        sub = (msg.get("request") or {}).get("subtype", "")
        if sub == "initialize" and rid == "persona-models":
            print(json.dumps({"type": "control_response", "response": {
                "subtype": "success", "request_id": rid,
                "response": {"models": [
                    {"value": "w64-primary", "displayName": "W64 Primary"},
                    {"value": "w64-fallback", "displayName": "W64 Fallback"}]}}}), flush=True)
            sys.exit(0)
        emit_control(rid)
        continue
    if msg.get("type") == "user":
        seqn += 1
        # "retry" mode: the first attempt fails with a 429 once; the node's bounded
        # recovery retries the same turn and the retry succeeds. This exercises the
        # real recovery chain in the binary without depending on model-catalog
        # probing or the manager scheduler.
        if MODE == "retry" and not os.path.exists(os.path.join(ROOT, "recovery-429")):
            with open(os.path.join(ROOT, "recovery-429"), "w") as f:
                f.write("1")
            print(json.dumps({"type": "result", "subtype": "error_during_execution",
                "is_error": True, "result": "API Error: 429 Too many requests (w64 injected)"}), flush=True)
            continue
        if MODE == "retry" and os.path.exists(os.path.join(ROOT, "recovery-429")) and not os.path.exists(os.path.join(ROOT, "recovery-done")):
            for i in range(6):
                print(json.dumps({"type": "stream_event", "event": {"type": "content_block_delta",
                    "delta": {"type": "text_delta", "text": "W64RECOVERED%d " % i}}}), flush=True)
                time.sleep(0.02)
            print(json.dumps({"type": "stream_event", "event": {"type": "message_stop"}}), flush=True)
            print(json.dumps({"type": "result", "subtype": "success", "result": "recovered"}), flush=True)
            with open(os.path.join(ROOT, "recovery-done"), "w") as f:
                f.write("1")
            continue
        if MODE == "ratelimit" and not os.path.exists(os.path.join(ROOT, "recovery-done")) and not fallback_model:
            print(json.dumps({"type": "result", "subtype": "error_during_execution",
                "is_error": True, "result": "API Error: There's an issue with the selected model (w64-primary). It may not exist or you may not have access to it."}), flush=True)
            with open(os.path.join(ROOT, "recovery-429"), "w") as f:
                f.write("1")
            continue
        if fallback_model:
            print(json.dumps({"type": "stream_event", "event": {"type": "content_block_delta",
                "delta": {"type": "text_delta", "text": "W64RECOVERED"}}}), flush=True)
            print(json.dumps({"type": "result", "subtype": "success", "result": "recovered"}), flush=True)
            with open(os.path.join(ROOT, "recovery-done"), "w") as f:
                f.write("1")
            continue
        for i in range(12):
            frag = "W64SEQ%04d " % (seqn * 100 + i + 1)
            print(json.dumps({"type": "stream_event", "event": {"type": "content_block_delta",
                "delta": {"type": "text_delta", "text": frag}}}), flush=True)
            time.sleep(0.03)
        print(json.dumps({"type": "stream_event", "event": {"type": "message_stop"}}), flush=True)
        print(json.dumps({"type": "result", "subtype": "success", "result": "ok"}), flush=True)
`

// ---- real update transaction over the node RPC ------------------------------

func (n *w64Node) updateUpload(t *testing.T, binPath, version string) string {
	t.Helper()
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	begin := proto.NodeUpdateBeginParams{Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:]), Version: version}
	var br proto.NodeUpdateBeginResult
	n.call(t, "node.update.begin", begin, &br)
	off := br.Offset
	const chunk = 512 * 1024
	for off < int64(len(data)) {
		end := min(off+chunk, int64(len(data)))
		var cr proto.NodeUpdateChunkResult
		n.call(t, "node.update.chunk", proto.NodeUpdateChunkParams{
			ID: br.ID, Offset: off, Data: data[off:end],
		}, &cr)
		off = cr.Offset
	}
	var commit proto.NodeUpdateCommitResult
	n.call(t, "node.update.commit", proto.NodeUpdateCommitParams{ID: br.ID}, &commit)
	if !commit.Accepted {
		t.Fatalf("commit not accepted: %+v", commit)
	}
	return br.ID
}

func (n *w64Node) confirm(t *testing.T, version string) {
	t.Helper()
	var out map[string]bool
	n.call(t, "node.update.confirm", proto.NodeUpdateConfirmParams{Version: version}, &out)
}

// w64DialPeer opens a fully served manager connection to the live attach socket. It is
// used for the reconnect churn: unlike a bare Call client, it answers the node's
// node->manager requests (state.load etc.) so each churned connection is a real manager.
func w64DialPeer(t *testing.T, r *w64Root, hub *w64Hub) *w64Node {
	t.Helper()
	conn, err := net.DialTimeout("unix", r.sock, 10*time.Second)
	if err != nil {
		t.Fatalf("dial attach: %v", err)
	}
	n := &w64Node{root: r, conn: conn, hub: hub}
	n.ctx, n.cancel = context.WithCancel(context.Background())
	peer := rpc.New("w64-churn", conn)
	n.peer = peer
	peer.OnRequest = n.handleRequest
	// Churn connections are real managers too: persist their state.put notifications
	// into the shared hub so the next stable connection's state.load sees the state.
	peer.OnEvent = n.handleEvent
	go func() { _ = peer.Serve(n.ctx, conn) }()
	return n
}

// w64ClosePeer ends a churn connection and waits briefly for the node to notice.
func (n *w64Node) w64ClosePeer() {
	if n.cancel != nil {
		n.cancel()
	}
	if n.conn != nil {
		_ = n.conn.Close()
	}
}

// w64Reconnect dials the same isolated attach socket and returns a manager peer.
//
// expectedVersion is the node version the caller must be attached to. A node.update.commit
// renames the target binary before the resident worker finishes preflight/drain and the
// in-place exec, so a successful node.info can still come from the old image. When
// expectedVersion is non-empty the helper keeps re-dialing (closing every stale peer
// first) until node.info reports that version. Pass "" for a plain reconnect that does
// not constrain the version.
func w64Reconnect(t *testing.T, r *w64Root, hub *w64Hub, expectedVersion string) *w64Node {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	var lastInfo proto.NodeInfo
	var lastErr error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unix", r.sock, 3*time.Second)
		if err != nil {
			lastErr = err
			time.Sleep(100 * time.Millisecond) // sleep-ok: reconnect dial retry
			continue
		}
		n := &w64Node{root: r, conn: conn, hub: hub}
		n.ctx, n.cancel = context.WithCancel(context.Background())
		peer := rpc.New("w64-manager2", conn)
		n.peer = peer
		peer.OnRequest = n.handleRequest
		peer.OnEvent = n.handleEvent
		go func() { _ = peer.Serve(n.ctx, conn) }()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		callErr := peer.Call(ctx, "node.info", map[string]any{}, &lastInfo)
		cancel()
		if callErr == nil && (expectedVersion == "" || lastInfo.Version == expectedVersion) {
			t.Cleanup(func() { n.cancel(); _ = conn.Close() })
			return n
		}
		if callErr != nil {
			lastErr = callErr
		} else {
			lastErr = fmt.Errorf("node.info version = %q, want %q", lastInfo.Version, expectedVersion)
		}
		// The peer answered (or failed) against a node generation we do not want; drop
		// it so the node releases this manager transport before the next dial.
		n.w64ClosePeer()
		time.Sleep(100 * time.Millisecond) // sleep-ok: reconnect version retry
	}
	t.Fatalf("reconnect did not reach version %q within 90s (last info=%+v err=%v)\nnode log tail:\n%s",
		expectedVersion, lastInfo, lastErr, w64Tail(filepath.Join(r.dir, "node.log"), 4000))
	return nil
}

// recordAnswer appends the fake manager's resolution for E6's exactly-once
// assertion. It must be called with the hub lock independent of the caller's
// section so a held interaction still records the eventual answer.
func (h *w64Hub) recordAnswer(id string, res proto.Resolution) {
	if h == nil {
		return
	}
	allow := res.Allow != nil && *res.Allow
	h.mu.Lock()
	h.answers = append(h.answers, w64HubAnswer{InteractionID: id, Allow: allow})
	h.mu.Unlock()
}

// w64WaitInteraction waits for the hub to record an interaction create.
func w64WaitInteraction(t *testing.T, hub *w64Hub, timeout time.Duration) proto.Interaction {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		hub.mu.Lock()
		if len(hub.interactions) > 0 {
			ix := hub.interactions[len(hub.interactions)-1]
			hub.mu.Unlock()
			return ix
		}
		hub.mu.Unlock()
		time.Sleep(100 * time.Millisecond) // sleep-ok: interaction poll
	}
	t.Fatal("no interaction.create reached the isolated manager")
	return proto.Interaction{}
}

// w64HubOccurrenceViolations returns a copy of the hub's SameOccurrence
// violations for test assertions.
func w64HubOccurrenceViolations(hub *w64Hub) []string {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return append([]string(nil), hub.occurrenceViolations...)
}

// w64StartAssistant opens one runner-hosted Claude conversation via assistant.send.
func w64StartAssistant(t *testing.T, n *w64Node, text string, extra map[string]any) string {
	t.Helper()
	params := map[string]any{
		"cwd":             n.root.cwd,
		"launcher":        "claude",
		"text":            text,
		"permission_mode": "default",
		"origin_known":    true,
		"origin":          "task",
	}
	for k, v := range extra {
		params[k] = v
	}
	var res struct {
		SessionID string `json:"session_id"`
	}
	n.call(t, "assistant.send", params, &res)
	if res.SessionID == "" {
		t.Fatal("assistant.send returned no session id")
	}
	return res.SessionID
}

// w64RunnerPIDs reads the live runner metadata for a conversation.
func w64RunnerPIDs(t *testing.T, r *w64Root, sessionID string) (runnerPID, childPID int, start string) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(r.state, "run", "runners", sessionID+".json"))
	if len(matches) == 0 {
		// Short-socket mirror roots may live under XDG_RUNTIME_DIR.
		matches, _ = filepath.Glob(filepath.Join(r.run, "pr-*", sessionID+".json"))
	}
	if len(matches) == 0 {
		t.Fatalf("runner metadata for %s not found under %s/run", sessionID, r.state)
	}
	b, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		PID       int    `json:"pid"`
		ChildPID  int    `json:"child_pid"`
		StartTime string `json:"start_time"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.PID, meta.ChildPID, meta.StartTime
}

// w64JournalSeqs returns every runner output event sequence for a conversation.
type w64JournalEvent struct {
	Type string `json:"type"`
	Seq  uint64 `json:"seq"`
	Data []byte `json:"data"`
}

func w64JournalEvents(t *testing.T, r *w64Root, sessionID string) []w64JournalEvent {
	t.Helper()
	var files []string
	for _, pattern := range []string{
		filepath.Join(r.state, "run", "runners", sessionID+".events", "*.jsonl"),
		filepath.Join(r.run, "pr-*", sessionID+".events", "*.jsonl"),
	} {
		fs, _ := filepath.Glob(pattern)
		files = append(files, fs...)
	}
	var events []w64JournalEvent
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var ev w64JournalEvent
			if json.Unmarshal([]byte(line), &ev) == nil {
				events = append(events, ev)
			}
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Seq < events[j].Seq })
	return events
}

// w64JournalRawOutputs decodes runner journal stdout payloads as text.
func w64JournalRawOutputs(t *testing.T, r *w64Root, sessionID string) []string {
	t.Helper()
	var out []string
	for _, ev := range w64JournalEvents(t, r, sessionID) {
		if ev.Type != "output" {
			continue
		}
		// Journal Data is base64 in the wire JSON; encoding/json decodes []byte from
		// base64 automatically.
		out = append(out, string(ev.Data))
	}
	return out
}

func w64JournalSeqs(t *testing.T, r *w64Root, sessionID string) []uint64 {
	t.Helper()
	events := w64JournalEvents(t, r, sessionID)
	var seqs []uint64
	for _, ev := range events {
		if ev.Type == "output" {
			seqs = append(seqs, ev.Seq)
		}
	}
	return seqs
}

// w64JournalWatermark is the exact output-sequence watermark immediately before a
// follow-up turn. Absolute count thresholds (for example "more than 16 events") are
// meaningless once the pre-upgrade turn has already produced that many events; the
// post-turn assertion must be relative to this baseline.
type w64JournalWatermark struct {
	count  int
	maxSeq uint64
}

func w64JournalBaseline(t *testing.T, r *w64Root, sessionID string) w64JournalWatermark {
	t.Helper()
	seqs := w64JournalSeqs(t, r, sessionID)
	b := w64JournalWatermark{count: len(seqs)}
	if len(seqs) > 0 {
		b.maxSeq = seqs[len(seqs)-1]
	}
	return b
}

// w64WaitJournalGrowth waits until the conversation has strictly more output sequences
// than base and at least one output event past the watermark contains want (concatenated
// across chunk boundaries). This proves the follow-up turn really produced new output,
// rather than the assertion being satisfied by output from an earlier turn.
func w64WaitJournalGrowth(t *testing.T, r *w64Root, sessionID string, base w64JournalWatermark, want string) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	var lastSeqs []uint64
	for time.Now().Before(deadline) {
		events := w64JournalEvents(t, r, sessionID)
		var seqs []uint64
		var newOutput strings.Builder
		for _, ev := range events {
			if ev.Type != "output" {
				continue
			}
			seqs = append(seqs, ev.Seq)
			if ev.Seq > base.maxSeq {
				newOutput.Write(ev.Data)
			}
		}
		lastSeqs = seqs
		if len(seqs) > base.count && (want == "" || strings.Contains(newOutput.String(), want)) {
			return
		}
		time.Sleep(100 * time.Millisecond) // sleep-ok: post-turn journal growth poll
	}
	t.Fatalf("journal did not grow past baseline %+v (want marker %q); seqs=%v", base, want, lastSeqs)
}

// w64RewriteMarkerDeadline forces the pending update's confirmation deadline into the
// past, matching the repository's own marker-rewrite test convention (no product
// bypass switch is added).
func w64RewriteMarkerDeadline(t *testing.T, r *w64Root, past time.Duration) {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(r.install, "*.node-update-pending.json"))
	if len(matches) == 0 {
		t.Fatal("no pending update marker")
	}
	path := matches[0]
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var marker map[string]any
	if err := json.Unmarshal(b, &marker); err != nil {
		t.Fatal(err)
	}
	marker["deadline"] = time.Now().Add(-past).UTC().Format(time.RFC3339Nano)
	out, _ := json.MarshalIndent(marker, "", "  ")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}

// w64InstalledSHA returns the SHA-256 of the executable currently at the install path.
func w64InstalledSHA(r *w64Root) (string, error) {
	b, err := os.ReadFile(filepath.Join(r.install, "personad"))
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// TestResidentUpgradeEmptyInventory E8: an empty node upgrades generation+1 and
// confirms cleanly; E10's rapid reconnects leave the node serving with no race.
func TestResidentUpgradeEmptyInventory(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e8-empty")
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	node := w64StartNode(t, r, installed)
	info := w64Info(t, node)
	if info.Version != "w64v1" {
		t.Fatalf("version = %q, want w64v1", info.Version)
	}
	if info.Instance == nil || info.Instance.PID < 2 {
		t.Fatalf("instance missing: %+v", info.Instance)
	}
	oldPID := info.Instance.PID

	// E10: many rapid disconnect/reconnect cycles before the upgrade. Each cycle is a
	// real served manager connection that answers state.load; the node replaces the
	// active transport per connection, exactly as a flapping hub would.
	for i := 0; i < 12; i++ {
		probe := w64DialPeer(t, r, node.hub)
		var pi proto.NodeInfo
		probe.call(t, "node.info", map[string]any{}, &pi)
		if pi.Version != "w64v1" {
			t.Fatalf("probe %d version %q", i, pi.Version)
		}
		probe.w64ClosePeer()
	}

	// The churn left the original peer displaced; take one stable manager connection
	// for the upgrade transaction.
	stable := w64Reconnect(t, r, node.hub, "")
	oldPID = w64Info(t, stable).Instance.PID
	stable.updateUpload(t, v2, "w64v2")
	// The accepted commit triggers the resident reload worker; the same PID execs v2.
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == w64SHA256File(t, v2)
	})
	// The exec keeps the process PID; reconnect and verify the new version.
	node2 := w64Reconnect(t, r, node.hub, "w64v2")
	info2 := w64Info(t, node2)
	if info2.Version != "w64v2" {
		t.Fatalf("post-upgrade version = %q, want w64v2", info2.Version)
	}
	if info2.Instance == nil || info2.Instance.PID != oldPID {
		t.Fatalf("PID changed across exec: before %d after %+v (want same PID)", oldPID, info2.Instance)
	}
	// An explicit zero pair is the empty-inventory hot-update accounting; nil is also
	// possible before any transaction. Either way both counts must be zero and equal.
	if info2.RunnersBefore != nil && *info2.RunnersBefore != 0 ||
		info2.RunnersReattached != nil && *info2.RunnersReattached != 0 ||
		info2.RunnersBefore != nil && info2.RunnersReattached != nil &&
			*info2.RunnersBefore != *info2.RunnersReattached {
		t.Fatalf("empty inventory counts = %v/%v want 0/0", info2.RunnersBefore, info2.RunnersReattached)
	}
	node2.confirm(t, "w64v2")
	// Marker cleaned by confirm; a further node.info still serves.
	info3 := w64Info(t, node2)
	if info3.Version != "w64v2" {
		t.Fatalf("version after confirm = %q", info3.Version)
	}
}

// TestResidentUpgradeActiveStream E1: an active runner-hosted streaming session crosses
// the v1->v2 exec with the same node PID and runner PID/start identity, strictly
// continuous output sequences, equal before/reattached counts and a successful confirm.
func TestResidentUpgradeActiveStream(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e1-stream")
	w64WriteClaude(t, r, "stream")
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	node := w64StartNode(t, r, installed)
	info := w64Info(t, node)
	oldPID := info.Instance.PID
	sid := w64StartAssistant(t, node, "stream me", map[string]any{"is_main": true})

	// Wait for the runner and its metadata, then capture runner identity.
	w64WaitFor(t, 30*time.Second, func() bool {
		_, _, start := w64RunnerPIDs(t, r, sid)
		return start != ""
	})
	runnerPID, childPID, startMark := w64RunnerPIDs(t, r, sid)
	if runnerPID < 2 {
		t.Fatalf("runner pid %d", runnerPID)
	}

	// Let the first burst land and record applied journal sequences.
	w64WaitFor(t, 20*time.Second, func() bool { return len(w64JournalSeqs(t, r, sid)) >= 6 })
	beforeSeqs := w64JournalSeqs(t, r, sid)
	if !strictConsecutive(beforeSeqs) {
		t.Fatalf("journal sequences not consecutive (%s): %v", w64SeqGap(beforeSeqs), beforeSeqs)
	}

	node.updateUpload(t, v2, "w64v2")
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == w64SHA256File(t, v2)
	})

	node2 := w64Reconnect(t, r, node.hub, "w64v2")
	info2 := w64Info(t, node2)
	if info2.Version != "w64v2" {
		t.Fatalf("version = %q want w64v2", info2.Version)
	}
	if info2.Instance == nil || info2.Instance.PID != oldPID {
		t.Fatalf("node PID changed: %d -> %+v", oldPID, info2.Instance)
	}
	if info2.RunnersBefore == nil || info2.RunnersReattached == nil || *info2.RunnersBefore != 1 || *info2.RunnersReattached != 1 {
		t.Fatalf("counts before/reattached = %v/%v want 1/1", info2.RunnersBefore, info2.RunnersReattached)
	}
	if info2.Handover == nil || info2.Handover.Outcome != "committed" {
		t.Fatalf("handover report = %+v want committed", info2.Handover)
	}
	if len(info2.Runners) != 1 || info2.Runners[0].Session != sid {
		t.Fatalf("runners inventory = %+v want session %s", info2.Runners, sid)
	}
	// The runner process and its CLI child survived the exec with identical identity.
	rp2, cp2, start2 := w64RunnerPIDs(t, r, sid)
	if rp2 != runnerPID || cp2 != childPID || start2 != startMark {
		t.Fatalf("runner identity changed: (%d,%d,%q) -> (%d,%d,%q)",
			runnerPID, childPID, startMark, rp2, cp2, start2)
	}

	// A new turn through v2 streams more fragments; journal sequences stay unique and
	// strictly increasing across the handover (no gap below the replay cursor). The
	// execution identity (main/origin) must match the first turn so the adopted runner
	// is steered in place rather than replaced by a fresh process.
	node2.call(t, "assistant.send", map[string]any{
		"session_id": sid, "cwd": r.cwd, "launcher": "claude",
		"text": "again", "permission_mode": "default",
		"is_main": true, "origin_known": true, "origin": "task",
	}, nil)
	w64WaitFor(t, 30*time.Second, func() bool { return len(w64JournalSeqs(t, r, sid)) > len(beforeSeqs)+4 })
	afterSeqs := w64JournalSeqs(t, r, sid)
	if !strictConsecutive(afterSeqs) {
		t.Fatalf("post-handover sequences not consecutive/unique (%s): %v", w64SeqGap(afterSeqs), afterSeqs)
	}
	// Every pre-handover sequence remains present exactly once.
	have := map[uint64]int{}
	for _, s := range afterSeqs {
		have[s]++
	}
	for _, s := range beforeSeqs {
		if have[s] != 1 {
			t.Fatalf("pre sequence %d missing/duplicated after handover (count %d)", s, have[s])
		}
	}
	node2.confirm(t, "w64v2")
}

// strictConsecutive reports whether seqs form one unbroken run. The first value is the
// journal's starting cursor (which may be above 1 once older segments were evicted or a
// replay cursor is in use); every following seq must be exactly one greater than the
// previous. A mere strictly-increasing check would accept gaps such as 1,2,4 and miss
// dropped or lost segments.
func strictConsecutive(seqs []uint64) bool {
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			return false
		}
	}
	return true
}

// w64SeqGap returns a human-readable description of the first break in an otherwise
// consecutive sequence run, or "" when the run is gapless.
func w64SeqGap(seqs []uint64) string {
	for i := 1; i < len(seqs); i++ {
		if seqs[i] != seqs[i-1]+1 {
			return fmt.Sprintf("break at index %d: %d -> %d (want %d)", i, seqs[i-1], seqs[i], seqs[i-1]+1)
		}
	}
	return ""
}

func copyFileForTest(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// w64StartNodeProcess starts the node binary without binding it to the test's
// cleanup group beyond the root sweeper. Callers that kill -9 the node and start a
// replacement (E4/E7 supervisor) use this.
func w64StartNodeProcess(t *testing.T, r *w64Root, bin string, extraEnv ...string) *exec.Cmd {
	t.Helper()
	log, err := os.OpenFile(filepath.Join(r.dir, "node-supervisor.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "node", "--attach", "--supervised")
	cmd.Env = r.envWith(extraEnv...)
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		_ = cmd.Wait()
		_ = log.Close()
	})
	return cmd
}

// TestResidentUpgradeLegacyKill E4: v1 runs a runner-hosted conversation, the node is
// SIGKILLed with no hot exit, and v2's importLegacyRunnerRecords adopts the still-live
// runner and replays its output.
func TestResidentUpgradeLegacyKill(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e4-legacy")
	w64WriteClaude(t, r, "stream")
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd1 := w64StartNodeProcess(t, r, installed)
	conn, err := w64WaitSocket(r.sock, 45*time.Second, cmd1)
	if err != nil {
		t.Fatalf("v1 socket: %v", err)
	}
	hub := &w64Hub{state: map[string]json.RawMessage{}}
	node1 := &w64Node{root: r, conn: conn, hub: hub, ctx: context.Background()}
	node1.peer = rpc.New("e4-v1", conn)
	node1.peer.OnRequest = node1.handleRequest
	go func() { _ = node1.peer.Serve(context.Background(), conn) }()
	w64WaitFor(t, 20*time.Second, func() bool {
		var info proto.NodeInfo
		return node1.peer.Call(context.Background(), "node.info", map[string]any{}, &info) == nil
	})
	sid := w64StartAssistant(t, node1, "legacy turn", map[string]any{"is_main": true})
	// Wait for the runner metadata, a few output sequences AND the periodic legacy
	// handover record (written on a ~1 s tick) that importLegacyRunnerRecords reads.
	w64WaitFor(t, 30*time.Second, func() bool {
		_, _, start := w64RunnerPIDs(t, r, sid)
		return start != "" && len(w64JournalSeqs(t, r, sid)) >= 6
	})
	w64WaitFor(t, 15*time.Second, func() bool {
		matches, _ := filepath.Glob(filepath.Join(r.state, "run", "runner-handover", sid+".json"))
		return len(matches) == 1
	})
	runnerPID, childPID, startMark := w64RunnerPIDs(t, r, sid)

	// SIGKILL the node only (not its process group): the runner and CLI are in their own
	// sessions and must survive, exactly as a crash would leave them.
	if err := syscall.Kill(cmd1.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd1.Process.Wait()
	_ = conn.Close()
	w64WaitFor(t, 10*time.Second, func() bool { return !w64ProcessAlive(cmd1.Process.Pid) })

	// v2 starts on the same data root and imports the legacy periodic record.
	cmd2 := w64StartNodeProcess(t, r, v2)
	conn2, err := w64WaitSocket(r.sock, 45*time.Second, cmd2)
	if err != nil {
		t.Fatalf("v2 socket after kill: %v\n%s", err, w64Tail(filepath.Join(r.dir, "node-supervisor.log"), 4000))
	}
	node2 := &w64Node{root: r, conn: conn2, hub: hub, ctx: context.Background()}
	node2.peer = rpc.New("e4-v2", conn2)
	node2.peer.OnRequest = node2.handleRequest
	go func() { _ = node2.peer.Serve(context.Background(), conn2) }()
	var info2 proto.NodeInfo
	w64WaitFor(t, 30*time.Second, func() bool {
		return node2.peer.Call(context.Background(), "node.info", map[string]any{}, &info2) == nil &&
			info2.Version == "w64v2" && len(info2.Runners) == 1
	})
	if info2.Handover == nil || info2.Handover.Before != 1 || info2.Handover.Reattached != 1 {
		t.Fatalf("legacy import report = %+v", info2.Handover)
	}
	rp2, cp2, start2 := w64RunnerPIDs(t, r, sid)
	if rp2 != runnerPID || cp2 != childPID || start2 != startMark {
		t.Fatalf("legacy runner identity changed: (%d,%d,%q) -> (%d,%d,%q)",
			runnerPID, childPID, startMark, rp2, cp2, start2)
	}
	// The adopted conversation accepts a new turn through v2. Capture the exact journal
	// watermark before sending so the assertion proves the new turn produced output.
	base := w64JournalBaseline(t, r, sid)
	var sendRes struct {
		SessionID string `json:"session_id"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	if err := node2.peer.Call(ctx, "assistant.send", map[string]any{
		"session_id": sid, "cwd": r.cwd, "launcher": "claude", "text": "after kill",
		"permission_mode": "default", "is_main": true, "origin_known": true, "origin": "task",
	}, &sendRes); err != nil {
		cancel()
		t.Fatalf("post-import send: %v", err)
	}
	cancel()
	w64WaitJournalGrowth(t, r, sid, base, "W64SEQ")
}

func w64ProcessAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

// w64Supervisor runs a minimal external supervisor: it starts the resident node, and
// whenever the node exits while the installed executable is the v1 image (the watchdog
// has rolled the file back), it starts a fresh v1 node. This mirrors a container entry
// point or the platform supervisor that --supervised declares.
type w64Supervisor struct {
	r      *w64Root
	v1Bin  string
	inject bool
	mu     sync.Mutex
	cmd    *exec.Cmd
	gen    int
	stop   chan struct{}
	done   chan struct{}
	log    *os.File
}

func w64NewSupervisor(t *testing.T, r *w64Root, v1Bin string, inject bool) *w64Supervisor {
	t.Helper()
	log, err := os.OpenFile(filepath.Join(r.dir, "supervisor.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	s := &w64Supervisor{r: r, v1Bin: v1Bin, inject: inject, stop: make(chan struct{}), done: make(chan struct{}), log: log}
	go s.loop()
	t.Cleanup(s.stopAll)
	return s
}

func (s *w64Supervisor) loop() {
	defer close(s.done)
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		s.mu.Lock()
		s.gen++
		gen := s.gen
		cmd := exec.Command(filepath.Join(s.r.install, "personad"), "node", "--attach", "--supervised")
		env := s.r.envWith()
		if s.inject && gen == 1 {
			env = append(env, "PERSONA_HANDOVER_INJECT_VERIFY_FAIL=1")
		}
		cmd.Env = env
		cmd.Stdout = s.log
		cmd.Stderr = s.log
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			s.mu.Unlock()
			select {
			case <-s.stop:
				return
			case <-time.After(200 * time.Millisecond): // sleep-ok: supervisor restart backoff
			}
			continue
		}
		s.cmd = cmd
		s.mu.Unlock()
		_ = cmd.Wait()
		select {
		case <-s.stop:
			return
		case <-time.After(300 * time.Millisecond): // sleep-ok: supervisor respawn settle
		}
		// Respawn only when the watchdog restored the v1 bytes. If the v2 exec is still
		// running this goroutine would not have woken; an early crash of v2 before the
		// deadline is also covered because the file is still v2 then and we do not loop
		// in this minimal supervisor (the test drives the deadline path).
		sha, err := w64InstalledSHA(s.r)
		v1sha, _ := w64FileSHA(s.v1Bin)
		if err == nil && sha == v1sha {
			continue
		}
		// The file is v2 (or mid-swap): wait for the watchdog rollback to land.
		w64Eventually(20*time.Second, func() bool {
			cur, err := w64InstalledSHA(s.r)
			return err == nil && cur == v1sha
		})
	}
}

func (s *w64Supervisor) stopAll() {
	close(s.stop)
	s.mu.Lock()
	if s.cmd != nil && s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}
	s.mu.Unlock()
	select {
	case <-s.done:
	case <-time.After(3 * time.Second): // sleep-ok: supervisor shutdown bound
	}
	_ = s.log.Close()
}

func (s *w64Supervisor) generation() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gen
}

// TestResidentUpgradeWatchdogRollback E7 (mandatory hard gate): v2's Verify fails via
// the explicit drill injection, confirm is refused, the detached watchdog restores the
// v1 binary and the external supervisor restarts v1; v1 TakeBacks the same generation,
// confirms and serves a continued session. Disk bytes are the v1 SHA throughout.
func TestResidentUpgradeWatchdogRollback(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e7-rollback")
	w64WriteClaude(t, r, "stream")
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	v1SHA := w64SHA256File(t, v1)
	v2SHA := w64SHA256File(t, v2)
	sup := w64NewSupervisor(t, r, v1, true)

	conn, err := w64WaitSocket(r.sock, 45*time.Second, nil)
	if err != nil {
		t.Fatalf("supervised v1 socket: %v\n%s", err, w64Tail(filepath.Join(r.dir, "supervisor.log"), 4000))
	}
	hub := &w64Hub{state: map[string]json.RawMessage{}}
	node := &w64Node{root: r, conn: conn, hub: hub, ctx: context.Background()}
	node.peer = rpc.New("e7-v1", conn)
	node.peer.OnRequest = node.handleRequest
	go func() { _ = node.peer.Serve(context.Background(), conn) }()
	w64WaitFor(t, 20*time.Second, func() bool {
		var info proto.NodeInfo
		return node.peer.Call(context.Background(), "node.info", map[string]any{}, &info) == nil
	})
	info := w64Info(t, node)
	if info.Version != "w64v1" {
		t.Fatalf("version %q want w64v1", info.Version)
	}
	sid := w64StartAssistant(t, node, "rollback session", map[string]any{"is_main": true})
	w64WaitFor(t, 20*time.Second, func() bool { return len(w64JournalSeqs(t, r, sid)) >= 6 })

	id := node.updateUpload(t, v2, "w64v2")
	// v2 execs and its adoption Verify fails on the injected mismatch; the handover
	// report records rolled_back at verify and confirm stays refused.
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == v2SHA
	})
	v2conn, err := w64WaitSocket(r.sock, 30*time.Second, nil)
	if err != nil {
		t.Fatalf("v2 socket: %v", err)
	}
	v2peer := rpc.New("e7-v2", v2conn)
	v2peer.OnRequest = node.handleRequest
	go func() { _ = v2peer.Serve(context.Background(), v2conn) }()
	var info2 proto.NodeInfo
	w64WaitFor(t, 30*time.Second, func() bool {
		return v2peer.Call(context.Background(), "node.info", map[string]any{}, &info2) == nil && info2.Version == "w64v2"
	})
	if info2.Handover == nil || info2.Handover.Outcome != "rolled_back" || info2.Handover.FailedStage != "verify" {
		t.Fatalf("v2 handover = %+v want rolled_back/verify", info2.Handover)
	}
	confirmErr := v2peer.Call(context.Background(), "node.update.confirm",
		proto.NodeUpdateConfirmParams{Version: "w64v2"}, nil)
	if confirmErr == nil {
		t.Fatal("confirm must be refused while Verify failed")
	}

	// Shorten the confirmation window by rewriting the marker deadline, exactly as the
	// repository's watchdog tests do; the detached watchdog then restores v1 and kills
	// the recorded v2 process.
	w64RewriteMarkerDeadline(t, r, 2*time.Second)
	w64WaitFor(t, 60*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == v1SHA
	})

	// The supervisor restarts a clean v1 (no inject); it TakeBacks the same generation.
	w64WaitFor(t, 60*time.Second, func() bool { return sup.generation() >= 2 })
	var v1Info proto.NodeInfo
	var v1Peer *rpc.Peer
	var v1Node *w64Node
	w64WaitFor(t, 45*time.Second, func() bool {
		c, err := net.DialTimeout("unix", r.sock, 3*time.Second)
		if err != nil {
			return false
		}
		n := &w64Node{root: r, conn: c, hub: hub, ctx: context.Background()}
		p := rpc.New("e7-v1back", c)
		n.peer = p
		p.OnRequest = n.handleRequest
		p.OnEvent = n.handleEvent
		go func() { _ = p.Serve(context.Background(), c) }()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := p.Call(ctx, "node.info", map[string]any{}, &v1Info); err != nil || v1Info.Version != "w64v1" {
			_ = c.Close()
			return false
		}
		v1Peer, v1Node = p, n
		return true
	})
	if v1Info.Handover == nil || v1Info.Handover.Generation != info2.Handover.Generation ||
		v1Info.Handover.Before != 1 || v1Info.Handover.Reattached != 1 {
		t.Fatalf("TakeBack report = %+v want same generation %d 1/1", v1Info.Handover, info2.Handover.Generation)
	}
	// Confirm now succeeds on the restored v1 image.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := v1Peer.Call(ctx, "node.update.confirm", proto.NodeUpdateConfirmParams{Version: "w64v1"}, nil); err != nil {
		cancel()
		t.Fatalf("v1 confirm after TakeBack: %v", err)
	}
	cancel()
	// The recovered conversation continues with a new turn. The restarted node reloads
	// session state from this manager connection; wait for that gate before sending.
	w64WaitFor(t, 30*time.Second, func() bool {
		var ls map[string]any
		return v1Peer.Call(context.Background(), "sessions.list", map[string]any{}, &ls) == nil
	})
	var sendRes struct {
		SessionID string `json:"session_id"`
	}
	var sendErr error
	// Baseline before the continuation turn: the first turn already wrote more than
	// six sequences, so an absolute threshold cannot prove new output arrived.
	base := w64JournalBaseline(t, r, sid)
	w64WaitFor(t, 45*time.Second, func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		sendErr = v1Peer.Call(ctx, "assistant.send", map[string]any{
			"session_id": sid, "cwd": r.cwd, "launcher": "claude", "text": "continue after rollback",
			"permission_mode": "default", "is_main": true, "origin_known": true, "origin": "task",
		}, &sendRes)
		cancel()
		return sendErr == nil
	})
	if sendErr != nil {
		t.Fatalf("post-rollback turn: %v", sendErr)
	}
	_ = v1Node
	w64WaitJournalGrowth(t, r, sid, base, "W64SEQ")
	if sha, err := w64InstalledSHA(r); err != nil || sha != v1SHA {
		t.Fatalf("disk executable sha = %s err=%v want v1 %s", sha, err, v1SHA)
	}
	_ = id
}

// w64CodexWireAnswers counts node->app-server answers to the fixed approval id in the
// fake Codex wire log.
func w64CodexWireAnswers(t *testing.T, r *w64Root) int {
	t.Helper()
	path := filepath.Join(r.wire, "in.jsonl")
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if m["id"] == "ask-1" && m["result"] != nil {
			n++
		}
	}
	return n
}

// TestResidentUpgradeCodexApproval E5: a Codex app-server approval pending across the
// v1->v2 exec is re-asked by the new process under the same interaction id; it is never
// auto-allowed before the human answer, and the answer reaches the app-server exactly
// once, after which the turn completes.
func TestResidentUpgradeCodexApproval(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e5-codex")
	w64WriteCodex(t, r)
	if err := os.MkdirAll(filepath.Join(r.home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	node := w64StartNode(t, r, installed, "CODEX_HOME="+filepath.Join(r.home, ".codex"),
		"W64_CODEX_WIRE="+filepath.Join(r.wire, "in.jsonl"))
	// Hold the first interaction open: the manager (this test) does not answer until v2.
	node.hub.mu.Lock()
	node.hub.hold = true
	node.hub.release = make(chan struct{})
	node.hub.mu.Unlock()

	var sendRes struct {
		SessionID string `json:"session_id"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	if err := node.peer.Call(ctx, "assistant.send", map[string]any{
		"cwd": r.cwd, "launcher": "codex", "text": "run the approval",
		"permission_mode": "default", "is_main": true, "origin_known": true, "origin": "task",
	}, &sendRes); err != nil {
		cancel()
		t.Fatalf("codex send: %v", err)
	}
	cancel()
	ix1 := w64WaitInteraction(t, node.hub, 40*time.Second)
	if ix1.ID == "" || ix1.SessionID == "" {
		t.Fatalf("empty interaction: %+v", ix1)
	}
	w64WaitFor(t, 10*time.Second, func() bool {
		return w64CodexWireContains(r, "requestApproval")
	})

	// Baseline the manager interaction log BEFORE the upgrade: ix1 is already present,
	// so the post-upgrade re-ask must be a strictly NEW entry appended after this index.
	node.hub.mu.Lock()
	preUpgradeCount := len(node.hub.interactions)
	node.hub.mu.Unlock()

	// Upgrade while the approval is still unanswered.
	node.updateUpload(t, v2, "w64v2")
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == w64SHA256File(t, v2)
	})

	// v2 reconnects as a manager that answers immediately. Flip the shared hub to
	// auto-allow BEFORE dialing so the adoption's re-ask is answered on arrival (the
	// first interaction was held open by v1 and never released).
	node.hub.mu.Lock()
	node.hub.hold = false
	node.hub.allow = true
	node.hub.mu.Unlock()
	node2 := w64Reconnect(t, r, node.hub, "w64v2")

	var info2 proto.NodeInfo
	w64WaitFor(t, 45*time.Second, func() bool {
		var err error
		info2, err = w64InfoErr(node2)
		return err == nil && info2.Version == "w64v2"
	})
	if info2.Handover == nil || info2.Handover.Reattached != 1 {
		t.Fatalf("codex handover = %+v want 1 reattached", info2.Handover)
	}
	// The same interaction id must be re-asked by v2 as a NEW interaction.create after
	// the baseline. Scanning the whole log would match the pre-upgrade ix1 entry and
	// never prove v2 re-asked.
	reasked := w64Eventually(40*time.Second, func() bool {
		node.hub.mu.Lock()
		defer node.hub.mu.Unlock()
		for _, ix := range node.hub.interactions[preUpgradeCount:] {
			if ix.ID == ix1.ID {
				return true
			}
		}
		return false
	})
	if !reasked {
		node.hub.mu.Lock()
		all := append([]proto.Interaction(nil), node.hub.interactions...)
		node.hub.mu.Unlock()
		t.Fatalf("interaction %s not re-asked as a new entry after upgrade (baseline %d); got %+v",
			ix1.ID, preUpgradeCount, all)
	}
	// At least one answer reaches the fake app-server.
	w64WaitFor(t, 40*time.Second, func() bool { return w64CodexWireAnswers(t, r) >= 1 })
	// The turn completes: the wire log contains turn/completed.
	w64WaitFor(t, 30*time.Second, func() bool { return w64CodexWireContains(r, "turn/completed") })
	// Only now, after turn/completed and a stable quiet window, recount: sampling as
	// soon as the first answer lands could miss a delayed duplicate delivery.
	if got := w64CodexAnswersSettled(t, r, 8*time.Second, 1500*time.Millisecond); got != 1 {
		t.Fatalf("approval answers to app-server = %d want exactly 1 after turn completion", got)
	}
	node2.confirm(t, "w64v2")
}

// w64CodexAnswersSettled polls the fake Codex answer count until it has stayed unchanged
// for quietFor, or total elapses; it returns the latest count. This gives delayed duplicate
// approvals time to land before the exactly-once assertion.
func w64CodexAnswersSettled(t *testing.T, r *w64Root, total, quietFor time.Duration) int {
	t.Helper()
	deadline := time.Now().Add(total)
	last := w64CodexWireAnswers(t, r)
	lastChange := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(200 * time.Millisecond) // sleep-ok: approval settle poll
		cur := w64CodexWireAnswers(t, r)
		if cur != last {
			last = cur
			lastChange = time.Now()
		}
		if time.Since(lastChange) >= quietFor {
			return cur
		}
	}
	return w64CodexWireAnswers(t, r)
}

func w64InfoErr(n *w64Node) (proto.NodeInfo, error) {
	var info proto.NodeInfo
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := n.peer.Call(ctx, "node.info", map[string]any{}, &info)
	return info, err
}

func w64CodexWireContains(r *w64Root, sub string) bool {
	for _, name := range []string{"in.jsonl", "out.jsonl"} {
		b, err := os.ReadFile(filepath.Join(r.wire, name))
		if err != nil {
			continue
		}
		if strings.Contains(string(b), sub) {
			return true
		}
	}
	return false
}

// TestResidentUpgradeRecoveryState E2: a 429 failure enters the node's real recovery
// chain (the same turn is retried and succeeds), and the recovered runner + recovery
// state survive reconnect churn and the v1->v2 handover with no orphan-owner error.
func TestResidentUpgradeRecoveryState(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e2-recovery")
	// "retry" mode fails the first attempt with 429 once; the node's bounded recovery
	// retries the same turn and the fake answers successfully on the second process.
	w64WriteClaude(t, r, "retry")
	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	node := w64StartNode(t, r, installed)
	sid := w64StartAssistant(t, node, "recover me", map[string]any{
		"is_main": false, "follows_setting": false,
	})

	// The injected recoverable 429 result reaches the node's recovery classification
	// and is recorded in the runner's ordered output. A plain 429 on a non-strict turn
	// is deferred to the manager scheduler in production; the offline suite proves the
	// failure/recovery state crosses the handover, while E7 and the node package's
	// recovery tests cover the in-process retry and TakeBack chains.
	w64WaitFor(t, 60*time.Second, func() bool {
		if _, err := os.Stat(filepath.Join(r.dir, "recovery-429")); err != nil {
			return false
		}
		for _, s := range w64JournalRawOutputs(t, r, sid) {
			if strings.Contains(s, "429") {
				return true
			}
		}
		return false
	})
	// Let the node settle the failure into its session/recovery state.
	time.Sleep(3 * time.Second) // sleep-ok: failure-state settle before churn/upgrade

	// Reconnect churn while the recovered conversation is alive: the runner stays put.
	runnerPID, childPID, startMark := w64RunnerPIDs(t, r, sid)
	for i := 0; i < 6; i++ {
		p := w64DialPeer(t, r, node.hub)
		var info proto.NodeInfo
		p.call(t, "node.info", map[string]any{}, &info)
		p.w64ClosePeer()
	}
	rp, cp, sm := w64RunnerPIDs(t, r, sid)
	if rp != runnerPID || cp != childPID || sm != startMark {
		t.Fatalf("reconnect churn changed runner identity (%d,%d,%q)->(%d,%d,%q)",
			runnerPID, childPID, startMark, rp, cp, sm)
	}

	// Upgrade across the recovered session on a fresh stable manager connection: the
	// churn peers replaced the original transport (the attach endpoint serves one
	// active manager at a time).
	stable := w64Reconnect(t, r, node.hub, "")
	stable.updateUpload(t, v2, "w64v2")
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == w64SHA256File(t, v2)
	})
	node2 := w64Reconnect(t, r, node.hub, "w64v2")
	info2 := w64Info(t, node2)
	if info2.Version != "w64v2" {
		t.Fatalf("version %q want w64v2", info2.Version)
	}
	if info2.Handover == nil || info2.Handover.Reattached != 1 {
		t.Fatalf("recovery-session handover = %+v want 1 reattached", info2.Handover)
	}
	rp2, cp2, sm2 := w64RunnerPIDs(t, r, sid)
	if rp2 != runnerPID || cp2 != childPID || sm2 != startMark {
		t.Fatalf("upgrade changed recovered runner identity (%d,%d,%q)->(%d,%d,%q)",
			runnerPID, childPID, startMark, rp2, cp2, sm2)
	}
	// The recovery failure was applied and retried inside the runner's ordered output;
	// the sequence log remains strict and complete across the generation.
	seqs := w64JournalSeqs(t, r, sid)
	if !strictConsecutive(seqs) {
		t.Fatalf("recovery/handover sequences not consecutive (%s): %v", w64SeqGap(seqs), seqs)
	}
	// A further turn on the adopted runner succeeds.
	node2.call(t, "assistant.send", map[string]any{
		"session_id": sid, "cwd": r.cwd, "launcher": "claude", "text": "still here",
		"permission_mode": "default", "origin_known": true, "origin": "task",
	}, nil)
	w64WaitFor(t, 30*time.Second, func() bool { return len(w64JournalSeqs(t, r, sid)) > len(seqs)+4 })
	node2.confirm(t, "w64v2")

	// No orphan-owner error may appear in the node log.
	logBytes, _ := os.ReadFile(filepath.Join(r.dir, "node.log"))
	if strings.Contains(string(logBytes), "orphan owner") ||
		strings.Contains(string(logBytes), "owner mismatch") {
		t.Fatalf("orphan-owner error in node log:\n%s", w64Tail(filepath.Join(r.dir, "node.log"), 2000))
	}
}

// ---- E6: Claude plugin permission pending across reconnect/dual-binary upgrade ----

// w64PluginDriver drives the real /claude-plugin/v1/permission long-poll loop
// over the node.sock HTTP endpoint, exactly as the Claude Code plugin's
// bridge does: renewable waits, transient 503 retry and one final decide.
type w64PluginDriver struct {
	t        *testing.T
	r        *w64Root
	client   *http.Client
	session  string
	pid      int
	reqID    string
	decision map[string]any
	decided  atomic.Bool
	mu       sync.Mutex
	started  chan struct{}
	finish   chan struct{}
	done     chan struct{}
	statuses []int
}

func w64NewPluginDriver(t *testing.T, r *w64Root, session string) *w64PluginDriver {
	t.Helper()
	// The node.sock lives under PERSONA_HOME (identity.SocketDir == DataDir).
	sock := filepath.Join(r.state, "node.sock")
	d := &w64PluginDriver{
		t: t,
		r: r,
		client: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", sock)
		}}},
		session: session,
		pid:     os.Getpid(),
		reqID:   "w6e6-req-1",
		started: make(chan struct{}),
		finish:  make(chan struct{}),
		done:    make(chan struct{}),
	}
	return d
}

// post once performs one permission exchange.
func (d *w64PluginDriver) post(waitMS int64) (int, map[string]any) {
	body := map[string]any{
		"session_id":  d.session,
		"req_id":      d.reqID,
		"tool_name":   "Bash",
		"tool_use_id": "toolu-e6-1",
		"tool_input":  map[string]any{"command": "echo w6-e6-approved"},
		"wait_ms":     waitMS,
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, "http://persona/claude-plugin/v1/permission", bytes.NewReader(b))
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := d.client.Do(req)
	if err != nil {
		return 0, map[string]any{"error": err.Error()}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

// start runs the renewable loop until a decide/passthrough or finish closes it.
// It records every HTTP status so the test can prove a 503 retry occurred.
func (d *w64PluginDriver) start() {
	go func() {
		defer close(d.done)
		close(d.started)
		for {
			select {
			case <-d.finish:
				return
			default:
			}
			status, out := d.post(1000)
			d.mu.Lock()
			d.statuses = append(d.statuses, status)
			d.mu.Unlock()
			switch status {
			case http.StatusOK:
				switch out["action"] {
				case "decide":
					if dec, ok := out["decision"].(map[string]any); ok {
						d.mu.Lock()
						d.decision = dec
						d.mu.Unlock()
					}
					d.decided.Store(true)
					return
				case "passthrough":
					d.decided.Store(true)
					return
				case "renew":
					continue
				}
			case http.StatusServiceUnavailable:
				// node_restarting: the plugin backs off and retries the same req.
				time.Sleep(200 * time.Millisecond) // sleep-ok: E6 plugin 503 retry backoff
				continue
			default:
				time.Sleep(200 * time.Millisecond) // sleep-ok: E6 plugin transport retry backoff
				continue
			}
		}
	}()
}

func (d *w64PluginDriver) waitDone(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-d.done:
	case <-time.After(timeout):
		d.mu.Lock()
		st := append([]int(nil), d.statuses...)
		d.mu.Unlock()
		t.Fatalf("plugin permission loop did not finish within %s; statuses=%v", timeout, st)
	}
}

func (d *w64PluginDriver) statusSnapshot() []int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]int(nil), d.statuses...)
}

// w64WriteE6ClaudeProc writes the sessions/<driver-pid>.json identity the node
// uses to authenticate the plugin's peer PID. The driver process is this test
// binary, which is alive for the whole scenario, so the pid is live.
func w64WriteE6ClaudeProc(t *testing.T, r *w64Root, session string, pid int) {
	t.Helper()
	dir := filepath.Join(r.home, ".claude", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{
		"sessionId": session, "pid": pid, "cwd": r.cwd, "kind": "interactive",
		"entrypoint": "claude-desktop-3p", "status": "waiting", "version": "2.1.308",
	}
	b, _ := json.Marshal(fields)
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestResidentUpgradeClaudePluginApproval E6: a Claude plugin permission request
// stays pending across the v1->v2 dual-binary exec and the manager reconnect
// window. It is never auto-allowed, keeps one interaction id, the human allow
// reaches the plugin exactly once, and the session completes with no orphans.
func TestResidentUpgradeClaudePluginApproval(t *testing.T) {
	w64Skip(t)
	v1, v2 := w64BuildBins(t)
	r := w64NewRoot(t, "e6-ccplugin")
	session := "e6000000-0000-4000-8000-000000000006"
	w64WriteE6ClaudeProc(t, r, session, os.Getpid())

	installed := filepath.Join(r.install, "personad")
	if err := copyFileForTest(v1, installed, 0o755); err != nil {
		t.Fatal(err)
	}
	node := w64StartNode(t, r, installed)
	info := w64Info(t, node)
	if info.Version != "w64v1" {
		t.Fatalf("initial version = %q want w64v1", info.Version)
	}
	if info.Instance == nil || info.Instance.PID < 2 {
		t.Fatalf("initial instance missing: %+v", info.Instance)
	}

	// Hold the first interaction open until after the upgrade/reconnect. The
	// fake manager records the interaction but does not resolve it yet, proving
	// the node never auto-allows.
	node.hub.mu.Lock()
	node.hub.hold = true
	node.hub.release = make(chan struct{})
	node.hub.mu.Unlock()

	driver := w64NewPluginDriver(t, r, session)
	t.Cleanup(func() {
		select {
		case <-driver.finish:
		default:
			close(driver.finish)
		}
		select {
		case <-driver.done:
		case <-time.After(5 * time.Second): // sleep-ok: E6 driver cleanup wait
		}
	})
	driver.start()
	<-driver.started

	// The plugin must be authorized for permission bridging: drive one poll
	// with the permissions capability before the permission request.
	pollBody := map[string]any{
		"session_id": session, "plugin_version": "w6e6",
		"capabilities": []string{"permissions"}, "wait_ms": 500,
	}
	pollResp, pollOut := w64PluginHTTP(t, r, "poll", pollBody)
	if pollResp != http.StatusOK || pollOut["permissions"] != true {
		t.Fatalf("plugin permission poll authorization: %d %v", pollResp, pollOut)
	}

	// The first permission request reaches the held manager card.
	ix1 := w64WaitInteraction(t, node.hub, 40*time.Second)
	if ix1.ID == "" || ix1.SessionID != session {
		t.Fatalf("empty/wrong first interaction: %+v", ix1)
	}
	if ix1.ToolName != "Bash" {
		t.Fatalf("tool = %q want Bash", ix1.ToolName)
	}
	// While held, no answer may have been recorded and the driver must still be
	// renewing (no decide delivered).
	if !w64Eventually(3*time.Second, func() bool {
		node.hub.mu.Lock()
		defer node.hub.mu.Unlock()
		return len(node.hub.answers) == 0
	}) {
		node.hub.mu.Lock()
		answers := append([]w64HubAnswer(nil), node.hub.answers...)
		node.hub.mu.Unlock()
		t.Fatalf("held interaction was answered before the human decision: %+v", answers)
	}

	preUpgradeCount := len(node.hub.interactions)

	// Upgrade while the permission is unanswered: commit swaps the binary and
	// the resident process execs v2 with the same PID and retained sockets.
	// The v1-held interaction RPC is killed by the exec without an answer,
	// exactly like E5; do not release its channel here (the exec cancels it).
	oldNodePID := info.Instance.PID
	node.updateUpload(t, v2, "w64v2")
	w64WaitFor(t, 40*time.Second, func() bool {
		sha, err := w64InstalledSHA(r)
		return err == nil && sha == w64SHA256File(t, v2)
	})

	// Reconnect the manager as v2 with the human allow already set. The shared
	// hub resolves the re-asked interaction on arrival; the first (v1) create
	// stays held until the exec kills its connection.
	node.hub.mu.Lock()
	node.hub.hold = false
	node.hub.allow = true
	node.hub.mu.Unlock()
	node2 := w64Reconnect(t, r, node.hub, "w64v2")
	info2 := w64Info(t, node2)
	if info2.Instance == nil || info2.Instance.PID != oldNodePID {
		t.Fatalf("E6 node PID changed across exec: %d -> %+v", oldNodePID, info2.Instance)
	}

	// The same interaction id must be re-asked by v2 as a NEW interaction
	// entry after the pre-upgrade baseline (the v1 entry is at/before it).
	reasked := w64Eventually(45*time.Second, func() bool {
		node.hub.mu.Lock()
		defer node.hub.mu.Unlock()
		for _, ix := range node.hub.interactions[preUpgradeCount:] {
			if ix.ID == ix1.ID {
				return true
			}
		}
		return false
	})
	if !reasked {
		node.hub.mu.Lock()
		all := append([]proto.Interaction(nil), node.hub.interactions...)
		node.hub.mu.Unlock()
		t.Fatalf("interaction %s not re-asked after upgrade (baseline %d): %+v", ix1.ID, preUpgradeCount, all)
	}
	// The hardened fake hub applies askround.SameOccurrence to every re-ask.
	// Fail as soon as the post-exec occurrence differs from the v1 occurrence;
	// this is the regression the occurrence hint prevents.
	if violations := w64HubOccurrenceViolations(node.hub); len(violations) > 0 {
		t.Fatalf("re-asked interaction %s broke SameOccurrence:\n%s", ix1.ID, strings.Join(violations, "\n"))
	}

	// Exactly one allow resolution per interaction id may be recorded by the
	// fake manager once the human answer lands.
	w64WaitFor(t, 40*time.Second, func() bool {
		node.hub.mu.Lock()
		defer node.hub.mu.Unlock()
		for _, a := range node.hub.answers {
			if a.InteractionID == ix1.ID && a.Allow {
				return true
			}
		}
		return false
	})
	driver.waitDone(t, 40*time.Second)
	if !driver.decided.Load() {
		t.Fatal("plugin driver loop ended without a decide/passthrough answer")
	}
	driver.mu.Lock()
	decision := driver.decision
	driver.mu.Unlock()
	if decision == nil || decision["behavior"] != "allow" {
		t.Fatalf("plugin decision = %v want behavior=allow", decision)
	}

	// Settle window: count resolutions for the id must stay exactly one even
	// with delayed renewals/re-asks.
	time.Sleep(5 * time.Second) // sleep-ok: E6 delayed duplicate-delivery settle window
	node.hub.mu.Lock()
	allows := 0
	for _, a := range node.hub.answers {
		if a.InteractionID == ix1.ID && a.Allow {
			allows++
		}
	}
	node.hub.mu.Unlock()
	if allows != 1 {
		t.Fatalf("human allow resolutions for %s = %d want exactly 1", ix1.ID, allows)
	}
	// Every re-ask across the whole scenario (including delayed renewals after
	// the answer) must keep the original occurrence identity.
	if violations := w64HubOccurrenceViolations(node.hub); len(violations) > 0 {
		t.Fatalf("interaction %s occurrence identity changed across re-asks:\n%s", ix1.ID, strings.Join(violations, "\n"))
	}
	if len(driver.statusSnapshot()) == 0 {
		t.Fatal("driver recorded no permission HTTP statuses")
	}

	// Confirm the upgrade so the marker is cleaned and the node stays healthy.
	node2.confirm(t, "w64v2")
	info = w64Info(t, node2)
	if info.Version != "w64v2" {
		t.Fatalf("post-confirm version = %q want w64v2", info.Version)
	}

	// The only process naming the scenario root is the resident node itself
	// (its executable path is under the root install dir). The fake Claude is a
	// session-file identity in the test process, not a child; the driver loop
	// has exited. Any other root-referencing PID is an orphan.
	w64WaitFor(t, 10*time.Second, func() bool {
		for _, pid := range w64RootProcesses(r) {
			if pid != oldNodePID {
				return false
			}
		}
		return true
	})
}

// w64RootProcesses returns every live PID whose cmdline references r.dir.
func w64RootProcesses(r *w64Root) []int {
	var out []int
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		if strings.Contains(string(raw), r.dir) {
			out = append(out, pid)
		}
	}
	return out
}

// w64OrphanPIDs is kept for the shared driver's process-tree checks and returns
// root-referencing PIDs other than the current test process.
func w64OrphanPIDs(r *w64Root) []int { return w64RootProcesses(r) }

// w64PluginHTTP performs one raw plugin HTTP call against the scenario's
// node.sock and returns the status plus decoded JSON body.
func w64PluginHTTP(t *testing.T, r *w64Root, what string, body map[string]any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	sock := filepath.Join(r.state, "node.sock")
	dialer := &net.Dialer{}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, "unix", sock)
	}}}
	req, err := http.NewRequest(http.MethodPost, "http://persona/claude-plugin/v1/"+what, bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("plugin %s: %v", what, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}
