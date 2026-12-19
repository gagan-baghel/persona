package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/runtimepkg"
)

func startOpencodeHello(t *testing.T, ctx context.Context, host *RuntimeHost, runtimeID, instance string) (net.Conn, <-chan error) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go host.serve(ctx, server)
	peer := rpc.New("test", client)
	go peer.Serve(ctx, client)
	hello := make(chan error, 1)
	go func() {
		hello <- peer.Call(ctx, "runtime.hello", map[string]any{
			"runtime":  runtimeID,
			"agent":    "opencode",
			"name":     "opencode",
			"instance": instance,
		}, nil)
	}()
	return client, hello
}

func TestFindOpencodeExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable mode fixture")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	localBinDir := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBinDir, 0o755); err != nil {
		t.Fatal(err)
	}
	localBin := filepath.Join(localBinDir, "opencode")
	if err := os.WriteFile(localBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	envBin := filepath.Join(dir, "custom-opencode")
	if err := os.WriteFile(envBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	altBin := filepath.Join(dir, "alt-opencode")
	if err := os.WriteFile(altBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(dir, "empty-path"))
	t.Setenv("PERSONA_OPENCODE_BIN", envBin)
	t.Setenv("OPENCODE_BIN", altBin)
	if got := findOpencodeExecutable(); got != envBin {
		t.Fatalf("PERSONA_OPENCODE_BIN: got %q, want %q", got, envBin)
	}

	t.Setenv("PERSONA_OPENCODE_BIN", "")
	if got := findOpencodeExecutable(); got != altBin {
		t.Fatalf("OPENCODE_BIN: got %q, want %q", got, altBin)
	}

	t.Setenv("OPENCODE_BIN", "")
	if got := findOpencodeExecutable(); got != localBin {
		t.Fatalf("~/.local/bin/opencode: got %q, want %q", got, localBin)
	}
}

func TestOpencodeBridgeDisabledSwitch(t *testing.T) {
	swap(t, &opencodeBridgeProbeEvery, 30*time.Second)
	swap(t, &findOpencodeExecutable, func() string { return "opencode" })
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "0")

	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{}, 1)
		swap(t, &opencodeBridgeCommand, func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
			started <- struct{}{}
			return nil, errors.New("should not start")
		})
		host := testRuntimeHost(t, "test", "runtime.sock")
		host.setOpencodeBridge(true)
		defer host.setOpencodeBridge(false)
		synctest.Wait()
		select {
		case <-started:
			t.Fatal("started while PERSONA_BUILTIN_OPENCODE=0")
		default:
		}
	})
}

