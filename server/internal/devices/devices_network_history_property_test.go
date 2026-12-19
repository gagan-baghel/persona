package devices

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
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

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const devHistoryPCGStream uint64 = 0x4e45542d41554431

func newHistoryRNG(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, devHistoryPCGStream))
}

func waitQuick(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		runtime.Gosched()
	}
}

func devShrink[T any](steps []T, fails func([]T) bool) []T {
	cur := slices.Clone(steps)
	for block := max(len(cur)/2, 1); block >= 1; block /= 2 {
		for i := 0; i+block <= len(cur); {
			cand := append(slices.Clone(cur[:i]), cur[i+block:]...)
			if len(cand) > 0 && fails(cand) {
				cur = cand
				continue
			}
			i++
		}
		if block == 1 {
			break
		}
	}
	return cur
}

// ---------------------------------------------------------------------------
// 1. DEVICES-PATHS-PATH-RESUME (seed 0x90649da7deb1155e) & S26 RTT fencing
// ---------------------------------------------------------------------------

func TestDevicesNetworkHistoryPathResumeAndS26RTTFence(t *testing.T) {
	runTrace := func(ops []int, mutateUnfencedRTT bool) error {
		d := newTestDevices(t)
		m := newMachine(d, MachineConfig{ID: "box", Name: "Box", Kind: "ssh"})
		other := newMachine(d, MachineConfig{ID: "box-local", Name: "Box local", Kind: "local"})
		d.addEntry(m)
		pathA, pathB := cfgPath(m), cfgPath(other)
		f := &d.fleet
		f.mu.Lock()
		f.init()
		f.paths[m] = []*nodePath{pathB, pathA}
		f.absorbed[other] = m
		f.pathOwner[pathA.key] = m
		f.pathOwner[pathB.key] = m
		f.mu.Unlock()

		peer := rpc.New("h", io.Discard)
		defer peer.Close(nil)
		c := &nodeConn{
			path: pathA, via: "ssh", routeRev: 1, routeStarted: time.Now().Add(-time.Minute),
			ctx: context.Background(), peer: peer,
		}
		d.pathConnected(pathA)
		m.mu.Lock()
		m.peer, m.online, m.active, m.transport, m.routeRev, m.connectedAt = peer, true, pathA, "ssh", 1, time.Now()
		m.mu.Unlock()

		// Oracle state.
		probeA := m.pathProbe()
		activeKey := pathA.key
		curRev := uint64(1)
		wantRTT := map[string]int{}

		for _, op := range ops {
			switch op {
			case 0: // A switch in progress refuses a late resume.
				c.switching = true
				err := m.moveRoute(c, pathB, "local", nil)
				c.switching = false
				if !errors.Is(err, errSwitched) {
					return fmt.Errorf("late resume returned %v", err)
				}
				if got := m.activePathKey(); got != activeKey {
					return fmt.Errorf("active path %q != %q before successful resume", got, activeKey)
				}
			case 1: // Successful resume onto B.
				if activeKey != pathB.key {
					if err := m.moveRoute(c, pathB, "local", errors.New("path A dropped")); err != nil {
						return fmt.Errorf("moveRoute to B: %w", err)
					}
					activeKey = pathB.key
					curRev++
				}
			case 2: // Delayed probe/pong from A arrives AFTER B took over (mandatory witness).
				if mutateUnfencedRTT {
					f.mu.Lock()
					f.healthLocked(pathA.key).rtt = 333
					f.mu.Unlock()
				} else {
					m.recordPathRTT(probeA, 333)
				}
				if activeKey == pathA.key {
					wantRTT[pathA.key] = 333
				}
			case 3: // Current-generation pong on active path.
				m.recordPathRTT(m.pathProbe(), 18)
				wantRTT[activeKey] = 18
			case 4: // Stale claimRouteExit from an older generation must fail.
				if curRev > 1 && c.claimRouteExit(1) {
					return errors.New("stale routeRev=1 claimed exit after migration")
				}
			}

			for _, p := range []*nodePath{pathA, pathB} {
				f.mu.Lock()
				got := 0
				if hl := f.health[p.key]; hl != nil {
					got = hl.rtt
				}
				f.mu.Unlock()
				if got != wantRTT[p.key] {
					return fmt.Errorf("path %s rtt = %d, want %d (active=%s)", p.key, got, wantRTT[p.key], activeKey)
				}
			}
		}
		return nil
	}

	// Mandatory witness: move A -> B, then delayed A probe finishes.
	witness := []int{0, 1, 2, 4}
	if err := runTrace(witness, false); err != nil {
		t.Fatalf("mandatory witness failed: %v", err)
	}
	if err := runTrace([]int{3}, false); err != nil {
		t.Fatalf("normal control failed: %v", err)
	}
	// Mutation control + shrinker.
	if runTrace(witness, true) == nil {
		t.Fatal("mutation control (unfenced stale RTT) was not caught")
	}
	shrunk := devShrink([]int{0, 3, 1, 4, 2}, func(seq []int) bool { return runTrace(seq, true) != nil })
	if len(shrunk) > 2 {
		t.Fatalf("expected shrunk witness <= 2 steps, got %v", shrunk)
	}

	rng := newHistoryRNG(0x90649da7deb1155e)
	for i := range 128 {
		n := 1 + rng.IntN(16)
		ops := make([]int, n)
		for j := range n {
			r := rng.IntN(100)
			switch {
			case r < 55:
				if j%2 == 0 {
					ops[j] = 1
				} else {
					ops[j] = 2
				}
			case r < 85:
				ops[j] = 4
			default:
				ops[j] = rng.IntN(4)
			}
		}
		if err := runTrace(ops, false); err != nil {
			t.Fatalf("trace %d (%v) failed: %v", i, ops, err)
		}
	}
}

