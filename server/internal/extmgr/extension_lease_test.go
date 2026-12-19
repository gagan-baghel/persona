package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/testkit"
)

// leaseStore is the manager's real database, with its extension secrets made to fail on demand: a transient
// database error (a reset connection, a failover) as the registry sees it.
type leaseStore struct {
	*db.DB
	fail  atomic.Bool
	reads atomic.Int64
}

func (s *leaseStore) ExtensionSecrets(ctx context.Context, id string) (map[string]string, error) {
	s.reads.Add(1)
	if s.fail.Load() {
		return nil, errors.New("read tcp: connection reset by peer")
	}
	return s.DB.ExtensionSecrets(ctx, id)
}

// renewSeen is a fake node's record of the plugin.node.renew calls it got.
type renewSeen struct {
	mu    sync.Mutex
	calls []renewCall
}

type renewCall struct {
	at    time.Time
	ids   []proto.PluginNodeExtensionID
	lease int
}

func (r *renewSeen) add(p proto.PluginNodeRenew) {
	r.mu.Lock()
	r.calls = append(r.calls, renewCall{at: time.Now(), ids: slices.Clone(p.IDs), lease: p.LeaseSeconds})
	r.mu.Unlock()
}

func (r *renewSeen) list() []renewCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// leaseMachine adds a machine whose node answers renew with answer (nil: at once).
func leaseMachine(h *Manager, id string, seen *renewSeen, answer func(ctx context.Context) error) *Machine {
	m := &Machine{cfg: MachineConfig{ID: id, Name: id}, online: true, info: proto.NodeInfo{OS: "linux", Arch: "amd64"}}
	m.peer = packageCaller{call: func(ctx context.Context, method string, params, out any) error {
		if method == "plugin.node.status" {
			out.(*proto.PluginNodeStates).Programs = []proto.PluginNodeState{{ID: "example-helper", Version: "1.0.0", State: "running"}}
			return nil
		}
		if method != "plugin.node.renew" {
			return nil
		}
		var p proto.PluginNodeRenew
		raw, _ := json.Marshal(params)
		_ = json.Unmarshal(raw, &p)
		seen.add(p)
		if answer != nil {
			return answer(ctx)
		}
		return nil
	}}
	h.fleetMu.Lock()
	h.machines = append(h.machines, m)
	h.byID[id] = m
	h.fleetMu.Unlock()
	return m
}

// leaseTestHub is a manager whose extensions keep their rows and secrets in a database of its own on the test
// server, with a foreground pool of one connection (and a control pool, as the manager has), and example-helper
// installed for the computers machines.
func leaseTestHub(t *testing.T, machines ...string) (*Manager, *leaseStore) {
	t.Helper()
	base := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	url, cleanup, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	database, err := db.Open(ctx, url, db.ManagerSet, db.WithPoolRole(db.PoolForeground), db.WithMaxConns(1),
		db.WithRolePool(db.PoolBackground, 1), db.WithRolePool(db.PoolControl, 1), db.WithLogf(t.Logf))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	store := &leaseStore{DB: database}
	h := newTestManager(t)
	h.store = store
	startTestExtensions(t, h)
	reg := h.extensions.reg
	dir := helperPackage(t)
	editManifest(t, dir, func(manifest map[string]any) {
		manifest["secrets"].([]any)[0].(map[string]any)["required"] = true
	})
	pv, err := reg.Preview(ctx, "dir:"+dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.SetSecret(ctx, "example-helper", "api_key", "example", "test"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string][]string{"computers": machines})
	if err := reg.SetConfig(ctx, "example-helper", cfg, "test"); err != nil {
		t.Fatal(err)
	}
	return h, store
}

// renewRound runs one round of the lease loop on a ctx without a deadline (as the loop's own), failing the test
// when it has not returned after limit.
func renewRound(t *testing.T, h *Manager, limit time.Duration) time.Duration {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		h.renewExtensionLeases(ctx)
	}()
	select {
	case <-done:
	case <-time.After(limit):
		cancel()
		<-done
		t.Fatalf("a lease round still runs after %s", limit)
	}
	return time.Since(start)
}

// renewedHelper says whether calls hold a renew of example-helper with at least min seconds and at most max.
func renewedHelper(calls []renewCall, minLease, maxLease int) bool {
	for _, c := range calls {
		if slices.Contains(c.ids, "example-helper") && c.lease >= minLease && c.lease <= maxLease {
			return true
		}
	}
	return false
}

