//go:build unix

package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/rpc"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) logf(format string, args ...any) {
	b.mu.Lock()
	defer b.mu.Unlock()
	fmt.Fprintf(&b.buf, format+"\n", args...)
}

func (b *syncLogBuffer) count(substr string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), substr)
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func shortenSocketCheckEvery(t *testing.T, d time.Duration) {
	t.Helper()
	old := socketCheckEvery
	socketCheckEvery = d
	t.Cleanup(func() { socketCheckEvery = old })
}

func replaceWithDeadSocket(t *testing.T, path string) os.FileInfo {
	t.Helper()
	if err := os.Rename(path, path+".replaced-"+fmt.Sprintf("%d", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}
	_ = fixtureSocket(t, path).Close()
	hold := path + ".held-" + fmt.Sprintf("%d", time.Now().UnixNano())
	if err := os.Link(path, hold); err != nil {
		t.Fatal(err)
	}
	return socketFile(t, path)
}

// TestSocketWatchdogRepairsAllResidentListeners verifies the periodic watchdog heals every Unix
// listener owned by a resident node (runtime.sock, node.sock, and node-attach.sock) when its path
// is replaced by a dead socket or removed, logs each repair once, preserves live streams/sessions,
// and allows clients to reconnect without restarting the node.
func TestSocketWatchdogRepairsAllResidentListeners(t *testing.T) {
	shortenSocketCheckEvery(t, 30*time.Millisecond)
	shortHome(t)
	config := DefaultLocalConfig()
	tr, err := OpenResidentTransport(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)

	rh := testRuntimeHost(t, "test", "")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- AttachWithTransport(ctx, func() (*Node, error) {
			n, err := New("test")
			if err != nil {
				return nil, err
			}
			n.logger.SetOutput(io.Discard)
			return n, nil
		}, nil, rh, tr)
	}()
	// Wait until AttachWithTransport has started local services and bound all three sockets.
	waitFor(t, "all resident sockets bound", func() bool {
		return tr.sockets.binding(config.AttachPath) != nil &&
			tr.sockets.binding(config.HookPath) != nil &&
			tr.sockets.binding(config.RuntimePath) != nil
	})
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		rh.waitDone()
	})

	// Establish an active manager connection on node-attach.sock and a live runtime stream on runtime.sock.
	mgr1, err := net.DialTimeout("unix", config.AttachPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr1.Close() })
	mgrPeer1 := rpc.New("hub1", mgr1)
	mgrPeer1.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return map[string]any{}, nil }
	go func() { _ = mgrPeer1.Serve(ctx, mgr1) }()
	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	if err := mgrPeer1.Call(callCtx, "node.info", nil, nil); err != nil {
		callCancel()
		t.Fatalf("initial node.info: %v", err)
	}
	callCancel()

	// 1. Replace runtime.sock with a dead socket: live stream keeps running across the replacement
	// and watchdog repair, and a retrying runtime client reconnects to the rebuilt socket without
	// restarting the node.
	liveStream := dialRuntimeAt(t, config.RuntimePath, withInstance(agyTestHello("agy"), "live-agy"))
	deadRuntime := replaceWithDeadSocket(t, config.RuntimePath)

	// Existing stream stays alive while the path is stale and across the listener rebind.
	if err := liveStream.peer.Notify("runtime.sessions", map[string]any{
		"sessions": []map[string]any{{"session_id": "kept-live", "status": "done"}},
	}); err != nil {
		t.Fatalf("live runtime stream broke when runtime.sock was replaced: %v", err)
	}
	waitFor(t, "session from original runtime stream", func() bool {
		return len(rh.reg.appendSessions(nil)) == 1
	})
	waitFor(t, "dead runtime.sock repaired by watchdog", func() bool {
		fi, err := os.Lstat(config.RuntimePath)
		return err == nil && !os.SameFile(deadRuntime, fi) && tr.sockets.binding(config.RuntimePath).matchesPath()
	})

	// Replace runtime.sock with a dead socket again and immediately start a retrying client so it
	// hits ECONNREFUSED on the dead path and automatically reconnects once the watchdog rebinds it.
	deadRuntime2 := replaceWithDeadSocket(t, config.RuntimePath)
	type reconnectedClient struct {
		conn   net.Conn
		peer   *rpc.Peer
		mu     sync.Mutex
		answer func(string, json.RawMessage) (any, error)
		closed chan struct{}
	}
	var sawRefused atomic.Bool
	reconnected := make(chan *reconnectedClient, 1)
	go func() {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			c, err := net.DialTimeout("unix", config.RuntimePath, 200*time.Millisecond)
			if err != nil {
				if connectionRefused(err) {
					sawRefused.Store(true)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(10 * time.Millisecond):
				}
				continue
			}
			// Complete runtime.hello on the repaired socket.
			p := rpc.New("r", c)
			rc := &reconnectedClient{conn: c, peer: p, closed: make(chan struct{})}
			p.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
				rc.mu.Lock()
				fn := rc.answer
				rc.mu.Unlock()
				if fn != nil {
					return fn(method, params)
				}
				return map[string]any{}, nil
			}
			go func() { _ = p.Serve(ctx, c); close(rc.closed) }()
			hCtx, hCancel := context.WithTimeout(ctx, 3*time.Second)
			err = p.Call(hCtx, "runtime.hello", withInstance(agyTestHello("agy"), "live-agy"), nil)
			hCancel()
			if err == nil {
				reconnected <- rc
				return
			}
			_ = c.Close()
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()

	var nextClient *reconnectedClient
	select {
	case nextClient = <-reconnected:
	case <-time.After(5 * time.Second):
		t.Fatalf("runtime client did not reconnect after runtime.sock replacement (sawRefused=%v)", sawRefused.Load())
	}
	t.Cleanup(func() { _ = nextClient.conn.Close() })
	if os.SameFile(deadRuntime2, socketFile(t, config.RuntimePath)) {
		t.Fatal("runtime.sock still points at dead replacement inode")
	}
	nextClient.mu.Lock()
	nextClient.answer = func(method string, _ json.RawMessage) (any, error) {
		if method != "launchers.models" {
			return nil, errors.New("unexpected method")
		}
		return map[string]string{"model": "rebound-ok"}, nil
	}
	nextClient.mu.Unlock()
	rpcCtx, rpcCancel := context.WithTimeout(ctx, 3*time.Second)
	var models map[string]string
	err = lookupTestRuntime(rh.reg, "agy").peer.Call(rpcCtx, "launchers.models", nil, &models)
	rpcCancel()
	if err != nil || models["model"] != "rebound-ok" {
		t.Fatalf("RPC on reconnected runtime client: %v, %v", models, err)
	}

	// Also test deleting runtime.sock outright.
	if err := os.Remove(config.RuntimePath); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "deleted runtime.sock recreated", func() bool {
		fi, err := os.Lstat(config.RuntimePath)
		return err == nil && fi.Mode()&os.ModeSocket != 0 && tr.sockets.binding(config.RuntimePath).matchesPath()
	})
	deletedReconnect := dialRuntimeAt(t, config.RuntimePath, withInstance(agyTestHello("agy"), "live-agy"))
	t.Cleanup(func() { _ = deletedReconnect.conn.Close() })

	// 2. Replace node.sock with a dead socket and then delete it: watchdog heals both.
	deadHook := replaceWithDeadSocket(t, config.HookPath)
	waitFor(t, "dead node.sock repaired", func() bool {
		fi, err := os.Lstat(config.HookPath)
		return err == nil && !os.SameFile(deadHook, fi) && tr.sockets.binding(config.HookPath).matchesPath()
	})
	pingHook := func(stage string) {
		t.Helper()
		pCtx, pCancel := context.WithTimeout(ctx, 2*time.Second)
		defer pCancel()
		raw, err := nodeclient.DialAt(pCtx, config.HookPath, sockRequest{Kind: "ping"})
		if err != nil {
			t.Fatalf("node.sock ping after %s: %v", stage, err)
		}
		var pong struct{ OK bool }
		if err := json.Unmarshal(raw, &pong); err != nil || !pong.OK {
			t.Fatalf("node.sock ping reply after %s: %q (%v)", stage, raw, err)
		}
	}
	pingHook("dead replacement")
	if err := os.Remove(config.HookPath); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "deleted node.sock recreated", func() bool {
		fi, err := os.Lstat(config.HookPath)
		return err == nil && fi.Mode()&os.ModeSocket != 0 && tr.sockets.binding(config.HookPath).matchesPath()
	})
	pingHook("deletion")

	// 3. Replace node-attach.sock with a dead socket and then delete it:
	// the existing manager connection keeps working, watchdog repairs node-attach.sock,
	// and a new relay/manager connects without restarting the resident node.
	deadAttach := replaceWithDeadSocket(t, config.AttachPath)
	pingCtx, pingCancel := context.WithTimeout(ctx, 2*time.Second)
	if err := mgrPeer1.Call(pingCtx, "ping", nil, nil); err != nil {
		pingCancel()
		t.Fatalf("existing manager connection broke when node-attach.sock was replaced: %v", err)
	}
	pingCancel()
	waitFor(t, "dead node-attach.sock repaired", func() bool {
		fi, err := os.Lstat(config.AttachPath)
		return err == nil && !os.SameFile(deadAttach, fi) && tr.sockets.binding(config.AttachPath).matchesPath()
	})
	// Verify a fresh Relay() reaches the rebuilt node-attach.sock without restarting the resident.
	rIn, wIn := io.Pipe()
	rOut, wOut := io.Pipe()
	relayCtx, relayCancel := context.WithCancel(ctx)
	relayDone := make(chan error, 1)
	go func() {
		ok, err := Relay(relayCtx, rIn, wOut)
		if !ok {
			relayDone <- errors.New("Relay did not reach repaired resident node")
			return
		}
		relayDone <- err
	}()
	relayPeer := rpc.New("hub-relay", wIn)
	relayPeer.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return map[string]any{}, nil }
	go func() { _ = relayPeer.Serve(relayCtx, rOut) }()
	rCallCtx, rCallCancel := context.WithTimeout(relayCtx, 5*time.Second)
	if err := relayPeer.Call(rCallCtx, "ping", nil, nil); err != nil {
		rCallCancel()
		t.Fatalf("Relay ping after dead node-attach.sock repair: %v", err)
	}
	rCallCancel()
	relayCancel()
	_ = wIn.Close()
	_ = wOut.Close()
	<-relayDone

	// Also test deleting node-attach.sock outright.
	if err := os.Remove(config.AttachPath); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "deleted node-attach.sock recreated", func() bool {
		fi, err := os.Lstat(config.AttachPath)
		return err == nil && fi.Mode()&os.ModeSocket != 0 && tr.sockets.binding(config.AttachPath).matchesPath()
	})
	mgr3, err := net.DialTimeout("unix", config.AttachPath, time.Second)
	if err != nil {
		t.Fatalf("dial repaired node-attach.sock after deletion: %v", err)
	}
	t.Cleanup(func() { _ = mgr3.Close() })
	mgrPeer3 := rpc.New("hub3", mgr3)
	mgrPeer3.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return map[string]any{}, nil }
	go func() { _ = mgrPeer3.Serve(ctx, mgr3) }()
	c3Ctx, c3Cancel := context.WithTimeout(ctx, 5*time.Second)
	if err := mgrPeer3.Call(c3Ctx, "ping", nil, nil); err != nil {
		c3Cancel()
		t.Fatalf("manager ping after deleted node-attach.sock repair: %v", err)
	}
	c3Cancel()
}

