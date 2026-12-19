//go:build unix

package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/rpc"
)

func socketFile(t *testing.T, path string) os.FileInfo {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi
}

// Hold the stale inode through unlink so a new bind cannot reuse its number.
func holdSocketEntry(t *testing.T, path string) {
	t.Helper()
	if err := os.Link(path, path+".held"); err != nil {
		t.Fatal(err)
	}
}

func fixtureSocket(t *testing.T, path string) *net.UnixListener {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	ln.SetUnlinkOnClose(false)
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestSocketOwnerPathReplacement(t *testing.T) {
	for _, tc := range []struct {
		name   string
		repair bool
	}{
		{name: "same inode"},
		{name: "missing", repair: true},
		{name: "dead replacement", repair: true},
		{name: "live replacement"},
		{name: "regular file"},
		{name: "symlink to a socket"},
		{name: "permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "permission denied" && (goruntime.GOOS != "linux" || os.Geteuid() == 0) {
				t.Skip("requires Linux socket mode enforcement and an unprivileged user")
			}
			shortHome(t)
			path := RuntimeSocketPath()
			o := openTestResident(t).sockets
			old := takeSocket(t, o, path)
			if tc.name != "same inode" {
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "dead replacement":
				_ = fixtureSocket(t, path).Close()
				holdSocketEntry(t, path)
			case "live replacement":
				fixtureSocket(t, path) // Connect succeeds even without a runtime protocol response.
			case "regular file":
				if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "symlink to a socket":
				if err := os.Symlink(path+".old", path); err != nil {
					t.Fatal(err)
				}
			case "permission denied":
				fixtureSocket(t, path)
				if err := os.Chmod(path, 0); err != nil {
					t.Fatal(err)
				}
			}
			var before os.FileInfo
			if tc.name != "missing" {
				before = socketFile(t, path)
			}

			err := o.check(t.Context(), path, false, 0)
			fresh := o.binding(path)
			switch {
			case tc.repair:
				if err != nil || fresh == old || !fresh.matchesPath() || os.SameFile(before, socketFile(t, path)) {
					t.Fatalf("did not repair %s: %v", tc.name, err)
				}
				if _, err := old.Accept(); !errors.Is(err, net.ErrClosed) {
					t.Fatalf("retired listener still accepts: %v", err)
				}
				c := sendLine(t, path, "new")
				defer c.Close()
				if got := acceptLine(t, fresh); got != "new\n" {
					t.Fatalf("new listener read %q", got)
				}
			case tc.name == "same inode":
				if err != nil || fresh != old {
					t.Fatalf("healthy listener changed: %v", err)
				}
				// No accept loop ran. A probe would be first in the queue.
				c := sendLine(t, path, "first")
				defer c.Close()
				if got := acceptLine(t, fresh); got != "first\n" {
					t.Fatalf("health check queued a connection before the client: %q", got)
				}
			default:
				if err == nil || fresh != old || !os.SameFile(before, socketFile(t, path)) {
					t.Fatalf("changed %s instead of reporting it: %v", tc.name, err)
				}
				if tc.name == "permission denied" && !errors.Is(err, os.ErrPermission) {
					t.Fatalf("expected a dial permission error, got %v", err)
				}
			}
		})
	}
}

func TestSocketRepairRechecksEntryAndCancellationAfterProbe(t *testing.T) {
	for _, changed := range []bool{true, false} {
		name := "owner canceled"
		if changed {
			name = "entry changed"
		}
		t.Run(name, func(t *testing.T) {
			shortHome(t)
			path := RuntimeSocketPath()
			o := openTestResident(t).sockets
			fixtureSocket(t, path)
			before := socketFile(t, path)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := o.write(ctx, 0, func() error {
				return o.listenLocked(ctx, path, false, func(net.Conn) bool {
					if changed {
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						fixtureSocket(t, path)
						before = socketFile(t, path)
					} else {
						cancel()
					}
					return false
				})
			})
			if err == nil || !os.SameFile(before, socketFile(t, path)) || o.binding(path) != nil {
				t.Fatalf("obsolete check changed the endpoint: %v", err)
			}
		})
	}
}

type socketRecoveryCount struct{ count atomic.Int32 }

func (r *socketRecoveryCount) Write(line []byte) (int, error) {
	if bytes.HasSuffix(line, []byte("runtime.sock\n")) && bytes.HasPrefix(line, []byte("listening on ")) {
		r.count.Add(1)
	}
	return len(line), nil
}