func TestOpencodeBridgeWakesOnExternalDisconnect(t *testing.T) {
	swap(t, &opencodeBridgeProbeEvery, 30*time.Second)
	swap(t, &findOpencodeExecutable, func() string { return "opencode" })
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")

	synctest.Test(t, func(t *testing.T) {
		start := make(chan struct{}, 1)
		swap(t, &opencodeBridgeCommand, func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
			start <- struct{}{}
			return nil, errors.New("test companion")
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := testRuntimeHost(t, "test", "runtime.sock")
		client, hello := startOpencodeHello(t, ctx, host, "opencode", "external")
		if err := <-hello; err != nil {
			t.Fatal(err)
		}
		host.setOpencodeBridge(true)
		defer host.setOpencodeBridge(false)
		synctest.Wait()
		select {
		case <-start:
			t.Fatal("started while external opencode companion was connected")
		default:
		}
		_ = client.Close()
		select {
		case <-start:
		case <-time.After(100 * time.Millisecond):
			t.Fatal("builtin opencode did not resume within 100ms of external disconnect")
		}
	})
}

func TestOpencodeBridgeYieldsToServePlugin(t *testing.T) {
	swap(t, &opencodeBridgeProbeEvery, 30*time.Second)
	swap(t, &findOpencodeExecutable, func() string { return "opencode" })
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")

	synctest.Test(t, func(t *testing.T) {
		start := make(chan struct{}, 1)
		swap(t, &opencodeBridgeCommand, func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
			start <- struct{}{}
			return nil, errors.New("test companion")
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		host := testRuntimeHost(t, "test", "runtime.sock")
		plugin, hello := startOpencodeHello(t, ctx, host, "opencode-4242", "opencode-4242")
		if err := <-hello; err != nil {
			t.Fatal(err)
		}
		host.setOpencodeBridge(true)
		defer host.setOpencodeBridge(false)
		synctest.Wait()
		select {
		case <-start:
			t.Fatal("started while active opencode serve plugin was connected")
		default:
		}
		_ = plugin.Close()
		select {
		case <-start:
		case <-time.After(100 * time.Millisecond):
			t.Fatal("builtin opencode did not resume within 100ms of plugin disconnect")
		}
	})
}

func TestOpencodeBridgeSupervisesAndYieldsToExternalAndPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fixture")
	}
	dir := t.TempDir()
	marks := filepath.Join(dir, "starts")
	swap(t, &opencodeBridgeRestartMin, 10*time.Millisecond)
	swap(t, &opencodeBridgeProbeEvery, 10*time.Millisecond)
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")
	var probes atomic.Int32
	swap(t, &findOpencodeExecutable, func() string {
		probes.Add(1)
		return "/opt/agent/bin/opencode"
	})
	instances := make(chan string, 4)
	swap(t, &opencodeBridgeCommand, func(ctx context.Context, rh *RuntimeHost, opencodeBin, instance string) (*exec.Cmd, error) {
		instances <- instance
		return markedUntilTerm(marks, opencodeBin), nil
	})

	n, hub := runtimeNode(t)
	assistantHub(hub)
	n.runtimeHost.setOpencodeBridge(true)
	defer n.runtimeHost.setOpencodeBridge(false)

	builtinInstance := <-instances
	waitFor(t, "built-in opencode companion started", func() bool { return len(starts(marks)) == 1 })
	if got := starts(marks); got[0] != "/opt/agent/bin/opencode" {
		t.Fatalf("unexpected opencode binary: %v", got)
	}

	// Register the built-in companion connection.
	builtinHello := assistantRuntimeHello()
	builtinHello["runtime"], builtinHello["agent"], builtinHello["launcher"], builtinHello["instance"] = "opencode", "opencode", "opencode", builtinInstance
	builtin := dialRuntime(t, n, builtinHello)
	defer builtin.conn.Close()

	// An active opencode serve plugin (`opencode-7777`) connects: built-in yields and stops cleanly.
	pluginHello := map[string]any{
		"runtime":  "opencode-7777",
		"agent":    "opencode",
		"name":     "opencode",
		"instance": "opencode-7777",
		"caps":     map[string]any{"send": true, "interrupt": true},
	}
	plugin := dialRuntime(t, n, pluginHello)
	waitWithin(t, time.Second, "built-in opencode companion yielded to plugin", func() bool {
		got := starts(marks)
		return len(got) == 2 && got[1] == "stopped"
	})
	// The yielded built-in runtime connection must be evicted so opencodeConnected does not misclassify it as external.
	waitWithin(t, time.Second, "yielded built-in opencode connection closed", func() bool {
		select {
		case <-builtin.peer.Done():
			return true
		default:
			return false
		}
	})

	// While plugin stays connected, built-in stays off.
	probesBefore := probes.Load()
	waitFor(t, "probed while opencode plugin connected", func() bool { return probes.Load() >= probesBefore+2 })
	if got := starts(marks); len(got) != 2 {
		t.Fatalf("built-in companion restarted while plugin connected: %v", got)
	}

	// Once plugin disconnects, built-in resumes.
	_ = plugin.conn.Close()
	waitFor(t, "built-in opencode companion resumed after plugin disconnect", func() bool { return len(starts(marks)) == 3 })
	n.runtimeHost.setOpencodeBridge(false)
	if got := starts(marks); len(got) != 4 || got[3] != "stopped" {
		t.Fatalf("resumed opencode companion was not stopped cleanly: %v", got)
	}
}

