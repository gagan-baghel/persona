package node

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/t3code"
	"github.com/nwverse/persona/server/internal/orcart"
)

type bridgeGate struct {
	calls     atomic.Int32
	active    atomic.Int32
	maxActive atomic.Int32

	entered1 chan struct{}
	entered2 chan struct{}

	release1     chan struct{}
	release1Once sync.Once
	release2     chan struct{}
	release2Once sync.Once
}

func newBridgeGate() *bridgeGate {
	return &bridgeGate{
		entered1: make(chan struct{}),
		entered2: make(chan struct{}),
		release1: make(chan struct{}),
		release2: make(chan struct{}),
	}
}

func (g *bridgeGate) releaseFirst()  { g.release1Once.Do(func() { close(g.release1) }) }
func (g *bridgeGate) releaseSecond() { g.release2Once.Do(func() { close(g.release2) }) }
func (g *bridgeGate) releaseAll() {
	g.releaseFirst()
	g.releaseSecond()
}

func (g *bridgeGate) hold() {
	n := g.calls.Add(1)
	cur := g.active.Add(1)
	for {
		prev := g.maxActive.Load()
		if cur <= prev || g.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}
	defer g.active.Add(-1)

	switch n {
	case 1:
		close(g.entered1)
		<-g.release1
	case 2:
		close(g.entered2)
		<-g.release2
	}
}

func waitBridgeCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func bridgeCancelClear(mu *sync.Mutex, cancel *context.CancelFunc) bool {
	mu.Lock()
	defer mu.Unlock()
	return *cancel == nil
}

func TestSetAgyBridgeStartConcurrentStopAndRestart(t *testing.T) {
	swap(t, &findAgyExecutable, func() string { return "" })

	rh := testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
	t.Cleanup(func() { rh.waitDone() })

	// Hold runnerHandover so setAgyBridge(true) blocks inside expectAgyCompanion()
	// after releasing rh.agy().mu.
	runnerHandover.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			runnerHandover.Unlock()
		}
	}
	defer unlock()

	start1Done := make(chan struct{})
	go func() {
		defer close(start1Done)
		rh.setAgyBridge(true)
	}()

	waitBridgeCond(t, 5*time.Second, "setAgyBridge(true) to enter expectAgyCompanion", func() bool {
		rh.agy().mu.Lock()
		defer rh.agy().mu.Unlock()
		return rh.agy().cancel != nil
	})
	rh.agy().mu.Lock()
	firstDone := rh.agy().done
	rh.agy().mu.Unlock()

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		rh.setAgyBridge(false)
	}()

	// Give the concurrent stop a brief window to race into rh.agy().mu if not serialized.
	raceDeadline := time.Now().Add(25 * time.Millisecond)
	for time.Now().Before(raceDeadline) {
		rh.agy().mu.Lock()
		cleared := rh.agy().cancel == nil
		rh.agy().mu.Unlock()
		if cleared {
			break
		}
		runtime.Gosched()
	}

	start2Done := make(chan struct{})
	go func() {
		defer close(start2Done)
		rh.setAgyBridge(true)
	}()

	raceDeadline = time.Now().Add(25 * time.Millisecond)
	for time.Now().Before(raceDeadline) {
		rh.agy().mu.Lock()
		replaced := rh.agy().done != firstDone
		rh.agy().mu.Unlock()
		if replaced {
			break
		}
		runtime.Gosched()
	}

	unlock()

	waitCh := func(ch <-chan struct{}, label string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s did not complete (concurrent setAgyBridge raced across expectAgyCompanion)", label)
		}
	}
	waitCh(start1Done, "first setAgyBridge(true)")
	waitCh(stopDone, "concurrent setAgyBridge(false)")
	waitCh(start2Done, "second setAgyBridge(true)")

	// Final stop must exit cleanly without panicking on a double-closed done channel.
	rh.setAgyBridge(false)
	rh.agy().mu.Lock()
	cancel, adopted := rh.agy().cancel, rh.agy().adopted
	rh.agy().mu.Unlock()
	if cancel != nil || adopted != nil {
		t.Fatalf("after final stop: cancel=%v adopted=%v, want nil/nil", cancel != nil, adopted != nil)
	}
}