func TestRuntimeSocketWakeRepairsPathWithoutDroppingStreams(t *testing.T) {
	shortHome(t)
	tr := openTestResident(t)
	ctx, cancel := context.WithCancel(t.Context())
	rh := testRuntimeHost(t, "test", "")
	recoveries := &socketRecoveryCount{}
	rh.logger = log.New(recoveries, "", 0)
	_, stop := tr.sockets.startLocal(ctx, tr.config, rh, newStandby(nil, t.Logf), rh.logger.Printf)
	t.Cleanup(func() {
		cancel()
		stop()
		rh.waitDone()
		if got := recoveries.count.Load(); got != 2 {
			t.Errorf("concurrent wakeups produced %d runtime binds, want initial bind and one repair", got)
		}
	})
	hello := withInstance(agyTestHello("agy"), "repair-agy")
	old := dialRuntimeAt(t, rh.path, hello)
	began := time.Now()
	if err := os.Rename(rh.path, rh.path+".old"); err != nil {
		t.Fatal(err)
	}
	_ = fixtureSocket(t, rh.path).Close()
	holdSocketEntry(t, rh.path)
	stale := socketFile(t, rh.path)

	if err := old.peer.Notify("runtime.sessions", map[string]any{"sessions": []map[string]any{{"session_id": "old-stream", "status": "done"}}}); err != nil {
		t.Fatalf("the runtime lost its stream when the path was replaced: %v", err)
	}
	waitFor(t, "session from the original stream while the path is stale", func() bool {
		return len(rh.reg.appendSessions(nil)) == 1
	})
	var calls sync.WaitGroup
	for range 40 {
		calls.Go(rh.RequestSocketCheck)
	}
	calls.Wait()
	waitWithin(t, socketCheckEvery+socketProbeWait+time.Second, "dead runtime path to be repaired", func() bool {
		fi, err := os.Lstat(rh.path)
		return err == nil && !os.SameFile(stale, fi)
	})
	repaired := time.Since(began)
	next := dialRuntimeAt(t, rh.path, hello)
	registered := time.Since(began)

	next.mu.Lock()
	next.answer = func(method string, _ json.RawMessage) (any, error) {
		if method != "launchers.models" {
			return nil, errors.New("unexpected runtime request")
		}
		return map[string]string{"model": "fixture-model"}, nil
	}
	next.mu.Unlock()
	callCtx, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	var models map[string]string
	if err := lookupTestRuntime(rh.reg, "agy").peer.Call(callCtx, "launchers.models", nil, &models); err != nil || models["model"] != "fixture-model" {
		t.Fatalf("first business request on the new stream: %v, %v", models, err)
	}
	t.Logf("runtime path repaired at %v, agy hello at %v, first model request at %v", repaired, registered, time.Since(began))
}

func TestStandaloneContendersClaimWholePair(t *testing.T) {
	shortHome(t)
	config := DefaultLocalConfig()
	type contender struct {
		owner *socketOwner
		err   error
	}
	newContender := func() *contender {
		o := newSocketOwner(config.AttachPath+".run", nil, config.HookPath, config.RuntimePath)
		t.Cleanup(func() { o.close(nil) })
		return &contender{owner: o}
	}
	start := make(chan struct{})
	var callers sync.WaitGroup
	a, b := newContender(), newContender()
	for _, c := range []*contender{a, b} {
		callers.Go(func() {
			<-start
			c.err = c.owner.claimStandalone(t.Context(), config)
		})
	}
	close(start)
	callers.Wait()
	if a.err != nil {
		a, b = b, a
	}
	if a.err != nil || b.err == nil || b.owner.binding(config.HookPath) != nil || b.owner.binding(config.RuntimePath) != nil {
		t.Fatalf("expected one full pair and one refusal: %v / %v", a.err, b.err)
	}

	// Starting the resident does not take the run lock away from the live pair's listeners.
	openTestResident(t)
	for _, path := range []string{config.HookPath, config.RuntimePath} {
		if binding := a.owner.binding(path); binding == nil || !binding.matchesPath() {
			t.Fatalf("standalone lost %s", path)
		}
	}
}

func TestStandaloneDoesNotRepairWhileResidentHoldsRunLock(t *testing.T) {
	shortHome(t)
	config := DefaultLocalConfig()
	owner := newSocketOwner(config.AttachPath+".run", nil, config.HookPath, config.RuntimePath)
	if err := owner.claimStandalone(t.Context(), config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { owner.close(nil) })
	openTestResident(t)
	for _, path := range []string{config.HookPath, config.RuntimePath} {
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		_ = fixtureSocket(t, path).Close()
		holdSocketEntry(t, path)
		before := socketFile(t, path)
		if err := owner.check(t.Context(), path, path == config.HookPath, 0); !errors.Is(err, link.ErrLocked) {
			t.Fatalf("standalone check bypassed the resident lock for %s: %v", path, err)
		}
		if !os.SameFile(before, socketFile(t, path)) {
			t.Fatalf("standalone wrote %s while the resident held the lock", path)
		}
	}
}