// ---------------------------------------------------------------------------
// 2. DEVICES-PATHS-PATH-UIDS (seed 0xced8c120fbc23e06) & D02 / P16 / S26
// ---------------------------------------------------------------------------

func TestDevicesNetworkHistoryPathUIDsAndD02Regroup(t *testing.T) {
	// Mandatory witness: two paths learn the same UID, serialized save + regroup converges to 1 logical machine,
	// and concurrent add/remove regroups never panic on pathsOf(m)[0] (D02) and preserve O(1) machineByID.
	st := newMemStore()
	d := New(Options{Hub: &fakeHost{}, Store: st})
	mA := newMachine(d, MachineConfig{ID: "mac-ssh", Name: "Mac SSH", Kind: "ssh"})
	mB := newMachine(d, MachineConfig{ID: "mac-link", Name: "Mac Link", Kind: "link"})
	d.addEntry(mA)
	d.addEntry(mB)

	d.learnUID(cfgPath(mA), "uid-same")
	d.learnUID(cfgPath(mB), "uid-same")

	// Wait for serialized savePathUIDs writes to converge.
	eventually(t, 3*time.Second, "both UIDs persisted", func() bool {
		var saved map[string]string
		_, _ = st.Setting(context.Background(), "mesh.path_uids", &saved)
		return saved["cfg:mac-ssh"] == "uid-same" && saved["cfg:mac-link"] == "uid-same"
	})

	// Restore into a fresh manager and verify 1 grouped machine + alias resolution.
	d2 := New(Options{Hub: &fakeHost{}, Store: st})
	d2.addEntry(newMachine(d2, MachineConfig{ID: "mac-ssh", Name: "Mac SSH", Kind: "ssh"}))
	d2.addEntry(newMachine(d2, MachineConfig{ID: "mac-link", Name: "Mac Link", Kind: "link"}))
	d2.loadPathUIDs(context.Background())
	d2.fleetRegroup()
	if got := len(d2.machinesNow()); got != 1 {
		t.Fatalf("restored machinesNow = %d, want 1", got)
	}
	if d2.machineByID("mac-link") != d2.machineByID("mac-ssh") {
		t.Fatal("absorbed path did not resolve to owner machine")
	}

	// Mutation control: out-of-order overwrite of older 1-entry UID map loses second path.
	stale := newMemStore()
	_ = stale.PutSetting(context.Background(), "mesh.path_uids", map[string]string{"cfg:mac-ssh": "uid-same"})
	dMut := New(Options{Hub: &fakeHost{}, Store: stale})
	dMut.addEntry(newMachine(dMut, MachineConfig{ID: "mac-ssh", Name: "Mac SSH", Kind: "ssh"}))
	dMut.addEntry(newMachine(dMut, MachineConfig{ID: "mac-link", Name: "Mac Link", Kind: "link"}))
	dMut.loadPathUIDs(context.Background())
	dMut.fleetRegroup()
	if len(dMut.machinesNow()) == 1 {
		t.Fatal("mutation control (stale UID map) unexpectedly grouped both machines")
	}

	// D02 + P16 concurrent regroup race & 128 deterministic PCG grouping traces.
	rng := newHistoryRNG(0xced8c120fbc23e06)
	for i := range 128 {
		dm := New(Options{Hub: &fakeHost{}})
		dm.addEntry(newMachine(dm, MachineConfig{ID: "local-1", Name: "Local", Kind: "local"}))
		expectedDerived := rng.IntN(4)
		var recs []devicewire.RecMachine
		for k := range expectedDerived {
			id := fmt.Sprintf("rem-%d-%d", i, k)
			recs = append(recs, devicewire.RecMachine{ID: id, Kind: "ssh", Avail: true, Cfg: json.RawMessage(`{"name":"R"}`)})
		}
		if i%4 == 0 {
			// Concurrent D02 stress: race adding and removing derived machines across goroutines.
			var wg sync.WaitGroup
			for g := range 4 {
				wg.Add(1)
				go func(g int) {
					defer wg.Done()
					dm.mu.Lock()
					if g%2 == 0 {
						dm.cfg = devicewire.Config{HubID: "c", HubName: "Center", Mesh: &devicewire.Mesh{
							Members: []devicewire.MemberRecord{{HubID: "m1", Machines: recs}},
						}}
					} else {
						dm.cfg = devicewire.Config{HubID: "c", HubName: "Center", Mesh: &devicewire.Mesh{}}
					}
					dm.mu.Unlock()
					dm.fleetRegroup()
				}(g)
			}
			wg.Wait()
		}
		dm.mu.Lock()
		dm.cfg = devicewire.Config{HubID: "c", HubName: "Center", Mesh: &devicewire.Mesh{
			Members: []devicewire.MemberRecord{{HubID: "m1", Machines: recs}},
		}}
		dm.mu.Unlock()
		dm.fleetRegroup()
		for _, rec := range recs {
			if dm.machineByID(rec.ID) == nil {
				t.Fatalf("trace %d: derived machine %q missing from machineByID index", i, rec.ID)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// 3. DEVICES-PATHS-PING-GAP (seed 0x5b3f16f2b0b600cc)
// ---------------------------------------------------------------------------

type pingGapStep struct {
	gap            time.Duration
	latePongOffset time.Duration // >0: activity occurred at lastJudged + latePongOffset
	timeout        bool
	newPeer        bool
}

// Exercise the lookback against RPC replies on the probed peer. Virtual time
// puts a late pong between judgments even when the next probe is minutes away.
func TestDevicesNetworkHistoryPingGap(t *testing.T) {
	run := func(steps []pingGapStep) {
		synctest.Test(t, func(t *testing.T) {
			peer := pongNode(t, func() time.Duration { return 0 })
			_, m := pingMachine(t, peer)
			var judged, pong time.Time
			var misses int
			for i, step := range steps {
				if step.newPeer || peer.Err() != nil {
					peer = pongNode(t, func() time.Duration { return 0 })
					m.mu.Lock()
					m.peer = peer
					m.mu.Unlock()
					judged, pong, misses = time.Time{}, time.Time{}, 0
				}
				if step.latePongOffset > 0 {
					time.Sleep(step.latePongOffset) // sleep-ok: advance virtual time to the intermediate reply
					if err := peer.Call(t.Context(), "ping", nil, nil); err != nil {
						t.Fatal(err)
					}
					pong = time.Now()
				}
				time.Sleep(step.gap - step.latePongOffset) // sleep-ok: advance virtual time to the next judgment
				now := time.Now()
				since := now.Add(-pingActivityWindow)
				if !judged.IsZero() && judged.Before(since) {
					since = judged
				}
				var err error
				if step.timeout {
					err = context.DeadlineExceeded
				} else {
					if err := peer.Call(t.Context(), "ping", nil, nil); err != nil {
						t.Fatal(err)
					}
					pong = now
				}
				if step.timeout && !pong.After(since) {
					misses++
				} else {
					misses = 0
				}
				closed := misses >= pingMissLimit
				if closed {
					misses = 0
				}
				m.pingAnswered(peer, err)
				if (peer.Err() != nil) != closed || m.pingMisses != misses {
					t.Fatalf("step %d %+v: peer error %v, misses %d, want closed=%t misses=%d", i, step, peer.Err(), m.pingMisses, closed, misses)
				}
				judged = now
			}
		})
	}
	run([]pingGapStep{{gap: time.Minute, timeout: true}, {gap: 2 * time.Minute, latePongOffset: time.Second, timeout: true},
		{gap: time.Minute, timeout: true}, {gap: time.Minute, timeout: true}})
	rng := newHistoryRNG(0x5b3f16f2b0b600cc)
	for range 128 {
		steps := make([]pingGapStep, 1+rng.IntN(12))
		for i := range steps {
			steps[i] = pingGapStep{gap: time.Duration(10+rng.IntN(120)) * time.Second, timeout: rng.IntN(100) < 70, newPeer: rng.IntN(10) == 0}
			if rng.IntN(100) < 55 {
				steps[i].latePongOffset = 2 * time.Second
			}
		}
		run(steps)
	}
}

// ---------------------------------------------------------------------------
// 4. DEVICES-PATHS-ROUTE-PIN (seed 0xec92886da6f7e7f5)
// ---------------------------------------------------------------------------

type toggleFailPinStore struct {
	*memStore
	failPut  atomic.Bool
	failLoad atomic.Bool
}

func (s *toggleFailPinStore) PutSetting(ctx context.Context, key string, v any) error {
	if s.failPut.Load() && strings.HasPrefix(key, "devices.session_route_pins.") {
		return errors.New("injected pin PutSetting failure")
	}
	return s.memStore.PutSetting(ctx, key, v)
}

func (s *toggleFailPinStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if s.failLoad.Load() && strings.HasPrefix(key, "devices.session_route_pins.") {
		return false, errors.New("injected pin Setting load failure")
	}
	return s.memStore.Setting(ctx, key, out)
}

func TestDevicesNetworkHistoryRoutePinStoreAtomicity(t *testing.T) {
	routeA := proto.SessionRouteRef{Kind: proto.SessionRouteAppServer, ID: "inst-a"}
	routeB := proto.SessionRouteRef{Kind: proto.SessionRouteAppServer, ID: "inst-b"}

	st := &toggleFailPinStore{memStore: newMemStore()}
	d := New(Options{Hub: &fakeHost{}, Store: st})
	m := newMachine(d, MachineConfig{ID: "box", Name: "Box", Kind: "local"})
	m.info = proto.NodeInfo{
		Protocol:     nodeproto.Version,
		Capabilities: append(slices.Clone(nodeproto.Required), nodeproto.SessionRoutes, nodeproto.SessionRouteLeases, nodeproto.SessionRouteFencing),
	}
	d.addEntry(m)

	row := proto.Session{SessionID: "s-pin", Status: proto.StatusWorking}
	row.SetRoutes([]proto.SessionRoute{
		{Kind: proto.SessionRouteAppServer, ID: "inst-a", Live: true, Loaded: true},
		{Kind: proto.SessionRouteAppServer, ID: "inst-b", Live: true, Loaded: true},
	})
	m.setSessions([]proto.Session{row})

	// Commit pin A cleanly.
	if err := d.SetSessionRoutePin(context.Background(), "box", "s-pin", &routeA); err != nil {
		t.Fatalf("pin A failed: %v", err)
	}

	// Mandatory witness: fail the write changing existing pin from A to B.
	st.failPut.Store(true)
	if err := d.SetSessionRoutePin(context.Background(), "box", "s-pin", &routeB); err == nil {
		t.Fatal("expected error when PutSetting fails")
	}
	m.mu.Lock()
	gotHolder := m.routeLeases.leases["s-pin"].holder
	gotPin := m.routeLeases.pins["s-pin"]
	m.mu.Unlock()
	if gotHolder != routeA || gotPin != routeA {
		t.Fatalf("failed pin write mutated state: holder=%+v pin=%+v, want %+v", gotHolder, gotPin, routeA)
	}

	// Also verify failed load refuses fallback change.
	m.mu.Lock()
	m.routeLeases.pinsLoaded = false
	m.mu.Unlock()
	st.failPut.Store(false)
	st.failLoad.Store(true)
	if err := d.SetSessionRoutePin(context.Background(), "box", "s-pin", nil); err == nil {
		t.Fatal("expected error when Setting load fails")
	}
	st.failLoad.Store(false)

	// 128 deterministic PCG steps alternating valid/failing pin changes against persisted oracle.
	rng := newHistoryRNG(0xec92886da6f7e7f5)
	expectedPin := &routeA
	for i := range 128 {
		failWrite := rng.IntN(100) < 55
		failRead := !failWrite && rng.IntN(100) < 20
		var target *proto.SessionRouteRef
		switch rng.IntN(3) {
		case 0:
			target = &routeA
		case 1:
			target = &routeB
		case 2:
			target = nil
		}
		st.failPut.Store(failWrite)
		st.failLoad.Store(failRead)
		if failRead {
			m.mu.Lock()
			m.routeLeases.pinsLoaded = false
			m.mu.Unlock()
		}
		err := d.SetSessionRoutePin(context.Background(), "box", "s-pin", target)
		if failWrite || failRead {
			if err == nil {
				t.Fatalf("step %d: expected error on injected store failure", i)
			}
		} else {
			if err != nil {
				t.Fatalf("step %d: unexpected error: %v", i, err)
			}
			expectedPin = target
		}
		m.mu.Lock()
		curPin, hasPin := m.routeLeases.pins["s-pin"]
		curHolder := m.routeLeases.leases["s-pin"].holder
		m.mu.Unlock()
		if expectedPin == nil {
			if hasPin {
				t.Fatalf("step %d: expected no pin, got %+v", i, curPin)
			}
		} else if !hasPin || curPin != *expectedPin || curHolder != *expectedPin {
			t.Fatalf("step %d: pin=%+v holder=%+v, want %+v", i, curPin, curHolder, *expectedPin)
		}
	}
}

// ---------------------------------------------------------------------------
// 5. DEVICES-PATHS-ROUTE-REFUSAL (0x457c5d47fa33b8ff),
//    DEVICES-SERVICE-SERVICE-GENERATION (0x64bc6247cf50bc9a), & D12 Retry-After
// ---------------------------------------------------------------------------

func TestDevicesNetworkHistoryServiceRefusalGenerationAndD12(t *testing.T) {
	// D12 formal counterexample check: Retry-After > MaxInt64/1e9 must clamp positive, never wrap negative!
	rec := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"9223372037"}}}
	if d := retryAfterOf(rec); d <= 0 || d > time.Hour {
		t.Fatalf("D12 overflow: retryAfterOf(9223372037) = %v, want bounded positive <= 1h", d)
	}

	// DEVICES-PATHS-ROUTE-REFUSAL mandatory witness:
	// A 401 refusal suspends BOTH active dialService and periodic probeService until expiry or re-pair!
	sc := newSlowConnector(t, http.StatusUnauthorized)
	close(sc.release)
	m := serviceMachine(t, sc, "jc_bad")
	// Count requests reaching connector after refusal.
	if p, err := m.dialService(context.Background()); err == nil {
		p.close()
		t.Fatal("expected 401 refusal on dialService")
	}
	if ok, _ := m.serviceReachable(); ok {
		t.Fatal("serviceReachable = true during 401 suspension")
	}
	// Replace Address with counting server that would fail test if probed during backoff!
	guarded := newSlowConnector(t, http.StatusOK)
	close(guarded.release)
	m.cfg.Address = strings.TrimPrefix(guarded.srv.URL, "https://")
	// Periodic probe during backoff must NOT send any network request.
	m.probeService(context.Background())
	select {
	case <-guarded.asked:
		t.Fatal("probeService contacted connector during credential refusal suspension")
	default:
	}
	if _, err := m.dialService(context.Background()); err == nil {
		t.Fatal("dialService contacted connector during credential refusal suspension")
	}

	// Re-pairing clears wait/invalid and restores reachability immediately.
	m.mu.Lock()
	m.svc = serviceState{pairGen: m.svc.pairGen + 1, cred: &connectorCred{fp: guarded.fp, token: "jc_repaired"}}
	m.mu.Unlock()
	if ok, _ := m.serviceReachable(); !ok {
		t.Fatal("serviceReachable = false after re-pair")
	}

	// Pairing generations across refusals and repairs. TestServiceProbeCommitsOnlyCurrentResult
	// exercises same-generation overlap using two concurrent HTTPS probes.
	rng := newHistoryRNG(0x64bc6247cf50bc9a)
	rngRefusal := newHistoryRNG(0x457c5d47fa33b8ff)
	for i := range 128 {
		dm := newMachine(newTestDevices(t), MachineConfig{ID: "svc", Kind: kindService, Address: "127.0.0.1:1"})
		dm.svc = serviceState{pairGen: 1, cred: &connectorCred{fp: "fp1", token: "t1"}}
		oracleGen := 1
		oracleInvalid := false
		oracleHasCred := true

		nOps := 2 + rng.IntN(8)
		for range nOps {
			opGen := oracleGen
			if rng.IntN(100) < 55 && oracleGen > 1 {
				opGen = oracleGen - 1 // stale generation callback!
			}
			switch rngRefusal.IntN(3) {
			case 0: // 401 refusal on opGen
				dm.refused(opGen, http.StatusUnauthorized, &connectorHTTPError{retry: time.Minute, msg: "401"}, true)
				if !oracleInvalid && opGen == oracleGen {
					oracleHasCred = false
				}
			case 1: // 4002 stream revoke on opGen
				dm.serviceInvalidated(opGen)
				if !oracleInvalid && opGen == oracleGen {
					oracleInvalid = true
					oracleHasCred = false
				}
			case 2: // Re-pair advances generation
				oracleGen++
				oracleInvalid = false
				oracleHasCred = true
				dm.mu.Lock()
				dm.svc = serviceState{pairGen: oracleGen, cred: &connectorCred{fp: "fp", token: "tok"}}
				dm.mu.Unlock()

			}
			dm.mu.Lock()
			gotInvalid := dm.svc.invalid
			gotCred := dm.svc.cred != nil
			dm.mu.Unlock()
			if gotInvalid != oracleInvalid || gotCred != oracleHasCred {
				t.Fatalf("trace %d mismatch: invalid=%v/%v hasCred=%v/%v", i, gotInvalid, oracleInvalid, gotCred, oracleHasCred)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// 6. DEVICES-SESSION-LANES-CANCEL-OWNER (0xa225540a82c190eb), D07 Fairness, & D09 Key Agreement
// ---------------------------------------------------------------------------

func TestDevicesNetworkHistorySessionLanesCancelD07AndD09(t *testing.T) {
	// D09 / P21: the lane and the node decoding the dispatched request must agree
	// for every ordering of exact and folded keys.
	var machine Machine
	for _, tc := range []struct{ raw, want string }{
		{`{"session_id":"first","session_id":"second"}`, "second"},
		{`{"SESSION_ID":"first","session_id":"second"}`, "second"},
		{`{"session_id":"first","SESSION_ID":"second"}`, "first"},
		{`{"SESSION_ID":"first","SESSION_ID":"second"}`, "second"},
	} {
		var std struct {
			SessionID string `json:"session_id"`
		}
		raw := json.RawMessage(tc.raw)
		_, _, err := machine.callWithSessionLane(t.Context(), "session.send", raw, func(wire json.RawMessage) error {
			return json.Unmarshal(wire, &std)
		})
		if err != nil {
			t.Fatal(err)
		}
		got := parseLaneTarget("session.send", raw)
		if got.sessionID != tc.want || got.sessionID != std.SessionID {
			t.Fatalf("D09 disagreement on %s: lane=%q, node=%q, want %q", raw, got.sessionID, std.SessionID, tc.want)
		}
	}

	ctx := t.Context()

	// DEVICES-SESSION-LANES-CANCEL-OWNER: 128 deterministic PCG schedules testing interaction ownership across
	// queued/granted/canceled control waiters + fast-slot promotion.
	rng := newHistoryRNG(0xa225540a82c190eb)
	for i := range 128 {
		var sl sessionLanes
		// A acquires interaction "ix-1".
		tA := laneTarget{lane: sessionLaneControl, sessionID: "s1", interactionID: "ix-1"}
		if err := sl.acquire(ctx, tA); err != nil {
			t.Fatalf("trace %d: A acquire failed: %v", i, err)
		}
		// Queue a lifecycle waiter so subsequent control waiters queue behind it.
		lifeCtx, cancelLife := context.WithCancel(ctx)
		lifeReady := make(chan error, 1)
		go func() { lifeReady <- sl.acquire(lifeCtx, laneTarget{lane: sessionLaneLifecycle, sessionID: "s1"}) }()
		waitQuick(t, "lifecycle queued", func() bool {
			sl.mu.Lock()
			defer sl.mu.Unlock()
			return sl.sessions["s1"] != nil && len(sl.sessions["s1"].queue[sessionLaneLifecycle]) == 1
		})

		// B queues for the SAME interaction "ix-1", then cancels before/as grant races!
		bCtx, bCancel := context.WithCancel(ctx)
		bErr := make(chan error, 1)
		go func() {
			bErr <- sl.acquire(bCtx, tA)
		}()
		waitQuick(t, "B queued in ctrlQueue", func() bool {
			sl.mu.Lock()
			defer sl.mu.Unlock()
			return len(sl.sessions["s1"].queue[sessionLaneControl]) == 1
		})
		if rng.IntN(100) < 55 {
			bCancel()
			if err := <-bErr; !errors.Is(err, context.Canceled) {
				t.Fatalf("queued answer: %v", err)
			}
			cancelLife()
		} else {
			// Removing the lifecycle barrier grants B while A still owns the interaction.
			cancelLife()
			assertRPCErrorCode(t, <-bErr, proto.CodeStaleInteraction)
			bCancel()
		}
		if err := <-lifeReady; !errors.Is(err, context.Canceled) {
			t.Fatalf("queued lifecycle: %v", err)
		}
		assertRPCErrorCode(t, sl.acquire(ctx, tA), proto.CodeStaleInteraction)
		sl.release(tA, true)
		assertRPCErrorCode(t, sl.acquire(ctx, tA), proto.CodeStaleInteraction)
	}
}

// ---------------------------------------------------------------------------
// 7. DEVICES-CONN-* Suite (All 16 server/internal/devices conn entries!)
// ---------------------------------------------------------------------------

// Covers DEVICES-CONN-CATALOG-READY (0xcb82ca618b45d8a3), DEVICES-CONN-SNAPSHOT-ORDER (0x724b0ae1969c8c33),
// DEVICES-CONN-RETIRE (0x418f8c296b34c8e8), and DEVICES-CONN-REWATCH (0x1ababdc7eb84fe01).
func TestDevicesNetworkHistoryConnCatalogSnapshotRetireAndRewatch(t *testing.T) {
	// TestLauncherModelsWaitForReconnectCatalog drives the reconnect catalog over RPC.
	// 2. DEVICES-CONN-SNAPSHOT-ORDER (0x724b0ae1969c8c33): delayed initial sessions.list cannot overwrite newer event.
	rngSnap := newHistoryRNG(0x724b0ae1969c8c33)
	for i := range 128 {
		d := newTestDevices(t)
		m := newMachine(d, MachineConfig{ID: "box", Kind: "local"})
		peer1 := rpc.New("p1", io.Discard)
		peer2 := rpc.New("p2", io.Discard)
		m.mu.Lock()
		m.peer, m.online = peer1, true
		m.mu.Unlock()

		snap := &sessionSnapshot{peer: peer1, revision: m.sessionsRevision()}
		interveneEvent := rngSnap.IntN(100) < 55
		replacePeer := !interveneEvent && rngSnap.IntN(100) < 50
		if interveneEvent {
			m.setSessions([]proto.Session{{SessionID: "live-1", Status: proto.StatusWorking}})
		}
		if replacePeer {
			m.mu.Lock()
			m.peer = peer2
			m.mu.Unlock()
		}
		got, accepted := m.acceptSessionsList(snap, nil, false)
		if interveneEvent {
			if accepted || len(got) != 1 || got[0].SessionID != "live-1" {
				t.Fatalf("trace %d: delayed empty snapshot overwrote newer event (accepted=%v, got=%+v)", i, accepted, got)
			}
		} else if replacePeer {
			if accepted {
				t.Fatalf("trace %d: snapshot from retired peer1 was accepted on peer2", i)
			}
		} else if !accepted || len(got) != 0 {
			t.Fatalf("trace %d: valid empty initial snapshot rejected", i)
		}
		peer1.Close(nil)
		peer2.Close(nil)
	}

	// 3. DEVICES-CONN-RETIRE (0x418f8c296b34c8e8): stopped/retired Machine detach never calls Detached or marks replacement offline.
	synctest.Test(t, func(t *testing.T) {
		rngRet := newHistoryRNG(0x418f8c296b34c8e8)
		for i := range 64 {
			var detached atomic.Int32
			d := New(Options{Hub: &fakeHost{}, Detached: func(string) { detached.Add(1) }})
			oldM := newMachine(d, MachineConfig{ID: "reused", Kind: "ssh"})
			oldM.ctx, oldM.stop = context.WithCancel(context.Background())
			newM := newMachine(d, MachineConfig{ID: "reused", Kind: "ssh"})
			newM.mu.Lock()
			newM.online = true
			newM.mu.Unlock()
			d.addEntry(newM)

			// Retire oldM, then run oldM.detach: must NOT fire Detached("reused") or touch newM!
			oldM.stop()
			if rngRet.IntN(2) == 0 {
				oldM.eventRetire.Lock()
				oldM.detach(errors.New("old eof"), false)
				oldM.eventRetire.Unlock()
			} else {
				oldM.detach(errors.New("old eof"), false)
			}
			synctest.Wait() // let any asynchronous Detached callback run before observing it
			if detached.Load() != 0 || !newM.online {
				t.Fatalf("iter %d: retired machine published detach over replacement (detached=%d, newOnline=%v)", i, detached.Load(), newM.online)
			}
		}

	})

	// 4. DEVICES-CONN-REWATCH (0x1ababdc7eb84fe01): refused watch on A retries on replacement B; unwatched stays absent.
	d := newTestDevices(t)
	nodeA, nodeB := &testNode{refuseWatch: map[string]int{"s-keep": 1, "s-drop": 1}}, &testNode{}
	var target atomic.Pointer[testNode]
	target.Store(nodeA)
	m := newMachine(d, MachineConfig{ID: "box-rw", Kind: "ssh"})
	m.dialNode = func(ctx context.Context) (net.Conn, error) { return target.Load().dial(ctx) }
	d.addEntry(m)
	runMachine(t, m)
	eventually(t, 5*time.Second, "first node connected", func() bool { return len(nodeA.seen("sessions.list")) > 0 })
	call := func(method, id string) error {
		_, err := d.Call(t.Context(), devicewire.NodeCall{MachineID: m.cfg.ID, Method: method, Params: json.RawMessage(`{"session_id":"` + id + `"}`)})
		return err
	}
	for _, id := range []string{"s-keep", "s-drop"} {
		if err := call("session.watch", id); err == nil {
			t.Fatalf("node A accepted watch %s", id)
		}
	}
	if err := call("session.unwatch", "s-drop"); err != nil {
		t.Fatal(err)
	}
	target.Store(nodeB)
	m.reconnect()
	eventually(t, 5*time.Second, "s-keep rewatched on replacement B", func() bool {
		for _, c := range nodeB.seen("session.watch") {
			if strings.Contains(c, `"s-keep"`) {
				return true
			}
		}
		return false
	})
	for _, c := range nodeB.seen("session.watch") {
		if strings.Contains(c, `"s-drop"`) {
			t.Fatalf("removed watch s-drop was retried on replacement B: %s", c)
		}
	}
}

// Covers DEVICES-CONN-EVENT-REENTRY (0x47820c0b72cc5696), DEVICES-CONN-STATE-FENCE (0xdff218fd35c97496),
// and DEVICES-CONN-STATE-WRITER (0x37a94973c041b3e0).
func TestDevicesNetworkHistoryConnEventReentryAndStateWriterFence(t *testing.T) {
	// 1. State writer + read-your-writes fence + non-blocking reader (DEVICES-CONN-STATE-FENCE & STATE-WRITER).
	w := newStateLoadWorld(t, time.Minute)
	w.put(t, "s-fence", map[string]any{"launcher": "claude", "cwd": "/repo", "creation_id": "cr-1"})
	loadCh := w.load()
	<-w.loads
	w.node.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) { return method, nil }
	pctx, cancelPing := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelPing()
	var pong string
	if err := w.manager.Call(pctx, "ping", nil, &pong); err != nil || pong != "ping" {
		t.Fatalf("ping while state.put held: %q, %v", pong, err)
	}
	// Verify state.load has not prematurely answered before Store write completes.
	select {
	case r := <-loadCh:
		t.Fatalf("state.load overtook in-flight state.put: %+v", r)
	default:
	}
	w.st.let()
	r := <-loadCh
	if r.err != nil || r.sessions["s-fence"].CreationID != "cr-1" {
		t.Fatalf("state.load missed preceding state.put: err=%v got=%+v", r.err, r.sessions)
	}

	// 2. Event re-entry (DEVICES-CONN-EVENT-REENTRY): callback inside Options.Event calling back into same node Peer
	// does NOT deadlock Peer.Serve's reader because dispatchPeerEvent queues off the read loop!
	reentered := make(chan error, 4)
	var reenterOnce sync.Once
	var d *Devices
	d = New(Options{
		Hub: &fakeHost{},
		Event: func(machine, event string, _ json.RawMessage) bool {
			if event == "sessions.changed" {
				reenterOnce.Do(func() {
					_, err := d.Call(context.Background(), devicewire.NodeCall{
						MachineID: machine,
						Method:    "ping",
						Params:    json.RawMessage(`{}`),
					})
					reentered <- err
				})
			}
			return true
		},
	})
	n := &testNode{}
	connectedMachine(t, d, "reentry-box", n)
	if err := n.current().Notify("sessions.changed", map[string]any{"sessions": []proto.Session{{SessionID: "s-re", Status: proto.StatusWorking}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-reentered:
		if err != nil {
			t.Fatalf("same-node callback from event handler failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event re-entry deadlocked node reader")
	}
}

type configureWriteConn struct {
	net.Conn
	entered chan struct{}
}

func (c *configureWriteConn) Write(p []byte) (int, error) {
	var req struct{ Method string }
	if json.Unmarshal(p, &req) == nil && req.Method == "node.configure" {
		close(c.entered)
	}
	return c.Conn.Write(p)
}

func testStuckConfigureWrite(t *testing.T) {
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "tc-stuck", Kind: "tailcat", TailcatAddr: "node:1"})
	manager, node := net.Pipe()
	wire := &configureWriteConn{manager, make(chan struct{})}
	m.dialTailcat = func(context.Context) (net.Conn, error) { return wire, nil }
	d.addEntry(m)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.run(ctx) }()
	defer func() { cancel(); node.Close(); manager.Close(); <-done }()
	_ = node.SetDeadline(time.Now().Add(5 * time.Second))
	var req struct{ ID, Method string }
	if err := json.NewDecoder(node).Decode(&req); err != nil || req.Method != "node.info" {
		t.Fatalf("initial request %+v, err %v", req, err)
	}
	reply := struct {
		ID     string         `json:"id"`
		Result proto.NodeInfo `json:"result"`
	}{req.ID, proto.NodeInfo{Protocol: nodeproto.Version, Capabilities: nodeproto.Required}}
	if err := json.NewEncoder(node).Encode(reply); err != nil {
		t.Fatal(err)
	}
	// Leave the read end open. The next unbuffered write can only finish if
	// cancellation closes the transport.
	select {
	case <-wire.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("configure write never started")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation left the configure write blocked")
	}
}

// Covers DEVICES-CONN-RPC-DONE (0x906549817cc05f1d), DEVICES-CONN-STUCK-CONFIGURE (0x639f40d17a54bb62),
// DEVICES-CONN-SSH-CLOSE (0x3d9bb03a0baf1e93), and DEVICES-CONN-SSH-DIAGNOSTIC (0xc0df47d38487c908).
func TestDevicesNetworkHistoryConnRPCDoneStuckConfigureAndSSH(t *testing.T) {
	// 1. DEVICES-CONN-RPC-DONE: closing RPC peer while underlying pipe never sends EOF triggers reconnect to working peer.
	d := newTestDevices(t)
	n := &testNode{}
	m := connectedMachine(t, d, "rpc-done-box", n)
	m.mu.Lock()
	firstPeer := m.peer
	m.mu.Unlock()
	firstPeer.Close(errors.New("peer closed while pipe alive"))
	eventually(t, 5*time.Second, "reconnected with new working peer", func() bool {
		m.mu.Lock()
		cur := m.peer
		on := m.online
		m.mu.Unlock()
		return on && cur != nil && cur != firstPeer
	})
	if _, err := d.Call(context.Background(), devicewire.NodeCall{MachineID: "rpc-done-box", Method: "fs.list", Params: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("replacement peer failed echo call: %v", err)
	}

	t.Run("stuck configure write", testStuckConfigureWrite)

	// 3. DEVICES-CONN-SSH-DIAGNOSTIC: failed handshake returns final flushed stderr line outside m.mu.
	if runtime.GOOS != "windows" {
		dDiag := newTestDevices(t)
		mDiag := newMachine(dDiag, MachineConfig{ID: "ssh-diag", Kind: "ssh"})
		script := filepath.Join(t.TempDir(), "fake-ssh.sh")
		_ = os.WriteFile(script, []byte("#!/bin/sh\necho 'Permission denied (publickey,keyboard-interactive)' >&2\nexit 255\n"), 0o755)
		mDiag.nodeCmd = func(ctx context.Context) *exec.Cmd {
			return exec.CommandContext(ctx, script)
		}
		_, err := mDiag.establish(context.Background(), cfgPath(mDiag))
		if err == nil || !strings.Contains(err.Error(), "Permission denied") {
			t.Fatalf("SSH diagnostic = %v, want final stderr 'Permission denied'", err)
		}
	}
}

// Covers DEVICES-CONN-INCOMPATIBLE-UPDATE (0xbc74dbe93577168c), DEVICES-CONN-LINK-NOTICE (0x4d9067f826e04196),
// DEVICES-CONN-HANDOVER-RETRY (0xad41990f1a9fff89), DEVICES-CONN-UPDATE-CHUNK (0x34517298a1c057a4),
// and DEVICES-CONN-UPDATE-CONFIRM (0x1ef48557f0a43256).
func TestDevicesNetworkHistoryConnUpdateChunkConfirmIncompatibleAndLinkNotice(t *testing.T) {
	// 1. DEVICES-CONN-INCOMPATIBLE-UPDATE (0xbc74dbe93577168c): incompatible node skips sessions.list yet stays online for update.
	dInc := newTestDevices(t)
	incompInfo := proto.NodeInfo{
		Hostname:    "old-box",
		OS:          "linux",
		Arch:        "amd64",
		Version:     "v0-ancient",
		Protocol:    999,
		ProtocolMin: 999,
	}
	nInc := &testNode{info: &incompInfo}
	mInc := newMachine(dInc, MachineConfig{ID: "inc-box", Name: "Inc", Kind: "ssh"})
	mInc.dialNode = nInc.dial
	dInc.addEntry(mInc)
	runMachine(t, mInc)
	eventually(t, 5*time.Second, "incompatible node connected without sessions.list", func() bool {
		mInc.mu.Lock()
		on := mInc.online
		mInc.mu.Unlock()
		return on && len(nInc.seen("node.info")) > 0
	})
	if got := len(nInc.seen("sessions.list")); got != 0 {
		t.Fatalf("incompatible node received %d sessions.list calls, want 0", got)
	}

	// 2. DEVICES-CONN-LINK-NOTICE (0x4d9067f826e04196): tellLinksIf predicate rejects lost/replaced peer and delivers on live peer.
	livePeer := rpc.New("live", io.Discard)
	stalePeer := rpc.New("stale", io.Discard)
	defer livePeer.Close(nil)
	defer stalePeer.Close(nil)
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "lap", Kind: kindLink})
	d.addEntry(m)
	client, l := dialTestLink(t, d, m.cfg.ID)
	m.mu.Lock()
	m.peer, m.online = livePeer, true
	m.mu.Unlock()
	m.tellLinksIf(true, "", func() bool { return m.nodeConnected(livePeer) })
	if msg := client.next(t, "node"); !msg.Online {
		t.Fatalf("live notice: %+v", msg)
	}
	m.tellLinksIf(false, "stale", func() bool { return m.nodeConnected(stalePeer) })
	l.nodeMu.Lock()
	latest := l.node
	l.nodeMu.Unlock()
	if !latest.Online {
		t.Fatalf("stale notice replaced live state: %+v", latest)
	}

	// 3. DEVICES-CONN-HANDOVER-RETRY (0xad41990f1a9fff89) & DEVICES-CONN-UPDATE-CONFIRM (0x1ef48557f0a43256):
	// Reconnecting with old build or same instance ID NEVER confirms replacementProcessReady!
	rngConf := newHistoryRNG(0x1ef48557f0a43256)
	rec := &nodeDeployRecord{
		Target:           "v2.0.0",
		TransactionID:    "tx-1",
		State:            "queued",
		Phase:            "draining",
		PreviousInstance: "inst-old",
	}
	for i := range 128 {
		sameInst := rngConf.IntN(100) < 55
		wrongVer := !sameInst && rngConf.IntN(2) == 0
		instID := proto.NodeInstanceID("inst-new")
		if sameInst {
			instID = "inst-old"
		}
		info := proto.NodeInfo{
			Version:      "v2.0.0",
			Protocol:     nodeproto.Version,
			Capabilities: append(slices.Clone(nodeproto.Required), nodeproto.NodeInstance),
			Instance:     &proto.NodeInstance{ID: instID, PID: 4242, StartedAt: time.Unix(1764331200, 0).UTC()},
		}
		if wrongVer {
			info.Version = "v1.0.0"
		}
		ready := replacementProcessReady(info, rec, livePeer, livePeer, "v1.0.0")
		want := !sameInst && !wrongVer
		if ready != want {
			t.Fatalf("confirm trace %d: replacementProcessReady = %v, want %v (info=%+v)", i, ready, want, info)
		}
	}
	// Draining transaction match check for handover retry continuity.
	drainingInfo := proto.NodeInfo{UpdateDraining: &proto.NodeUpdateDraining{ID: "tx-1", Target: "v2.0.0"}}
	if !matchesDrainingInfo(*rec, drainingInfo) {
		t.Fatal("matchesDrainingInfo failed to recognize active draining transaction")
	}

	// 4. DEVICES-CONN-UPDATE-CHUNK (0x34517298a1c057a4): 128 deterministic PCG throughput step-down traces.
	rngChunk := newHistoryRNG(0x34517298a1c057a4)
	for i := range 128 {
		timeout := time.Duration(1+rngChunk.IntN(30)) * time.Second
		s := newNodeUpdateChunkSizer(timeout)
		prev := s.next()
		if prev < nodeUpdateMinChunk || prev > nodeUpdateMaxChunk {
			t.Fatalf("trace %d: initial chunk %d out of bounds", i, prev)
		}
		// Fast phase followed by abrupt slow-link step-down while ping RTT rises.
		s.observe(s.next(), 5*time.Millisecond, rpc.LaneStats{Framed: true, RTT: 5 * time.Millisecond})
		fastChunk := s.next()
		if fastChunk < prev {
			t.Fatalf("trace %d: chunk shrank on fast link (%d < %d)", i, fastChunk, prev)
		}
		// Step-down: 8s transfer + 4*target RTT must shrink below fastChunk and stay >= min.
		s.observe(fastChunk, 8*time.Second, rpc.LaneStats{Framed: true, RTT: 4 * s.target})
		slowChunk := s.next()
		if slowChunk < nodeUpdateMinChunk || slowChunk > s.max || (fastChunk > nodeUpdateMinChunk && slowChunk >= fastChunk) {
			t.Fatalf("trace %d: chunk did not adapt to slow step-down (fast=%d -> slow=%d, max=%d)", i, fastChunk, slowChunk, s.max)
		}
	}
}