func TestOpencodeSlowHelloLeavesChildAndHealthySocketInPlace(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("early checks are for the Unix runtime socket")
	}
	oldCmd := opencodeBridgeCommand
	t.Cleanup(func() { opencodeBridgeCommand = oldCmd })
	opencodeBridgeCommand = func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", "read unused"), nil
	}
	shortHome(t)
	config := DefaultLocalConfig()
	transport, err := OpenResidentTransport(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	rh := NewRuntimeHost("test", config.DataDir, config.RuntimePath)
	_, stop := transport.sockets.startLocal(t.Context(), config, rh, newStandby(nil, t.Logf), t.Logf)
	defer stop()
	before, err := os.Lstat(rh.path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = rh.runOpencodeBridge(ctx, "test-opencode", nil)
	}()
	defer func() { cancel(); <-done }()
	waitWithin(t, companionHelloGrace+3*time.Second, "early socket check", func() bool {
		rh.mu.Lock()
		defer rh.mu.Unlock()
		return !rh.lastCompanionCheck.IsZero()
	})
	select {
	case <-done:
		t.Fatal("the slow companion was stopped")
	default:
	}
	instance := rh.builtinOpencodeInstance()
	rt := dialRuntimeAt(t, rh.path, map[string]any{"runtime": opencodeRuntimeID, "instance": instance})
	defer rt.conn.Close()
	if active, ok := rh.reg.activeInstance(opencodeRuntimeID); !ok || active != instance {
		t.Fatalf("the late hello did not register %q (active %q)", instance, active)
	}
	after, err := os.Lstat(rh.path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("health check changed the healthy endpoint: %v", err)
	}
}