func TestRelayReportsUnresponsiveRunLockHolder(t *testing.T) {
	oldRestart, oldReply := residentRestartWait, residentReplyWait
	residentRestartWait, residentReplyWait = 80*time.Millisecond, 80*time.Millisecond
	t.Cleanup(func() { residentRestartWait, residentReplyWait = oldRestart, oldReply })
	for _, state := range []string{"missing", "refused", "hung after accept"} {
		t.Run(state, func(t *testing.T) {
			shortHome(t)
			path := AttachSocketPath()
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			release, err := link.LockFile(path+".run", false)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(release)
			done := make(chan struct{})
			if state != "missing" {
				ln := fixtureSocket(t, path)
				if state == "refused" {
					_ = ln.Close()
				} else {
					stop := make(chan struct{})
					t.Cleanup(func() { close(stop); _ = ln.Close(); <-done })
					go func() {
						defer close(done)
						c, err := ln.Accept()
						if err == nil {
							defer c.Close()
							<-stop
						}
					}()
				}
			}

			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			relayed, err := Relay(ctx, strings.NewReader("{}\n"), io.Discard)
			if !relayed || err == nil || !strings.Contains(err.Error(), "resident node") || ctx.Err() != nil {
				t.Fatalf("wanted a bounded failure instead of standalone: relayed=%v, err=%v", relayed, err)
			}
			for _, path := range []string{nodeclient.SocketPath(), RuntimeSocketPath()} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("relay created %s: %v", path, err)
				}
			}
		})
	}
}

func TestResidentRetainsRuntimeHostAfterInitialBindFails(t *testing.T) {
	shortHome(t)
	tr := openTestResident(t)
	foreign := fixtureSocket(t, RuntimeSocketPath())
	before := socketFile(t, RuntimeSocketPath())
	holdSocketEntry(t, RuntimeSocketPath())
	n, err := New("test")
	if err != nil {
		t.Fatal(err)
	}
	n.logger.SetOutput(io.Discard)
	rh := testRuntimeHost(t, "test", "")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- AttachWithTransport(ctx, func() (*Node, error) { return n, nil }, nil, rh, tr) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		rh.waitDone()
	})
	manager, err := net.DialTimeout("unix", AttachSocketPath(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	peer := rpc.New("hub", manager)
	go func() { _ = peer.Serve(ctx, manager) }()
	callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
	defer callCancel()
	if err := peer.Call(callCtx, "node.info", nil, nil); err != nil {
		t.Fatal(err)
	}
	if rh.current() != n || !os.SameFile(before, socketFile(t, rh.path)) {
		t.Fatal("manager connection replaced the resident RuntimeHost or the live socket")
	}

	_ = foreign.Close()
	rh.RequestSocketCheck()
	waitFor(t, "resident to repair its startup conflict", func() bool {
		fi, err := os.Lstat(rh.path)
		return err == nil && !os.SameFile(before, fi)
	})
	rt := dialRuntimeAt(t, rh.path, dshHello())
	if hub, _ := rt.helloR["hub"].(bool); !hub {
		t.Fatal("the recovered runtime socket lost the current manager")
	}
}

// listenAt serves node.sock as a live node would (a `node --stdio` serving by itself): every request gets {"live":true}.
func listenAt(t *testing.T) net.Listener {
	t.Helper()
	path := nodeclient.SocketPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				buf := make([]byte, 4096)
				_, _ = c.Read(buf)
				_, _ = c.Write([]byte(`{"live":true}` + "\n"))
			}()
		}
	}()
	return ln
}

func deadAt(t *testing.T) net.Listener {
	t.Helper()
	path := nodeclient.SocketPath()
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	return ln
}

func answeredBy(t *testing.T) string {
	t.Helper()
	line, err := nodeclient.Dial(context.Background(), sockRequest{Kind: "ping"})
	if err != nil {
		return "nobody"
	}
	var r map[string]any
	_ = json.Unmarshal(line, &r)
	switch {
	case r["live"] == true:
		return "live"
	case r["standby"] == true:
		return "standby"
	}
	return string(line)
}

func TestResidentStartupYieldsToARespondingStandalone(t *testing.T) {
	shortHome(t)
	live := listenAt(t)
	defer live.Close()
	tr := openTestResident(t)
	ctx := t.Context()
	path := tr.config.HookPath
	before := socketFile(t, path)
	if err := tr.sockets.check(ctx, path, true, 0); err == nil || tr.sockets.binding(path) != nil ||
		!os.SameFile(before, socketFile(t, path)) || answeredBy(t) != "live" {
		t.Fatalf("startup disturbed an answering standalone: %v", err)
	}

	_ = live.Close()
	_ = deadAt(t) // accepts the probe but sends no node ping on its abandoned endpoint
	if err := tr.sockets.check(ctx, path, true, 0); err != nil || tr.sockets.binding(path) == nil {
		t.Fatalf("resident did not acquire the unresponsive hook endpoint: %v", err)
	}
}
