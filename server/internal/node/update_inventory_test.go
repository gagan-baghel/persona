package node

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/runtimepkg"
)

func updateInventoryFixture(t *testing.T) (*Node, nodeclient.UpdateInventoryTarget) {
	t.Helper()
	n := remoteTestNode(t)
	n.machineID, n.uid = "fixture-machine", "fixture-uid"
	n.stateReady = make(chan struct{})
	close(n.stateReady)
	n.runtimes = newRuntimeRegistry()
	n.configured()
	off := false
	n.eng.botmux = &off
	n.hosts = host.NewRegistry(&inventoryHost{bareHost: bareHost{kind: host.Herdr}})
	return n, nodeclient.UpdateInventoryTarget{Manager: "m-fixture", Main: remoteRaw, Machine: n.machineID, MachineUID: n.uid, AuthorityRevision: strings.Repeat("a", 64)}
}
func emptyUpdateCensus(context.Context) ([]updateProcess, error) { return []updateProcess{}, nil }

func TestUpdateInventoryProducerCoversUnloadedMainWithoutDisplayHistory(t *testing.T) {
	n, target := updateInventoryFixture(t)
	before := n.state.Sessions
	out, err := n.collectUpdateInventory(context.Background(), target, emptyUpdateCensus)
	if err != nil || !out.Complete || len(out.Revision) != 64 || len(out.Rows) != 1 || out.Rows[0].Session != target.Main || out.Rows[0].Live || out.Rows[0].Source != "not-loaded" {
		t.Fatalf("unloaded main coverage: %+v %v", out, err)
	}
	if len(before) != len(n.state.Sessions) {
		t.Fatal("read created persisted state")
	}
	again, err := n.collectUpdateInventory(context.Background(), target, emptyUpdateCensus)
	if err != nil || again.Revision != out.Revision {
		t.Fatalf("observation clock changed activity revision: %v", err)
	}
}
func TestUpdateInventoryProducerRejectsIdentityUnknownAndPartialSources(t *testing.T) {
	for _, name := range []string{"machine", "uid", "authority", "loading", "scope", "runtime", "host", "process", "cancel"} {
		t.Run(name, func(t *testing.T) {
			n, target := updateInventoryFixture(t)
			census := emptyUpdateCensus
			ctx := context.Background()
			switch name {
			case "machine":
				target.Machine = "foreign"
			case "uid":
				target.MachineUID = "foreign"
			case "authority":
				target.AuthorityRevision = ""
			case "loading":
				n.state.beginLoad()
			case "scope":
				n.sessionScope = &nodeSessionScope{}
			case "runtime":
				n.runtimes.conns = map[int]*runtimeConn{1: {}}
			case "host":
				n.hosts = host.NewRegistry(&inventoryHost{bareHost: bareHost{kind: host.Herdr}, snapshotErr: errors.New("unavailable")})
			case "process":
				census = func(context.Context) ([]updateProcess, error) {
					return []updateProcess{{PID: 123, Signature: "foreign"}}, nil
				}
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := n.collectUpdateInventory(ctx, target, census)
			if err == nil || out.Complete {
				t.Fatalf("unknown/partial source became complete: %+v %v", out, err)
			}
		})
	}
}
func TestUpdateInventoryProducerRechecksSourceIdentity(t *testing.T) {
	n, target := updateInventoryFixture(t)
	calls := 0
	census := func(context.Context) ([]updateProcess, error) {
		calls++
		if calls == 2 {
			n.mu.Lock()
			n.machineID = "changed"
			n.mu.Unlock()
		}
		return []updateProcess{}, nil
	}
	out, err := n.collectUpdateInventory(context.Background(), target, census)
	if err == nil || out.Complete {
		t.Fatal("machine identity change was accepted")
	}
}
func TestUpdateInventoryProducerIncludesStartingAssistantKeysAndSpare(t *testing.T) {
	for _, name := range []string{"key", "spare", "resident"} {
		t.Run(name, func(t *testing.T) {
			n, target := updateInventoryFixture(t)
			p := &assistantProc{cmd: &exec.Cmd{Process: &os.Process{Pid: 123}}, exited: make(chan struct{})}
			switch name {
			case "key":
				n.processes.Register("", "key", p)
			case "spare":
				n.spare = p
			case "resident":
				liveAssistants.Store(p, struct{}{})
				defer liveAssistants.Delete(p)
			}
			out, err := n.collectUpdateInventory(context.Background(), target, emptyUpdateCensus)
			if err == nil || out.Complete {
				t.Fatal("starting/unobservable process omitted from complete inventory")
			}
		})
	}
}

func TestUpdateInventoryExemptsUpdateOnlyExternalAgyConnections(t *testing.T) {
	dir := t.TempDir()
	writeAgy(t, filepath.Join(dir, agyPackage, "antigravity", "package.json"), `{"type":"module","version":"0.2.0"}`)
	t.Setenv(runtimepkg.OverrideEnv, dir)
	pkg, err := runtimepkg.Load(agyPackage)
	if err != nil || pkg == nil {
		t.Fatalf("load builtin: %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n, target := updateInventoryFixture(t)
	host := testRuntimeHost(t, "test-v2", "runtime.sock")
	host.autoCompanions = true
	n.runtimeHost = host
	n.runtimes = host.reg

	// An outdated self-updatable external agy companion stays connected in update-only mode
	// while downloading and installing its package; it owns no sessions and must not fail the gate.
	extPeer, extConn := dialAgyPeer(t, ctx, host)
	if err := extPeer.Call(ctx, "runtime.hello", map[string]any{
		"runtime":  agyRuntimeID,
		"instance": "ext-old",
		"package":  map[string]any{"name": agyPackage, "hash": "old-hash"},
	}, nil); err != nil {
		t.Fatalf("update-only hello: %v", err)
	}
	if err := extPeer.Call(ctx, "runtime.package", map[string]any{"name": agyPackage}, nil); err != nil {
		t.Fatalf("update-only runtime.package: %v", err)
	}
	n.runtimes.mu.Lock()
	connCount := len(n.runtimes.conns)
	n.runtimes.mu.Unlock()
	if connCount != 1 {
		t.Fatalf("expected 1 open update-only conn in registry, got %d", connCount)
	}
	out, err := n.collectUpdateInventory(ctx, target, emptyUpdateCensus)
	if err != nil || !out.Complete {
		t.Fatalf("update-only external agy connection blocked update inventory: %+v %v", out, err)
	}

	// Unregistered non-update-only connections (pre-hello) and ready connections still fail closed.
	n.runtimes.mu.Lock()
	n.runtimes.conns[1<<20] = &runtimeConn{}
	n.runtimes.mu.Unlock()
	if out, err := n.collectUpdateInventory(ctx, target, emptyUpdateCensus); err == nil || out.Complete {
		t.Fatalf("pre-hello connection alongside update-only conn became complete: %+v", out)
	}
	n.runtimes.mu.Lock()
	n.runtimes.conns[1<<20] = &runtimeConn{ready: true, updateOnly: true}
	n.runtimes.mu.Unlock()
	if out, err := n.collectUpdateInventory(ctx, target, emptyUpdateCensus); err == nil || out.Complete {
		t.Fatalf("ready connection with updateOnly flag became complete: %+v", out)
	}
	n.runtimes.mu.Lock()
	delete(n.runtimes.conns, 1<<20)
	n.runtimes.mu.Unlock()

	// Once the companion restarts on the matching hash and registers, the fail-closed gate applies again.
	_ = extConn.Close()
	waitFor(t, "update-only conn removed", func() bool {
		n.runtimes.mu.Lock()
		defer n.runtimes.mu.Unlock()
		return len(n.runtimes.conns) == 0
	})
	matchedPeer, _ := dialAgyPeer(t, ctx, host)
	if err := matchedPeer.Call(ctx, "runtime.hello", map[string]any{
		"runtime":        agyRuntimeID,
		"instance":       "ext-new",
		"companion_hash": pkg.Hash,
		"package":        map[string]any{"name": agyPackage, "hash": pkg.Hash},
	}, nil); err != nil {
		t.Fatalf("matching external hello: %v", err)
	}
	if out, err := n.collectUpdateInventory(ctx, target, emptyUpdateCensus); err == nil || out.Complete {
		t.Fatalf("registered external agy companion became complete: %+v", out)
	}
}