func TestSetAgyBridgeStopDoesNotWipeRestartedAdopted(t *testing.T) {
	oldFindAgy := findAgyExecutable
	oldAgyCmd := agyBridgeCommand
	gate := newBridgeGate()
	findAgyExecutable = func() string { return "/bin/true" }
	agyBridgeCommand = func(ctx context.Context, _ *RuntimeHost, _, _ string) (*exec.Cmd, error) {
		gate.hold()
		return nil, errors.New("test stop")
	}
	t.Cleanup(func() {
		gate.releaseAll()
		findAgyExecutable = oldFindAgy
		agyBridgeCommand = oldAgyCmd
	})

	rh := testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
	t.Cleanup(func() {
		gate.releaseAll()
		rh.setAgyBridge(false)
		rh.waitDone()
	})

	rh.setAgyBridge(true)
	select {
	case <-gate.entered1:
	case <-time.After(5 * time.Second):
		t.Fatal("first agy bridge run did not start")
	}

	stopDone := make(chan struct{})
	go func() {
		defer close(stopDone)
		rh.setAgyBridge(false)
	}()

	waitBridgeCond(t, 5*time.Second, "setAgyBridge(false) to clear cancel", func() bool {
		return bridgeCancelClear(&rh.agy().mu, &rh.agy().cancel)
	})

	restartDone := make(chan struct{})
	go func() {
		defer close(restartDone)
		rh.setAgyBridge(true)
	}()

	select {
	case <-gate.entered2:
		t.Fatalf("second agy bridge loop started while first was still stopping (maxActive=%d)", gate.maxActive.Load())
	case <-time.After(30 * time.Millisecond):
	}

	gate.releaseFirst()
	select {
	case <-stopDone:
	case <-time.After(5 * time.Second):
		t.Fatal("setAgyBridge(false) did not finish")
	}
	select {
	case <-restartDone:
	case <-time.After(5 * time.Second):
		t.Fatal("setAgyBridge(true) did not finish")
	}
	select {
	case <-gate.entered2:
	case <-time.After(5 * time.Second):
		t.Fatal("second agy bridge run did not start after first stopped")
	}

	rh.agy().mu.Lock()
	adopted := rh.agy().adopted
	cancel := rh.agy().cancel
	rh.agy().mu.Unlock()
	if cancel == nil || adopted == nil {
		t.Fatalf("restarted agy bridge state corrupted by finishing stop: cancel=%v adopted=%v", cancel != nil, adopted != nil)
	}
	if got := gate.maxActive.Load(); got != 1 {
		t.Fatalf("overlapping agy bridge runs: maxActive=%d, want 1", got)
	}
}