// #18578: with the foreground pool held to the last connection by requests stuck behind transactions that never
// let go, the lease round still renews the plugins' programs on time. Their readiness comes from memory;
// the round makes no database read at all.
func TestExtensionLeasesRenewWhileForegroundPoolIsFull(t *testing.T) {
	h, store := leaseTestHub(t, "box")
	seen := &renewSeen{}
	leaseMachine(h, "box", seen, nil)
	full := int(extensionLease / time.Second)
	renewRound(t, h, 20*time.Second)
	if !renewedHelper(seen.list(), full, full) {
		t.Fatalf("no renew with the pool free: %+v", seen.list())
	}
	// Hold the foreground pool's only connection in an open transaction.
	held, release := make(chan struct{}), make(chan struct{})
	holding := make(chan error, 1)
	go func() {
		holding <- store.Transaction(context.Background(), func(tx pgx.Tx) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer func() { close(release); <-holding }()
	before, reads := len(seen.list()), store.reads.Load()
	took := renewRound(t, h, 20*time.Second)
	calls := seen.list()[before:]
	if !renewedHelper(calls, full, full) {
		t.Fatalf("with the foreground pool full the round renewed nothing (after %s): %+v", took, calls)
	}
	if took > 2*time.Second {
		t.Fatalf("the round waited %s on the full pool", took)
	}
	if n := store.reads.Load() - reads; n != 0 {
		t.Fatalf("the round read the secrets %d times; its hot path reads none", n)
	}
}

// A transient database error never stops a program by leaving its lease to lapse: while the last lease granted
// on known readiness lasts, the round renews for what is left of it, and no longer (a revoked credential is not
// kept alive past what was granted).
func TestExtensionLeasesFailOpenOnTransientErrorWithinTheLease(t *testing.T) {
	h, store := leaseTestHub(t, "box")
	seen := &renewSeen{}
	m := leaseMachine(h, "box", seen, nil)
	full := int(extensionLease / time.Second)
	renewRound(t, h, 20*time.Second)
	if !renewedHelper(seen.list(), full, full) {
		t.Fatalf("no renew to start from: %+v", seen.list())
	}
	// The settings change (the readiness known before no longer holds) and the database fails as it is checked again.
	store.fail.Store(true)
	if err := h.extensions.reg.SetConfig(context.Background(), "example-helper", json.RawMessage(`{"computers":["box","spare"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	// Join a sync while the secret store is unavailable, before the next tick.
	if err := h.syncExtensionNodes(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	before := len(seen.list())
	renewRound(t, h, 20*time.Second)
	calls := seen.list()[before:]
	if !renewedHelper(calls, 1, full-1) { // what is left of the grant: less than a full lease
		t.Fatalf("a transient error left the lease to lapse (the program would stop), or renewed it in full: %+v", calls)
	}
	for _, c := range calls {
		if slices.Contains(c.ids, "example-helper") && c.lease > full {
			t.Fatalf("renewed past the lease granted: %+v", c)
		}
	}
}

// Once the lease granted on known readiness has run out, an unknown readiness renews nothing.
func TestExtensionLeasesUnknownPastTheGrantRenewsNothing(t *testing.T) {
	h, store := leaseTestHub(t, "box")
	seen := &renewSeen{}
	leaseMachine(h, "box", seen, nil)
	renewRound(t, h, 20*time.Second)
	// SetConfig starts a background sync that also reads the lease clock.
	// Advance it before that sync and keep it fixed through recovery.
	later := time.Now().Add(extensionLease + time.Minute)
	h.extensionLeaseNow = func() time.Time { return later }
	store.fail.Store(true)
	if err := h.extensions.reg.SetConfig(context.Background(), "example-helper", json.RawMessage(`{"computers":["box","spare"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	before := len(seen.list())
	renewRound(t, h, 20*time.Second)
	if calls := seen.list()[before:]; renewedHelper(calls, 0, 1<<30) {
		t.Fatalf("renewed past the granted lease on unknown readiness: %+v", calls)
	}
	// Known again: renewed in full.
	store.fail.Store(false)
	before = len(seen.list())
	renewRound(t, h, 20*time.Second)
	if calls := seen.list()[before:]; !renewedHelper(calls, int(extensionLease/time.Second), int(extensionLease/time.Second)) {
		t.Fatalf("no full renew once readiness is known: %+v", calls)
	}
}

// One slow machine does not hold up the others, the round fans out to at most four machines at a time, and a
// machine's renew is bounded.
func TestExtensionLeasesFanOutIsBounded(t *testing.T) {
	testkit.Slow(t, "waits out the 10 s renew timeout of a machine that never answers")
	names := []string{"slow", "m1", "m2", "m3", "m4", "m5", "m6"}
	h, _ := leaseTestHub(t, names...)
	var inflight, peak atomic.Int64
	release := make(chan struct{})
	seen := map[string]*renewSeen{}
	for _, name := range names {
		seen[name] = &renewSeen{}
		answer := func(ctx context.Context) error {
			n := inflight.Add(1)
			defer inflight.Add(-1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if name == "slow" {
			answer = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		}
		leaseMachine(h, name, seen[name], answer)
	}
	done := make(chan time.Duration, 1)
	go func() { done <- renewRound(t, h, 40*time.Second) }()
	// The slow machine takes one of the four slots; three fast ones renew beside it, the rest wait for a slot.
	deadline := time.After(5 * time.Second)
	for peak.Load() < 3 {
		select {
		case <-deadline:
			close(release)
			<-done
			t.Fatalf("the round does not fan out: at most %d renews at once", peak.Load())
		case <-time.After(10 * time.Millisecond):
		}
	}
	close(release)
	took := <-done
	if p := peak.Load(); p > extensionLeaseFanOut {
		t.Fatalf("%d renews at once, want at most %d", p, extensionLeaseFanOut)
	}
	slowAt := seen["slow"].list()
	if len(slowAt) == 0 {
		t.Fatal("the slow machine was never asked")
	}
	for _, name := range names[1:] {
		calls := seen[name].list()
		if len(calls) == 0 {
			t.Fatalf("%s was never renewed", name)
		}
		if wait := calls[0].at.Sub(slowAt[0].at); wait > 3*time.Second {
			t.Fatalf("%s waited %s behind the slow machine", name, wait)
		}
	}
	if took > extensionRenewTimeout+5*time.Second {
		t.Fatalf("the round took %s; a machine's renew is bounded by %s", took, extensionRenewTimeout)
	}
	if extensionRenewTimeout != 10*time.Second || extensionLeaseFanOut != 4 || extensionReadinessWait != 3*time.Second {
		t.Fatal(fmt.Sprint("bounds changed: ", extensionRenewTimeout, extensionLeaseFanOut, extensionReadinessWait))
	}
}

// The node acknowledges renew even when its process has already expired.
// Observe recovery through the normal connection and lease entry points.
func TestExtensionLeasesResyncLeaseExpiredProgram(t *testing.T) {
	for _, scenario := range []string{"reported", "lost expiry", "manager restart"} {
		t.Run(scenario, func(t *testing.T) {
			const id = "example-helper"
			h, _ := leaseTestHub(t, "box")
			now := time.Now()
			h.extensionLeaseNow = func() time.Time { return now }
			if scenario == "manager restart" {
				restartExtensions(h) // reload the installation from Postgres without a grant or a state row
			}
			m, seen := extensionNodeMachine(t, h, "box", "linux", "amd64", false)
			synced := make(chan struct{}, 1)
			var probes int
			peer := m.peer
			m.peer = packageCaller{nodeCaller: peer, call: func(ctx context.Context, method string, params, out any) error {
				if method == "plugin.node.status" {
					probes++
					if scenario == "lost expiry" && probes == 1 {
						return errors.New("lost status reply")
					}
					out.(*proto.PluginNodeStates).Programs = []proto.PluginNodeState{{ID: id, Version: "1.0.0", State: "lease_expired"}}
					return nil
				}
				err := peer.Call(ctx, method, params, out)
				if method == "plugin.node.sync" {
					synced <- struct{}{}
				}
				return err
			}}
			waitRunning := func() {
				t.Helper()
				select {
				case <-synced:
				case <-time.After(5 * time.Second):
					t.Fatalf("no sync: %v", seen())
				}
				withNodeSyncsHeld(h, "box", func() {
					if rows := h.extensions.nodes.views(id); len(rows) != 1 || rows[0].State != "running" {
						t.Fatalf("after sync: %+v", rows)
					}
				})
			}
			if scenario != "manager restart" {
				h.NodeConnected("box")
				waitRunning()
			}
			before := len(seen())
			wantProbes := 1
			switch scenario {
			case "reported":
				h.NodeEvent("box", "plugin.node.state", json.RawMessage(`{"id":"example-helper","version":"1.0.0","state":"lease_expired"}`))
				wantProbes = 0
			case "lost expiry":
				now = now.Add(extensionLease + time.Second)
				h.renewExtensionLeases(t.Context())
				if until, _ := h.leaseGrant("box", id); until.After(now) {
					t.Errorf("renew alone advanced a lapsed grant to %v", until)
				}
				now = now.Add(extensionLeaseEvery)
				wantProbes = 2
			}
			h.renewExtensionLeases(t.Context())
			waitRunning()
			now = now.Add(extensionLeaseEvery)
			h.renewExtensionLeases(t.Context())
			var starts int
			for _, call := range seen()[before:] {
				if call.Method == "plugin.node.start" && call.Params["id"] == id {
					starts++
				}
			}
			if starts != 1 || probes != wantProbes {
				t.Fatalf("starts=%d probes=%d, want one start and %d probes", starts, probes, wantProbes)
			}
		})
	}
}

func TestExtensionNodeWithdrawalSurvivesLateReports(t *testing.T) {
	for _, change := range []string{"disable", "uninstall", "deselect", "revoke secret", "revoke during renew"} {
		t.Run(change, func(t *testing.T) {
			const id = "example-helper"
			ctx := t.Context()
			h, _ := leaseTestHub(t, "box")
			m, seen := extensionNodeMachine(t, h, "box", "linux", "amd64", false)
			if err := h.syncExtensionNodes(ctx, m); err != nil {
				t.Fatal(err)
			}
			if _, ok := h.leaseGrant("box", id); !ok {
				t.Fatal("missing initial grant")
			}
			// The reply describes the run before withdrawal, even when the
			// node sends it after the stop. Hold it until the stop sync completes.
			later := time.Now().Add(extensionLease + time.Minute)
			h.extensionLeaseNow = func() time.Time { return later }
			asked, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			hold := "plugin.node.status"
			if change == "revoke during renew" {
				hold = "plugin.node.renew"
			}
			peer := m.peer
			m.peer = packageCaller{nodeCaller: peer, call: func(ctx context.Context, method string, params, out any) error {
				var err error
				if method == "plugin.node.status" {
					out.(*proto.PluginNodeStates).Programs = []proto.PluginNodeState{{ID: id, Version: "1.0.0", State: "running"}}
				} else {
					err = peer.Call(ctx, method, params, out)
				}
				if method == hold {
					close(asked)
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-resume:
					}
				}
				return err
			}}
			go func() {
				defer close(done)
				h.renewExtensionLeases(ctx)
			}()
			select {
			case <-asked:
			case <-done:
				t.Fatal("no status after lease gap")
			}
			before := len(seen())
			reg := h.extensions.reg
			var err error
			switch change {
			case "disable":
				err = reg.SetEnabled(ctx, id, false, "test")
			case "uninstall":
				err = reg.Uninstall(ctx, id, false, "test")
			case "revoke secret", "revoke during renew":
				err = reg.DeleteSecret(ctx, id, "api_key", "test")
			case "deselect":
				err = reg.SetConfig(ctx, id, json.RawMessage(`{"computers":[]}`), "test")
			}
			if err != nil {
				t.Fatal(err)
			}
			// Reconnect with a revision-zero node, then receive its old reports out of order.
			if err := h.syncExtensionNodes(ctx, m); err != nil {
				t.Fatal(err)
			}
			close(resume)
			<-done
			withNodeSyncsHeld(h, "box", func() {
				for _, state := range []string{"lease_expired", "running"} {
					h.NodeEvent("box", "plugin.node.state", must(json.Marshal(proto.PluginNodeState{ID: id, Version: "1.0.0", State: state})))
					if rows := h.extensions.nodes.views(id); len(rows) != 0 {
						t.Errorf("old report restored withdrawn program: %+v", rows)
					}
				}
			})
			if _, ok := h.leaseGrant("box", id); ok {
				t.Error("late reply restored a withdrawn grant")
			}
			h.renewExtensionLeases(ctx)
			if _, ok := h.leaseGrant("box", id); ok {
				t.Error("withdrawn program kept its grant")
			}
			for _, call := range seen()[before:] {
				if call.Method == "plugin.node.renew" || call.Method == "plugin.node.start" {
					t.Errorf("withdrawn program received %s", call.Method)
				}
			}
		})
	}
}

func TestExtensionNodeLegacyReconnect(t *testing.T) {
	h, _ := leaseTestHub(t, "box", "earlier")
	m, seen := extensionNodeMachine(t, h, "box", "linux", "amd64", true)
	if err := h.syncExtensionNodes(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	h.renewExtensionLeases(t.Context())
	if states := h.extensions.nodes.views("example-helper"); len(states) != 1 || states[0].State != extensionNodeOutdated {
		t.Fatalf("legacy status: %+v", states)
	}
	for _, call := range seen() {
		switch call.Method {
		case "plugin.node.start", "plugin.node.sync", "plugin.node.put.begin":
			t.Errorf("unsupported node received %s", call.Method)
		}
	}

	// A node from before identity slots can still start and stop ordinary programs.
	earlier, calls := extensionNodeMachine(t, h, "earlier", "linux", "amd64", false, false)
	if err := h.syncExtensionNodes(t.Context(), earlier); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(calls(), func(c browserCallSeen) bool {
		return c.Method == "plugin.node.sync" && c.Params["identity"] != true && len(c.Params["programs"].([]any)) == 1
	}) {
		t.Fatalf("missing compatible sync: %v", calls())
	}
}