// TestSocketWatchdogLogsRepairAndPersistentFailureOnce ensures that a socket repair logs its
// replacement reason once (not on subsequent healthy ticks), and an unrepairable path (live foreign
// socket or regular file) logs once instead of spamming every check interval until the state changes.
func TestSocketWatchdogLogsRepairAndPersistentFailureOnce(t *testing.T) {
	shortenSocketCheckEvery(t, 25*time.Millisecond)
	shortHome(t)
	tr := openTestResident(t)
	rh := testRuntimeHost(t, "test", "")
	logs := &syncLogBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	_, stop := tr.sockets.startLocal(ctx, tr.config, rh, newStandby(nil, logs.logf), logs.logf)
	t.Cleanup(func() {
		cancel()
		stop()
		rh.waitDone()
	})

	// 1. Dead replacement on runtime.sock: repaired and logged once.
	deadRuntime := replaceWithDeadSocket(t, tr.config.RuntimePath)
	waitFor(t, "runtime.sock repaired", func() bool {
		fi, err := os.Lstat(tr.config.RuntimePath)
		return err == nil && !os.SameFile(deadRuntime, fi) && tr.sockets.binding(tr.config.RuntimePath).matchesPath()
	})
	// Let several healthy ticks run and confirm no duplicate repair logs.
	<-time.After(120 * time.Millisecond)
	wantReason := fmt.Sprintf("socket %s replaced by one nothing answers on, re-creating", tr.config.RuntimePath)
	if got := logs.count(wantReason); got != 1 {
		t.Fatalf("repair log count = %d, want 1\nlogs:\n%s", got, logs.String())
	}

	// 2. Dead replacement on node-attach.sock: repaired and logged once.
	deadAttach := replaceWithDeadSocket(t, tr.config.AttachPath)
	waitFor(t, "node-attach.sock repaired", func() bool {
		fi, err := os.Lstat(tr.config.AttachPath)
		return err == nil && !os.SameFile(deadAttach, fi) && tr.sockets.binding(tr.config.AttachPath).matchesPath()
	})
	wantAttachReason := fmt.Sprintf("socket %s replaced by one nothing answers on, re-creating", tr.config.AttachPath)
	if got := logs.count(wantAttachReason); got != 1 {
		t.Fatalf("attach repair log count = %d, want 1\nlogs:\n%s", got, logs.String())
	}

	// 3. Persistent unrepairable regular file on runtime.sock: logged once across multiple ticks.
	if err := os.Rename(tr.config.RuntimePath, tr.config.RuntimePath+".aside"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr.config.RuntimePath, []byte("blocker"), 0o600); err != nil {
		t.Fatal(err)
	}
	errPrefix := fmt.Sprintf("check socket %s: preserving", tr.config.RuntimePath)
	waitFor(t, "persistent blocker logged", func() bool { return logs.count(errPrefix) >= 1 })
	<-time.After(150 * time.Millisecond) // 6 ticks
	if got := logs.count(errPrefix); got != 1 {
		t.Fatalf("persistent failure logged %d times across multiple ticks, want 1\nlogs:\n%s", got, logs.String())
	}

	// Remove the blocker: watchdog recovers, and a subsequent blocker logs once again.
	if err := os.Remove(tr.config.RuntimePath); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "runtime.sock recovered after blocker removed", func() bool {
		return tr.sockets.binding(tr.config.RuntimePath).matchesPath()
	})
	if err := os.Rename(tr.config.RuntimePath, tr.config.RuntimePath+".aside2"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tr.config.RuntimePath, []byte("blocker2"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second failure logged after recovery", func() bool { return logs.count(errPrefix) >= 2 })
	<-time.After(120 * time.Millisecond)
	if got := logs.count(errPrefix); got != 2 {
		t.Fatalf("after recovery + second failure, error count = %d, want 2\nlogs:\n%s", got, logs.String())
	}
}

// TestSocketWatchdogRealRuntimeSDKReconnects runs the real JavaScript runtime SDK
// (integrations/runtime-sdk/lib/runtime.js) against a live resident node after replacing
// runtime.sock with a dead socket, and verifies the SDK connects automatically once the watchdog
// repairs runtime.sock without restarting the node and answers RPCs on the rebuilt socket.
func TestSocketWatchdogRealRuntimeSDKReconnects(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available:", err)
	}
	sdkPath, err := filepath.Abs(filepath.Join("..", "..", "..", "integrations", "runtime-sdk", "lib", "runtime.js"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sdkPath); err != nil {
		t.Skip("runtime SDK not found at", sdkPath)
	}

	shortenSocketCheckEvery(t, 40*time.Millisecond)
	shortHome(t)
	config := DefaultLocalConfig()
	tr, err := OpenResidentTransport(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)

	rh := testRuntimeHost(t, "test", "")
	logs := &syncLogBuffer{}
	ctx, cancel := context.WithCancel(t.Context())
	_, stop := tr.sockets.startLocal(ctx, config, rh, newStandby(nil, logs.logf), logs.logf)
	t.Cleanup(func() {
		cancel()
		stop()
		rh.waitDone()
	})

	// Replace runtime.sock with a dead socket BEFORE starting the SDK companion, reproducing the
	// incident where the companion continuously hits ECONNREFUSED on the stale path on disk.
	deadRuntime := replaceWithDeadSocket(t, config.RuntimePath)

	script := fmt.Sprintf(`
import { createRuntime } from %q;
const rt = createRuntime({
  listSessions: async () => [],
  models: async () => ({ models: [{ id: 'reconnected-model', name: 'Reconnected Model' }] }),
}, {
  runtime: 'agy',
  name: 'Antigravity',
  instance: 'sdk-watchdog-test',
  socketPath: %q,
  retryMs: 50,
  log: (msg) => console.error(msg),
});
rt.start();
process.on('SIGTERM', () => { rt.stop(); process.exit(0); });
setInterval(() => {}, 1 << 30);
`, sdkPath, config.RuntimePath)

	cmd := exec.CommandContext(ctx, nodeBin, "--input-type=module", "-e", script)
	var sdkStderr syncLogBuffer
	cmd.Stderr = &sdkStderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	waitWithin(t, 10*time.Second, "runtime SDK to register after runtime.sock self-heal", func() bool {
		return lookupTestRuntime(rh.reg, "agy") != nil
	})
	if os.SameFile(deadRuntime, socketFile(t, config.RuntimePath)) {
		t.Fatal("runtime.sock was not replaced by a new listener inode")
	}

	// Verify the connected SDK answers a real runtime RPC on the repaired socket.
	rpcCtx, rpcCancel := context.WithTimeout(ctx, 5*time.Second)
	defer rpcCancel()
	var res struct {
		Models []struct {
			ID string `json:"id"`
		} `json:"models"`
	}
	if err := lookupTestRuntime(rh.reg, "agy").peer.Call(rpcCtx, "launchers.models", map[string]any{}, &res); err != nil {
		t.Fatalf("launchers.models after runtime.sock repair failed: %v\nsdk stderr:\n%s", err, sdkStderr.String())
	}
	if len(res.Models) != 1 || res.Models[0].ID != "reconnected-model" {
		t.Fatalf("unexpected models reply: %+v", res)
	}
}

// TestSetupFakeAgyWarmIsolatesFromPersonaHome ensures setupFakeAgyWarm clears PERSONA_HOME and its
// legacy alias so calling New(...) afterward never resolves sockets into an outer home directory.
func TestSetupFakeAgyWarmIsolatesFromPersonaHome(t *testing.T) {
	outer := shortHome(t)
	outerPersona := filepath.Join(outer, ".persona")
	t.Setenv("PERSONA_HOME", outerPersona)
	fx := setupFakeAgyWarm(t, nil)
	if strings.HasPrefix(RuntimeSocketPath(), outerPersona) ||
		strings.HasPrefix(nodeclient.SocketPath(), outerPersona) ||
		strings.HasPrefix(AttachSocketPath(), outerPersona) {
		t.Fatalf("setupFakeAgyWarm leaked outer PERSONA_HOME %q: attach=%q hook=%q runtime=%q",
			outerPersona, AttachSocketPath(), nodeclient.SocketPath(), RuntimeSocketPath())
	}
	if !strings.HasPrefix(RuntimeSocketPath(), fx.home) {
		t.Fatalf("RuntimeSocketPath() = %q, want under fixture home %q", RuntimeSocketPath(), fx.home)
	}
}