func TestBridgeLifecycleConcurrentStopAndToggle(t *testing.T) {
	type bridgeCase struct {
		name          string
		setup         func(t *testing.T, gate *bridgeGate) *RuntimeHost
		start         func(rh *RuntimeHost)
		stop          func(rh *RuntimeHost)
		cancelCleared func(rh *RuntimeHost) bool
	}

	cases := []bridgeCase{
		{
			name: "agy",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				swap(t, &findAgyExecutable, func() string { return "/bin/true" })
				swap(t, &agyBridgeCommand, func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
					gate.hold()
					return nil, errors.New("test stop")
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setAgyBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.setAgyBridge(false) },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.agy().mu, &rh.agy().cancel) },
		},
		{
			name: "agy_desktop",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				dir := t.TempDir()
				swap(t, &agyDesktopBridgePlatform, "darwin")
				swap(t, &agyDesktopBridgeStartSettle, time.Duration(0))
				swap(t, &findAgyDesktopHub, func() (agyDesktopHub, bool) {
					return agyDesktopHub{Dir: dir, PID: os.Getpid(), HTTPPort: 1}, true
				})
				swap(t, &agyDesktopBridgeCommand, func(context.Context, *RuntimeHost, agyDesktopHub, string) (*exec.Cmd, error) {
					gate.hold()
					return nil, errors.New("test stop")
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setAgyDesktopBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.setAgyDesktopBridge(false) },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.agyDesktop().mu, &rh.agyDesktop().cancel) },
		},
		{
			name: "opencode",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				swap(t, &findOpencodeExecutable, func() string { return "/bin/true" })
				swap(t, &opencodeBridgeCommand, func(context.Context, *RuntimeHost, string, string) (*exec.Cmd, error) {
					gate.hold()
					return nil, errors.New("test stop")
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setOpencodeBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.setOpencodeBridge(false) },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.opencode().mu, &rh.opencode().cancel) },
		},
		{
			name: "paseo",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				swap(t, &paseoBridgeCommand, func(context.Context, *RuntimeHost) (*exec.Cmd, error) {
					gate.hold()
					return nil, errors.New("test stop")
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setPaseoBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.stopPaseoBridge("test stop") },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.paseo().mu, &rh.paseo().cancel) },
		},
		{
			name: "orca",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				missing := filepath.Join(t.TempDir(), "missing-orca-meta.json")
				swap(t, &orcaClient, func() *orcart.Client {
					gate.hold()
					return &orcart.Client{MetaPath: missing}
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setOrcaBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.stopOrcaBridge("test stop") },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.orca().mu, &rh.orca().cancel) },
		},
		{
			name: "cindy",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				home := t.TempDir()
				t.Setenv("CINDY_HOME", home)
				t.Setenv("CINDY_BIN", "")
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/health" {
						_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "cindy-host"})
						return
					}
					w.WriteHeader(http.StatusNotFound)
				}))
				t.Cleanup(srv.Close)
				epBytes, _ := json.Marshal(map[string]any{"pid": os.Getpid(), "baseUrl": srv.URL})
				if err := os.WriteFile(filepath.Join(home, "host-endpoint.json"), epBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				swap(t, &cindyBin, func() string {
					gate.hold()
					return ""
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setCindyBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.stopCindyBridge("test stop") },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.cindy().mu, &rh.cindy().cancel) },
		},
		{
			name: "t3code",
			setup: func(t *testing.T, gate *bridgeGate) *RuntimeHost {
				home := t.TempDir()
				t.Setenv("T3CODE_HOME", home)
				userDir := filepath.Join(home, "userdata")
				if err := os.MkdirAll(userDir, 0o700); err != nil {
					t.Fatal(err)
				}
				stateBytes, _ := json.Marshal(map[string]any{
					"version": 1,
					"pid":     os.Getpid(),
					"port":    1,
					"origin":  "http://127.0.0.1:1",
				})
				if err := os.WriteFile(filepath.Join(userDir, "server-runtime.json"), stateBytes, 0o600); err != nil {
					t.Fatal(err)
				}
				swap(t, &t3code.Alive, func(int) bool { return true })
				swap(t, &t3code.Run, func(context.Context, string, ...string) ([]byte, error) {
					gate.hold()
					return nil, errors.New("test stop")
				})
				t.Cleanup(gate.releaseAll)
				return testRuntimeHost(t, "test", filepath.Join(t.TempDir(), "runtime.sock"))
			},
			start:         func(rh *RuntimeHost) { rh.setT3CodeBridge(true) },
			stop:          func(rh *RuntimeHost) { rh.stopT3CodeBridge("test stop") },
			cancelCleared: func(rh *RuntimeHost) bool { return bridgeCancelClear(&rh.t3code().mu, &rh.t3code().cancel) },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/concurrent_stop_waits", func(t *testing.T) {
			gate := newBridgeGate()
			rh := tc.setup(t, gate)
			t.Cleanup(func() {
				gate.releaseAll()
				tc.stop(rh)
				rh.waitDone()
			})

			tc.start(rh)
			select {
			case <-gate.entered1:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s bridge did not start", tc.name)
			}

			stop1Done := make(chan struct{})
			go func() {
				defer close(stop1Done)
				tc.stop(rh)
			}()
			waitBridgeCond(t, 5*time.Second, tc.name+" first stop to clear cancel", func() bool {
				return tc.cancelCleared(rh)
			})

			stop2Done := make(chan struct{})
			go func() {
				defer close(stop2Done)
				tc.stop(rh)
			}()

			select {
			case <-stop2Done:
				t.Fatalf("%s concurrent stop returned before active bridge loop exited (active=%d)", tc.name, gate.active.Load())
			case <-time.After(30 * time.Millisecond):
			}

			gate.releaseFirst()
			select {
			case <-stop1Done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s first stop did not finish", tc.name)
			}
			select {
			case <-stop2Done:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s second stop did not finish", tc.name)
			}
			if got := gate.active.Load(); got != 0 {
				t.Fatalf("%s bridge still active after both stops returned: active=%d", tc.name, got)
			}
		})

		t.Run(tc.name+"/concurrent_restart_does_not_overlap", func(t *testing.T) {
			gate := newBridgeGate()
			rh := tc.setup(t, gate)
			t.Cleanup(func() {
				gate.releaseAll()
				tc.stop(rh)
				rh.waitDone()
			})

			tc.start(rh)
			select {
			case <-gate.entered1:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s bridge did not start", tc.name)
			}

			stopDone := make(chan struct{})
			go func() {
				defer close(stopDone)
				tc.stop(rh)
			}()
			waitBridgeCond(t, 5*time.Second, tc.name+" stop to clear cancel", func() bool {
				return tc.cancelCleared(rh)
			})

			restartDone := make(chan struct{})
			go func() {
				defer close(restartDone)
				tc.start(rh)
			}()

			select {
			case <-gate.entered2:
				t.Fatalf("%s restarted bridge loop overlapped with stopping loop (maxActive=%d)", tc.name, gate.maxActive.Load())
			case <-time.After(30 * time.Millisecond):
			}

			gate.releaseFirst()
			select {
			case <-stopDone:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s stop did not finish", tc.name)
			}
			select {
			case <-restartDone:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s restart did not finish", tc.name)
			}
			select {
			case <-gate.entered2:
			case <-time.After(5 * time.Second):
				t.Fatalf("%s second bridge run did not start after first exited", tc.name)
			}
			if got := gate.maxActive.Load(); got != 1 {
				t.Fatalf("%s bridge loops overlapped: maxActive=%d, want 1", tc.name, got)
			}
		})
	}
}