func TestOpencodeBridgeCommandExtractsAndPassesFlags(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fixture")
	}
	dir := t.TempDir()
	pkgRoot := filepath.Join(dir, "pkgs", opencodePackage)
	for rel, body := range map[string]string{
		"opencode/package.json":     `{"type":"module"}`,
		"opencode/index.js":         "export default {}\n",
		"opencode/companion.mjs":    "console.log('ok')\n",
		"opencode/lib/companion.js": "export {}\n",
		"runtime-sdk/package.json":  `{"type":"module"}`,
		"runtime-sdk/index.js":      "export {}\n",
	} {
		p := filepath.Join(pkgRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fakeNode := filepath.Join(dir, "node-22")
	if err := os.WriteFile(fakeNode, []byte("#!/bin/sh\nprintf 22.19.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(runtimepkg.OverrideEnv, filepath.Join(dir, "pkgs"))
	t.Setenv("PERSONA_NODEJS", fakeNode)

	sock := filepath.Join(dir, "state", "runtime.sock")
	rh := testRuntimeHost(t, "test", sock)
	cmd, err := opencodeBridgeCommand(context.Background(), rh, "/usr/local/bin/opencode", "builtin-opencode-1-1")
	if err != nil {
		t.Fatalf("opencodeBridgeCommand: %v", err)
	}
	wantPrefix := filepath.Join(dir, "state", "runtime-packages", opencodePackage) + string(filepath.Separator)
	if !strings.HasPrefix(cmd.Dir, wantPrefix) {
		t.Fatalf("cmd.Dir = %q, want prefix %q", cmd.Dir, wantPrefix)
	}
	if _, err := os.Stat(filepath.Join(cmd.Dir, "opencode", "companion.mjs")); err != nil {
		t.Fatalf("unpacked companion.mjs missing: %v", err)
	}
	for _, flag := range []string{"--socket", sock, "--bin", "/usr/local/bin/opencode", "--no-update", "--parent-stdin", "--instance", "builtin-opencode-1-1"} {
		if !slices.Contains(cmd.Args, flag) {
			t.Fatalf("cmd.Args %v missing %q", cmd.Args, flag)
		}
	}
}

// fakeOpencodeClock replaces the restart loop's clock: every wait returns at once and moves the clock on by its length,
// so a test sees an hour of restarts without waiting for it.
type fakeOpencodeClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
}

func useFakeOpencodeClock(t *testing.T) *fakeOpencodeClock {
	t.Helper()
	c := &fakeOpencodeClock{now: time.Unix(1_700_000_000, 0)}
	oldNow, oldAfter := opencodeBridgeNow, opencodeBridgeAfter
	t.Cleanup(func() { opencodeBridgeNow, opencodeBridgeAfter = oldNow, oldAfter })
	opencodeBridgeNow = func() time.Time {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.now
	}
	opencodeBridgeAfter = func(d time.Duration) <-chan time.Time {
		c.mu.Lock()
		c.now = c.now.Add(d)
		c.waits = append(c.waits, d)
		fired := make(chan time.Time, 1)
		fired <- c.now
		c.mu.Unlock()
		return fired
	}
	return c
}

func (c *fakeOpencodeClock) recorded() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

// #12848: a companion that exits before it ever reaches runtime.sock (there, an entry check that skipped main() under
// a symlinked home: exit 0, no output) is logged with its exit status and how long it ran, and is retried with a wait
// that keeps doubling up to an hour instead of once a minute for good.
func TestOpencodeBridgeBacksOffCompanionThatNeverConnects(t *testing.T) {
	oldFind, oldCmd := findOpencodeExecutable, opencodeBridgeCommand
	t.Cleanup(func() { findOpencodeExecutable, opencodeBridgeCommand = oldFind, oldCmd })
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")
	findOpencodeExecutable = func() string { return "opencode" }
	clock := useFakeOpencodeClock(t)

	const runs = 16
	startedAt := make(chan time.Time, 64)
	opencodeBridgeCommand = func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
		select {
		case startedAt <- opencodeBridgeNow():
		default:
		}
		if runtime.GOOS == "windows" {
			return exec.Command("cmd", "/c", "exit 0"), nil
		}
		return exec.Command("/bin/sh", "-c", "exit 0"), nil
	}

	host := testRuntimeHost(t, "test", "runtime.sock")
	logs := &lockedLog{}
	host.logger = log.New(logs, "", 0)
	host.setOpencodeBridge(true)
	var starts []time.Time
	for len(starts) < runs {
		select {
		case at := <-startedAt:
			starts = append(starts, at)
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d companion starts", len(starts))
		}
	}
	host.setOpencodeBridge(false)

	if got := logs.String(); !strings.Contains(got, "companion exited (exit status 0) after ") || !strings.Contains(got, "without connecting to runtime.sock") {
		t.Fatalf("no log for the companion that exited without connecting:\n%s", got)
	}
	inFirstHour := 0
	for _, at := range starts {
		if at.Sub(starts[0]) < time.Hour {
			inFirstHour++
		}
	}
	if inFirstHour > 13 {
		t.Fatalf("%d starts within the first hour, want at most 13 (waits %v)", inFirstHour, clock.recorded())
	}
	waits := clock.recorded()
	if len(waits) < runs-1 || waits[runs-2] != time.Hour {
		t.Fatalf("waits do not reach an hour: %v", waits)
	}
}

// A companion that reached runtime.sock and then exits is restarted as before: the wait never passes a minute and the
// never-connected line is not logged.
func TestOpencodeBridgeConnectedCompanionKeepsMinuteCap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell script fixture")
	}
	oldFind, oldCmd := findOpencodeExecutable, opencodeBridgeCommand
	t.Cleanup(func() { findOpencodeExecutable, opencodeBridgeCommand = oldFind, oldCmd })
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")
	findOpencodeExecutable = func() string { return "opencode" }
	clock := useFakeOpencodeClock(t)

	dir := t.TempDir()
	instances := make(chan string, 1)
	opencodeBridgeCommand = func(_ context.Context, _ *RuntimeHost, _, instance string) (*exec.Cmd, error) {
		instances <- instance
		// Runs until the test has said hello as this instance and left again, then exits 0.
		gate := filepath.Join(dir, instance)
		return exec.Command("/bin/sh", "-c", fmt.Sprintf("while [ ! -f %q ]; do sleep 0.01; done", gate)), nil
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	host := testRuntimeHost(t, "test", "runtime.sock")
	logs := &lockedLog{}
	host.logger = log.New(logs, "", 0)
	host.setOpencodeBridge(true)
	defer host.setOpencodeBridge(false)
	const runs = 9
	for range runs {
		var instance string
		select {
		case instance = <-instances:
		case <-time.After(10 * time.Second):
			t.Fatal("companion not started")
		}
		client, hello := startOpencodeHello(t, ctx, host, "opencode", instance)
		if err := <-hello; err != nil {
			t.Fatal(err)
		}
		_ = client.Close()
		waitFor(t, "companion connection gone", func() bool {
			host.reg.mu.Lock()
			defer host.reg.mu.Unlock()
			return len(host.reg.conns) == 0
		})
		if err := os.WriteFile(filepath.Join(dir, instance), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	host.setOpencodeBridge(false)

	if strings.Contains(logs.String(), "without connecting") {
		t.Fatalf("a connected companion was logged as never connecting:\n%s", logs.String())
	}
	waits := clock.recorded()
	if len(waits) < runs-1 {
		t.Fatalf("only %d restarts: %v", len(waits), waits)
	}
	if last := waits[len(waits)-1]; last != time.Minute || slices.Max(waits) != time.Minute {
		t.Fatalf("connected companion's waits %v, want them capped at a minute", waits)
	}
}

func stubOnlyOpencodeBridge(t *testing.T) (started <-chan struct{}, bridgeCtxDone <-chan struct{}, release func()) {
	t.Helper()
	oldFindAgy, oldFindDesktop, oldFindOpencode, oldCmd := findAgyExecutable, findAgyDesktopHub, findOpencodeExecutable, opencodeBridgeCommand
	startedCh := make(chan struct{}, 1)
	ctxDoneCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var ctxDoneOnce, releaseOnce sync.Once
	releaseFn := func() { releaseOnce.Do(func() { close(releaseCh) }) }
	t.Cleanup(func() {
		releaseFn()
		findAgyExecutable, findAgyDesktopHub, findOpencodeExecutable, opencodeBridgeCommand = oldFindAgy, oldFindDesktop, oldFindOpencode, oldCmd
	})
	t.Setenv("PERSONA_BUILTIN_OPENCODE", "")
	findAgyExecutable = func() string { return "" }
	findAgyDesktopHub = func() (agyDesktopHub, bool) { return agyDesktopHub{}, false }
	findOpencodeExecutable = func() string { return "opencode" }
	opencodeBridgeCommand = func(ctx context.Context, _ *RuntimeHost, _, _ string) (*exec.Cmd, error) {
		select {
		case startedCh <- struct{}{}:
		default:
		}
		<-ctx.Done()
		ctxDoneOnce.Do(func() { close(ctxDoneCh) })
		<-releaseCh
		return nil, errors.New("test stop")
	}
	return startedCh, ctxDoneCh, releaseFn
}

func TestAttachStopsOpencodeBridgeOnShutdown(t *testing.T) {
	home := shortHome(t)
	if err := os.MkdirAll(filepath.Join(home, ".persona"), 0o700); err != nil {
		t.Fatal(err)
	}
	started, bridgeCtxDone, release := stubOnlyOpencodeBridge(t)

	ctx, cancel := context.WithCancel(t.Context())
	rh := testRuntimeHost(t, "test", filepath.Join(home, ".persona", "runtime.sock"))
	rh.EnableAutoCompanions()
	attachDone := make(chan struct{})
	var attachErr error
	t.Cleanup(func() {
		release()
		cancel()
		<-attachDone
		rh.setOpencodeBridge(false)
		rh.waitDone()
	})

	go func() {
		defer close(attachDone)
		attachErr = attachTestResident(ctx, func() (*Node, error) { return nil, io.EOF }, nil, rh)
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("opencode bridge did not start during Attach")
	}

	cancel()
	select {
	case <-bridgeCtxDone:
	case <-time.After(10 * time.Second):
		t.Fatal("opencode bridge context was not cancelled on Attach shutdown")
	}

	select {
	case <-attachDone:
		t.Fatalf("Attach returned before opencode bridge finished stopping (err=%v)", attachErr)
	case <-time.After(100 * time.Millisecond):
	}

	release()
	select {
	case <-attachDone:
		if attachErr != nil {
			t.Fatalf("Attach: %v", attachErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Attach did not return after opencode bridge stopped")
	}

	rh.opencode().mu.Lock()
	stillRunning := rh.opencode().cancel != nil
	done := rh.opencode().done
	rh.opencode().mu.Unlock()
	if stillRunning {
		t.Fatal("Attach returned with opencode bridge still marked active")
	}
	select {
	case <-done:
	default:
		t.Fatal("Attach returned before opencode bridge done channel closed")
	}
}

func TestNodeServeStopsOpencodeBridgeOnShutdown(t *testing.T) {
	home := shortHome(t)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CODEX_CONFIG_DIR", "")
	t.Setenv("HERDR_CONFIG_PATH", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", os.Getenv("PATH"))
	started, bridgeCtxDone, release := stubOnlyOpencodeBridge(t)

	n, err := New("test")
	if err != nil {
		t.Fatal(err)
	}
	n.autoCompanions = true
	n.cdirs.scan = func() map[int]procEnv { return nil }
	n.codices.scan = func() []codexProcess { return nil }
	n.codices.checked = func() ([]codexProcess, bool) { return nil, true }

	ctx, cancel := context.WithCancel(t.Context())
	pr, pw := io.Pipe()
	serveDone := make(chan struct{})
	var serveErr error
	t.Cleanup(func() {
		release()
		_ = pw.Close()
		_ = pr.Close()
		cancel()
		<-serveDone
		if n.runtimeHost != nil {
			n.runtimeHost.setOpencodeBridge(false)
			n.runtimeHost.waitDone()
		}
	})

	go func() {
		defer close(serveDone)
		serveErr = serveStandalone(ctx, n, DefaultLocalConfig(), pr, io.Discard)
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("opencode bridge did not start during Node.Serve")
	}

	// End the hub stream with EOF without cancelling ctx: Serve must still stop the opencode bridge before returning.
	_ = pw.Close()
	select {
	case <-serveDone:
		t.Fatalf("Node.Serve returned on EOF without stopping opencode bridge (err=%v)", serveErr)
	case <-bridgeCtxDone:
	case <-time.After(10 * time.Second):
		t.Fatal("opencode bridge was not cancelled on Node.Serve EOF")
	}

	select {
	case <-serveDone:
		t.Fatalf("Node.Serve returned before opencode bridge finished stopping (err=%v)", serveErr)
	case <-time.After(100 * time.Millisecond):
	}

	release()
	select {
	case <-serveDone:
	case <-time.After(10 * time.Second):
		t.Fatal("Node.Serve did not return after opencode bridge stopped")
	}

	rh := n.runtimeHost
	if rh == nil {
		t.Fatal("expected standalone RuntimeHost")
	}
	rh.opencode().mu.Lock()
	stillRunning := rh.opencode().cancel != nil
	done := rh.opencode().done
	rh.opencode().mu.Unlock()
	if stillRunning {
		t.Fatal("Node.Serve returned with opencode bridge still marked active")
	}
	select {
	case <-done:
	default:
		t.Fatal("Node.Serve returned before opencode bridge done channel closed")
	}
}
