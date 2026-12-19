package devices

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type routeLeaseTestNode struct {
	mu           sync.Mutex
	capabilities []string
	managerFeats []string
	epochPrefix  string
	sends        []map[string]any
	events       []nodeNote
	eventCh      chan nodeNote
	doctorResp   map[string]any
	sendErr      error
	sendHook     func(attempt int, params map[string]any) error
}

func startRouteLeaseFixture(t *testing.T, caps []string) (*Devices, *Machine, *fakeHost, *routeLeaseTestNode, *rpc.Peer, *time.Time) {
	t.Helper()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	host := &fakeHost{}
	store := newMemStore()
	d := New(Options{Hub: host, Store: store})
	fullCaps := append(slices.Clone(nodeproto.Required), caps...)
	tn := &routeLeaseTestNode{capabilities: slices.Clone(fullCaps), eventCh: make(chan nodeNote, 32)}

	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	mgrPeer := rpc.New("m", c2sW)
	nodePeer := rpc.New("n", s2cW)

	nodePeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "node.info":
			var q nodeproto.NodeInfoQuery
			_ = json.Unmarshal(params, &q)
			tn.mu.Lock()
			tn.managerFeats = slices.Clone(q.ManagerFeatures)
			tn.epochPrefix = q.RouteEpochPrefix
			c := slices.Clone(tn.capabilities)
			tn.mu.Unlock()
			return proto.NodeInfo{Hostname: "box", Version: "dev", Protocol: nodeproto.Version, Capabilities: c}, nil
		case "session.send":
			var p map[string]any
			_ = json.Unmarshal(params, &p)
			tn.mu.Lock()
			tn.sends = append(tn.sends, p)
			attempt := len(tn.sends)
			hook := tn.sendHook
			err := tn.sendErr
			tn.mu.Unlock()
			if hook != nil {
				if herr := hook(attempt, p); herr != nil {
					return nil, herr
				}
				return map[string]any{"ok": true}, nil
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{"ok": true}, nil
		case "node.doctor":
			tn.mu.Lock()
			resp := tn.doctorResp
			tn.mu.Unlock()
			if resp != nil {
				return resp, nil
			}
			return map[string]any{"checks": []any{}}, nil
		default:
			return map[string]any{}, nil
		}
	}

	m := newMachine(d, MachineConfig{ID: "box", Name: "Box", Kind: "local"})
	m.routeNow = func() time.Time { return now }
	m.routeHold = 10 * time.Second
	m.mu.Lock()
	m.peer = mgrPeer
	m.online = true
	m.info = proto.NodeInfo{Hostname: "box", Version: "dev", Protocol: nodeproto.Version, Capabilities: slices.Clone(fullCaps)}
	m.mu.Unlock()
	mgrPeer.OnEvent = m.onEvent
	nodePeer.OnEvent = func(event string, params json.RawMessage) {
		note := nodeNote{event: event, params: slices.Clone(params)}
		tn.mu.Lock()
		tn.events = append(tn.events, note)
		tn.mu.Unlock()
		select {
		case tn.eventCh <- note:
		default:
		}
	}

	d.mu.Lock()
	d.byID["box"] = m
	d.entries = []*Machine{m}
	d.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = mgrPeer.Serve(ctx, s2cR) }()
	go func() { _ = nodePeer.Serve(ctx, c2sR) }()
	t.Cleanup(func() {
		cancel()
		_ = c2sW.Close()
		_ = s2cW.Close()
		_ = c2sR.Close()
		_ = s2cR.Close()
		mgrPeer.Close(nil)
		nodePeer.Close(nil)
	})
	return d, m, host, tn, nodePeer, &now
}

func makeMultiAppServerRow(id string, routes ...proto.SessionRoute) proto.Session {
	s := proto.Session{
		SessionID:      id,
		Agent:          "codex",
		SourceKind:     "codex_history",
		Status:         proto.StatusIdle,
		Capabilities:   &proto.SessionCapabilities{Read: true},
		ReadOnlyReason: codexMultipleAppServersReason,
	}
	s.SetRoutes(routes)
	return s
}

func pushSessions(t *testing.T, m *Machine, rows ...proto.Session) {
	t.Helper()
	b, err := json.Marshal(map[string]any{"sessions": rows})
	if err != nil {
		t.Fatal(err)
	}
	m.onEvent("sessions.changed", b)
}

func TestRouteLeaseTwoAppServersWritableAndFailover(t *testing.T) {
	d, m, host, tn, _, now := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})

	r1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	r2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	r3 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-3", Live: true, Loaded: true}
	pushSessions(t, m, makeMultiAppServerRow("c0de-1", r1, r2, r3))

	row, ok := d.Session("box", "c0de-1")
	if !ok {
		t.Fatal("session c0de-1 missing")
	}
	if row.Capabilities == nil || !row.Capabilities.Send {
		t.Fatalf("leased multi-app-server row should be writable, got caps=%+v", row.Capabilities)
	}
	if row.ReadOnlyReason != "" {
		t.Fatalf("leased multi-app-server row ReadOnlyReason = %q, want empty", row.ReadOnlyReason)
	}
	if row.SourceKind != "codex_app_server" || row.SourceInstanceID != "as-1" {
		t.Fatalf("leased source = (%q, %q), want (codex_app_server, as-1)", row.SourceKind, row.SourceInstanceID)
	}
	lease1 := row.RouteLease()
	if lease1 == nil || lease1.Holder != r1.Ref() || lease1.Epoch == "" {
		t.Fatalf("initial lease = %+v, want holder=%+v non-empty epoch", lease1, r1.Ref())
	}

	// Forwarded sessions.changed event to the hub also carries the writable leased row.
	evs := host.eventsOf("box", "sessions.changed")
	if len(evs) == 0 {
		t.Fatal("no sessions.changed forwarded to hub")
	}
	var forwarded struct {
		Sessions []proto.Session `json:"sessions"`
	}
	if err := json.Unmarshal(evs[len(evs)-1], &forwarded); err != nil {
		t.Fatal(err)
	}
	if len(forwarded.Sessions) != 1 || forwarded.Sessions[0].RouteLease() == nil || !forwarded.Sessions[0].Capabilities.Send {
		t.Fatalf("forwarded row missing writable lease: %+v", forwarded.Sessions)
	}

	// session.send names the leased holder route.
	if _, err := d.Call(context.Background(), devicewire.NodeCall{
		MachineID: "box",
		Method:    "session.send",
		Params:    json.RawMessage(`{"session_id":"c0de-1","text":"hi"}`),
	}); err != nil {
		t.Fatalf("session.send failed: %v", err)
	}
	tn.mu.Lock()
	if len(tn.sends) != 1 {
		t.Fatalf("sent count = %d, want 1", len(tn.sends))
	}
	gotRoute, _ := tn.sends[0]["route"].(map[string]any)
	tn.mu.Unlock()
	if gotRoute["kind"] != "app_server" || gotRoute["id"] != "as-1" {
		t.Fatalf("injected route = %+v, want app_server:as-1", gotRoute)
	}

	// Quiet session keeps its lease with no list pushes even hours later.
	*now = now.Add(3 * time.Hour)
	still, ok := d.SessionRouteLease("box", "c0de-1")
	if !ok || still.Holder != r1.Ref() || still.Epoch != lease1.Epoch {
		t.Fatalf("quiet session lost or rotated lease: got=%+v want=%+v", still, lease1)
	}

	// Holder drops from list: manager immediately moves lease to as-2 with a fresh epoch.
	pushSessions(t, m, makeMultiAppServerRow("c0de-1", r2, r3))
	row2, _ := d.Session("box", "c0de-1")
	lease2 := row2.RouteLease()
	if lease2 == nil || lease2.Holder != r2.Ref() || lease2.Epoch == lease1.Epoch || lease2.Epoch == "" {
		t.Fatalf("failover lease = %+v, want holder=%+v new epoch != %q", lease2, r2.Ref(), lease1.Epoch)
	}
	if _, err := d.Call(context.Background(), devicewire.NodeCall{
		MachineID: "box",
		Method:    "session.send",
		Params:    json.RawMessage(`{"session_id":"c0de-1","text":"after failover"}`),
	}); err != nil {
		t.Fatalf("post-failover session.send failed: %v", err)
	}
	tn.mu.Lock()
	gotRoute2, _ := tn.sends[1]["route"].(map[string]any)
	tn.mu.Unlock()
	if gotRoute2["kind"] != "app_server" || gotRoute2["id"] != "as-2" {
		t.Fatalf("post-failover route = %+v, want app_server:as-2", gotRoute2)
	}
}

func TestRouteLeasePrecedenceHoldDownAndLastWrite(t *testing.T) {
	d, m, _, _, _, now := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})

	as1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	as2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	as0 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-0", Live: true, Loaded: true}
	rt1 := proto.SessionRoute{Kind: proto.SessionRouteRuntime, ID: "paseo/p1", Live: true}

	// Initial lease goes to as-1 (stable order between as-1 and as-2).
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2))
	l0, _ := d.SessionRouteLease("box", "s1")
	if l0.Holder != as1.Ref() {
		t.Fatalf("initial holder = %+v, want as-1", l0.Holder)
	}

	// Adding a same-tier peer with lexicographically smaller ID (as-0) must NOT flap healthy holder as-1.
	pushSessions(t, m, makeMultiAppServerRow("s1", as0, as1, as2))
	*now = now.Add(30 * time.Second)
	pushSessions(t, m, makeMultiAppServerRow("s1", as0, as1, as2))
	lSame, _ := d.SessionRouteLease("box", "s1")
	if lSame.Holder != as1.Ref() || lSame.Epoch != l0.Epoch {
		t.Fatalf("same-tier peer flapped holder: got=%+v want=%+v", lSame, l0)
	}

	// A strictly better route (live runtime) arrives: must wait out hold-down while as-1 stays available.
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2, rt1))
	lHold1, _ := d.SessionRouteLease("box", "s1")
	if lHold1.Holder != as1.Ref() || lHold1.Epoch != l0.Epoch {
		t.Fatalf("switched before hold-down: got=%+v want=%+v", lHold1, l0)
	}
	*now = now.Add(5 * time.Second)
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2, rt1))
	lHold2, _ := d.SessionRouteLease("box", "s1")
	if lHold2.Holder != as1.Ref() || lHold2.Epoch != l0.Epoch {
		t.Fatalf("switched mid hold-down: got=%+v want=%+v", lHold2, l0)
	}

	// Once hold-down elapses with runtime still better, switch to runtime with a new epoch.
	*now = now.Add(6 * time.Second)
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2, rt1))
	lRT, _ := d.SessionRouteLease("box", "s1")
	if lRT.Holder != rt1.Ref() || lRT.Epoch == l0.Epoch {
		t.Fatalf("did not switch after hold-down: got=%+v, prev=%+v", lRT, l0)
	}

	// When the live runtime becomes offline (unavailable), failover is immediate.
	rtOffline := rt1
	rtOffline.Live = false
	// First record a successful write on as-2 so Tier 4 (last successful write) prefers as-2 over as-1.
	m.recordRouteWriteSuccess("s1", as2.Ref())
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2, rtOffline))
	lAfter, _ := d.SessionRouteLease("box", "s1")
	if lAfter.Holder != as2.Ref() || lAfter.Epoch == lRT.Epoch {
		t.Fatalf("failover after runtime offline = %+v, want last-write route as-2 with new epoch", lAfter)
	}

	// Downgrading the current holder from Live=true to Live=false (while Loaded=true) replaces it immediately
	// when another Live=true candidate is available.
	as2Downgraded := as2
	as2Downgraded.Live = false
	pushSessions(t, m, makeMultiAppServerRow("s1", as1, as2Downgraded))
	lDown, _ := d.SessionRouteLease("box", "s1")
	if lDown.Holder != as1.Ref() || lDown.Epoch == lAfter.Epoch {
		t.Fatalf("downgraded holder was not replaced immediately: got=%+v prev=%+v", lDown, lAfter)
	}
}

func TestRouteLeaseOwnerPinAndUnavailablePin(t *testing.T) {
	d, m, _, tn, _, _ := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})

	as1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	as2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	as3 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-3", Live: true, Loaded: true}
	pushSessions(t, m, makeMultiAppServerRow("s-pin", as1, as2, as3))

	pin := as2.Ref()
	if err := d.SetSessionRoutePin(context.Background(), "box", "s-pin", &pin); err != nil {
		t.Fatalf("SetSessionRoutePin failed: %v", err)
	}
	row, _ := d.Session("box", "s-pin")
	if l := row.RouteLease(); l == nil || l.Holder != pin || l.Pinned == nil || *l.Pinned != pin || l.PinUnavailable {
		t.Fatalf("after pin: lease = %+v, want holder=as-2 pinned=as-2 unavailable=false", l)
	}

	// Pinned route disappears while two other routes remain: moves to as-1 and marks pin_unavailable.
	pushSessions(t, m, makeMultiAppServerRow("s-pin", as1, as3))
	row, _ = d.Session("box", "s-pin")
	if l := row.RouteLease(); l == nil || l.Holder != as1.Ref() || l.Pinned == nil || *l.Pinned != pin || !l.PinUnavailable {
		t.Fatalf("after pinned route gone (multi): lease = %+v, want holder=as-1 pin_unavailable=true", l)
	}
	if !row.Capabilities.Send {
		t.Fatalf("row with unavailable pin became unwritable: %+v", row.Capabilities)
	}

	// Pinned route disappears leaving only a single route (no routes field on wire): stays writable and still flags pin_unavailable.
	singleRow := proto.Session{
		SessionID:        "s-pin",
		Agent:            "codex",
		SourceKind:       "codex_app_server",
		SourceInstanceID: "as-1",
		Status:           proto.StatusIdle,
		Capabilities:     &proto.SessionCapabilities{Read: true, Send: true},
	}
	pushSessions(t, m, singleRow)
	row, _ = d.Session("box", "s-pin")
	if l := row.RouteLease(); l == nil || l.Pinned == nil || *l.Pinned != pin || !l.PinUnavailable {
		t.Fatalf("after pinned route gone (single): lease = %+v, want pinned=as-2 pin_unavailable=true", l)
	}
	if _, err := d.Call(context.Background(), devicewire.NodeCall{
		MachineID: "box",
		Method:    "session.send",
		Params:    json.RawMessage(`{"session_id":"s-pin","text":"still writable"}`),
	}); err != nil {
		t.Fatalf("send on single-route fallback with unavailable pin failed: %v", err)
	}
	tn.mu.Lock()
	if _, hasRoute := tn.sends[len(tn.sends)-1]["route"]; hasRoute {
		t.Fatalf("single-route fallback unexpectedly injected route: %+v", tn.sends[len(tn.sends)-1])
	}
	tn.mu.Unlock()
}

func TestRouteLeaseOlderNodeUntouchedAndDoctorAnnotated(t *testing.T) {
	// Pre-handshake node (Protocol == 0) must not claim session_routes_v1 or session_route_leases_v1.
	legacy := proto.NodeInfo{Hostname: "legacy", Version: "old"}
	if nodeHas(legacy, nodeproto.SessionRoutes) || nodeHas(legacy, nodeproto.SessionRouteLeases) {
		t.Fatalf("pre-handshake node falsely matched route capabilities")
	}

	// Older node without session_route_leases_v1 (even if it sends routes via session_routes_v1).
	dOld, mOld, _, tnOld, _, _ := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes})
	r1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	r2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	pushSessions(t, mOld, makeMultiAppServerRow("c0de-old", r1, r2))

	rowOld, _ := dOld.Session("box", "c0de-old")
	if rowOld.Capabilities.Send || rowOld.ReadOnlyReason != codexMultipleAppServersReason || rowOld.RouteLease() != nil {
		t.Fatalf("older node row was altered: caps=%+v reason=%q lease=%+v", rowOld.Capabilities, rowOld.ReadOnlyReason, rowOld.RouteLease())
	}
	// Client-supplied "route" is stripped on older nodes and unleased sessions.
	if _, err := dOld.Call(context.Background(), devicewire.NodeCall{
		MachineID: "box",
		Method:    "session.send",
		Params:    json.RawMessage(`{"session_id":"c0de-old","text":"legacy","route":{"kind":"app_server","id":"as-2"}}`),
	}); err != nil {
		t.Fatalf("legacy send failed: %v", err)
	}
	tnOld.mu.Lock()
	if _, hasRoute := tnOld.sends[0]["route"]; hasRoute {
		t.Fatalf("manager passed route to older node: %+v", tnOld.sends[0])
	}
	tnOld.mu.Unlock()

	// Newer node: CallNode injects route too, and node.doctor output has session-routes items annotated with holder & epoch.
	dNew, mNew, _, tnNew, _, _ := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})
	pushSessions(t, mNew, makeMultiAppServerRow("c0de-doc", r1, r2))
	lease, ok := dNew.SessionRouteLease("box", "c0de-doc")
	if !ok {
		t.Fatal("expected active lease for c0de-doc")
	}
	if _, err := dNew.CallNode(context.Background(), "box", "session.send", json.RawMessage(`{"session_id":"c0de-doc","text":"from assistant"}`)); err != nil {
		t.Fatalf("CallNode session.send failed: %v", err)
	}
	tnNew.mu.Lock()
	gotCallNodeRoute, _ := tnNew.sends[0]["route"].(map[string]any)
	tnNew.mu.Unlock()
	if gotCallNodeRoute["kind"] != "app_server" || gotCallNodeRoute["id"] != "as-1" {
		t.Fatalf("CallNode injected route = %+v, want app_server:as-1", gotCallNodeRoute)
	}
	tnNew.mu.Lock()
	tnNew.doctorResp = map[string]any{
		"checks": []map[string]any{
			{
				"name":   "session-routes",
				"status": "ok",
				"detail": "1 multi-route session",
				"items":  []string{"c0de-doc: app_server:as-1 (live, loaded), app_server:as-2 (live, loaded)"},
			},
		},
	}
	tnNew.mu.Unlock()
	out, err := dNew.Call(context.Background(), devicewire.NodeCall{
		MachineID: "box",
		Method:    "node.doctor",
		Params:    json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("node.doctor failed: %v", err)
	}
	var doc struct {
		Checks []struct {
			Name  string   `json:"name"`
			Items []string `json:"items"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Checks) != 1 || len(doc.Checks[0].Items) != 1 {
		t.Fatalf("unexpected doctor checks: %+v", doc.Checks)
	}
	gotItem := doc.Checks[0].Items[0]
	if !strings.Contains(gotItem, "holder=app_server:as-1") || !strings.Contains(gotItem, "epoch="+string(lease.Epoch)) {
		t.Fatalf("doctor item missing holder/epoch: %q", gotItem)
	}
}

func TestRouteLeaseClearedOnDisconnectNotPlannedSwitch(t *testing.T) {
	d, m, _, _, _, _ := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})
	r1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	r2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	pushSessions(t, m, makeMultiAppServerRow("c0de-disc", r1, r2))

	l1, ok := d.SessionRouteLease("box", "c0de-disc")
	if !ok {
		t.Fatal("expected active lease")
	}

	// Planned path switch keeps soft leases intact.
	m.detach(nil, true)
	if l2, ok := d.SessionRouteLease("box", "c0de-disc"); !ok || l2.Epoch != l1.Epoch {
		t.Fatalf("planned switch cleared lease: ok=%v got=%+v want=%+v", ok, l2, l1)
	}

	// Genuine disconnect clears soft leases (while keeping stored pins).
	pin := r2.Ref()
	_ = d.SetSessionRoutePin(context.Background(), "box", "c0de-disc", &pin)
	m.mu.Lock()
	m.online = true
	m.reconnectGrace = 0
	m.mu.Unlock()
	m.detach(io.EOF, false)
	if _, ok := d.SessionRouteLease("box", "c0de-disc"); ok {
		t.Fatal("genuine disconnect left stale soft lease active")
	}
	// When node reconnects and sends the list again, stored pin is still honored with a fresh epoch.
	m.mu.Lock()
	m.online = true
	m.mu.Unlock()
	pushSessions(t, m, makeMultiAppServerRow("c0de-disc", r1, r2))
	l3, ok := d.SessionRouteLease("box", "c0de-disc")
	if !ok || l3.Holder != pin || l3.Epoch == l1.Epoch {
		t.Fatalf("after reconnect with stored pin: got=%+v want holder=%+v fresh epoch", l3, pin)
	}
}

func TestRouteEpochFencingAndSingleReroute(t *testing.T) {
	caps := []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases, nodeproto.SessionRouteFencing}
	r1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	r2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}
	staleNone := &rpc.Error{Code: proto.CodeStaleRoute, Message: "stale", Data: json.RawMessage(`{"delivered":"none"}`)}

	t.Run("process-scoped epoch prefix is stable and monotonic", func(t *testing.T) {
		var gen routeEpochGen
		p1 := gen.prefixID()
		p2 := gen.prefixID()
		if p1 == "" || p1 != p2 {
			t.Fatalf("prefixID unstable: %q vs %q", p1, p2)
		}
		e1 := gen.next()
		e2 := gen.next()
		if string(e1) != p1+":1" || string(e2) != p1+":2" {
			t.Fatalf("epochs = (%q, %q), want (%q, %q)", e1, e2, p1+":1", p1+":2")
		}
	})

	t.Run("Call reroutes once on stale_route with delivered none", func(t *testing.T) {
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
		pushSessions(t, m, makeMultiAppServerRow("c0de-f1", r1, r2))
		l1, ok := d.SessionRouteLease("box", "c0de-f1")
		if !ok || l1.Holder != r1.Ref() {
			t.Fatalf("initial lease = %+v, want as-1", l1)
		}

		// Simulate race: attempt 1 arrives with epoch 1 after holder switched to as-2 (epoch 2).
		tn.mu.Lock()
		tn.sendHook = func(attempt int, _ map[string]any) error {
			if attempt == 1 {
				// While write 1 was in flight, as-1 went offline so the manager moved the lease to as-2.
				r1Dead := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: false, Loaded: false}
				pushSessions(t, m, makeMultiAppServerRow("c0de-f1", r1Dead, r2))
				return staleNone
			}
			return nil
		}
		tn.mu.Unlock()

		_, err := d.Call(context.Background(), devicewire.NodeCall{
			MachineID: "box",
			Method:    "session.send",
			Params:    json.RawMessage(`{"session_id":"c0de-f1","text":"hi"}`),
		})
		if err != nil {
			t.Fatalf("Call should succeed after single reroute, got err: %v", err)
		}
		l2, ok := d.SessionRouteLease("box", "c0de-f1")
		if !ok || l2.Holder != r2.Ref() || l2.Epoch == l1.Epoch {
			t.Fatalf("new lease = %+v, want as-2 with fresh epoch", l2)
		}
		tn.mu.Lock()
		defer tn.mu.Unlock()
		if len(tn.sends) != 2 {
			t.Fatalf("node send attempts = %d, want 2", len(tn.sends))
		}
		if tn.sends[0]["route_epoch"] != string(l1.Epoch) {
			t.Fatalf("attempt 1 route_epoch = %v, want %s", tn.sends[0]["route_epoch"], l1.Epoch)
		}
		if tn.sends[1]["route_epoch"] != string(l2.Epoch) {
			t.Fatalf("attempt 2 route_epoch = %v, want %s", tn.sends[1]["route_epoch"], l2.Epoch)
		}
		route2, _ := tn.sends[1]["route"].(map[string]any)
		if route2["kind"] != "app_server" || route2["id"] != "as-2" {
			t.Fatalf("attempt 2 route = %+v, want app_server:as-2", route2)
		}
	})

	t.Run("CallNode reroutes once and drops route when session becomes single-route", func(t *testing.T) {
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
		pushSessions(t, m, makeMultiAppServerRow("c0de-f2", r1, r2))

		tn.mu.Lock()
		tn.sendHook = func(attempt int, _ map[string]any) error {
			if attempt == 1 {
				// Session collapsed to single route while write 1 was in flight.
				pushSessions(t, m, proto.Session{SessionID: "c0de-f2", Agent: "codex", Status: proto.StatusIdle})
				return staleNone
			}
			return nil
		}
		tn.mu.Unlock()

		if _, err := d.CallNode(context.Background(), "box", "session.send", json.RawMessage(`{"session_id":"c0de-f2","text":"hi"}`)); err != nil {
			t.Fatalf("CallNode should succeed on single reroute: %v", err)
		}
		tn.mu.Lock()
		defer tn.mu.Unlock()
		if len(tn.sends) != 2 {
			t.Fatalf("CallNode attempts = %d, want 2", len(tn.sends))
		}
		if _, hasRoute := tn.sends[1]["route"]; hasRoute {
			t.Fatalf("single-route retry must omit route: %+v", tn.sends[1])
		}
		if _, hasEpoch := tn.sends[1]["route_epoch"]; hasEpoch {
			t.Fatalf("single-route retry must omit route_epoch: %+v", tn.sends[1])
		}
	})

	t.Run("reroutes at most once even if retry is also stale", func(t *testing.T) {
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
		pushSessions(t, m, makeMultiAppServerRow("c0de-f3", r1, r2))
		r1Dead := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: false, Loaded: false}

		tn.mu.Lock()
		tn.sendHook = func(attempt int, _ map[string]any) error {
			if attempt == 1 {
				pushSessions(t, m, makeMultiAppServerRow("c0de-f3", r1Dead, r2))
			} else if attempt == 2 {
				pushSessions(t, m, proto.Session{SessionID: "c0de-f3", Agent: "codex", Status: proto.StatusIdle})
			}
			return staleNone
		}
		tn.mu.Unlock()

		_, err := d.Call(context.Background(), devicewire.NodeCall{
			MachineID: "box",
			Method:    "session.send",
			Params:    json.RawMessage(`{"session_id":"c0de-f3","text":"hi"}`),
		})
		if !isStaleRouteNotDelivered(err) {
			t.Fatalf("expected stale_route error after single reroute, got %v", err)
		}
		tn.mu.Lock()
		got := len(tn.sends)
		tn.mu.Unlock()
		if got != 2 {
			t.Fatalf("attempts = %d, want at most 2 (1 initial + 1 reroute)", got)
		}
	})

	t.Run("unclear outcomes are never retried", func(t *testing.T) {
		cases := []struct {
			name string
			err  error
		}{
			{"stale_route delivered unknown", &rpc.Error{Code: proto.CodeStaleRoute, Message: "unclear", Data: json.RawMessage(`{"delivered":"unknown"}`)}},
			{"stale_route missing delivered", &rpc.Error{Code: proto.CodeStaleRoute, Message: "no data"}},
			{"other rpc refusal", &rpc.Error{Code: "codex_writer_busy", Message: "busy", Data: json.RawMessage(`{"delivered":"none"}`)}},
			{"context deadline exceeded", context.DeadlineExceeded},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
				pushSessions(t, m, makeMultiAppServerRow("c0de-unclear", r1, r2))
				r1Dead := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: false, Loaded: false}

				tn.mu.Lock()
				tn.sendHook = func(_ int, _ map[string]any) error {
					pushSessions(t, m, makeMultiAppServerRow("c0de-unclear", r1Dead, r2))
					return tc.err
				}
				tn.mu.Unlock()

				_, err := d.Call(context.Background(), devicewire.NodeCall{
					MachineID: "box",
					Method:    "session.send",
					Params:    json.RawMessage(`{"session_id":"c0de-unclear","text":"hi"}`),
				})
				if err == nil {
					t.Fatal("expected error")
				}
				tn.mu.Lock()
				got := len(tn.sends)
				tn.mu.Unlock()
				if got != 1 {
					t.Fatalf("%s retried %d times, want 1 (never retry unclear outcome)", tc.name, got)
				}
			})
		}
	})

	t.Run("older node without session_route_fencing_v1 omits route_epoch and strips spoofed epoch", func(t *testing.T) {
		legacy := proto.NodeInfo{Protocol: 0}
		if nodeHas(legacy, nodeproto.SessionRouteFencing) {
			t.Fatal("pre-handshake node must not claim session_route_fencing_v1")
		}
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases})
		pushSessions(t, m, makeMultiAppServerRow("c0de-old", r1, r2))

		if _, err := d.Call(context.Background(), devicewire.NodeCall{
			MachineID: "box",
			Method:    "session.send",
			Params:    json.RawMessage(`{"session_id":"c0de-old","text":"hi","route_epoch":"spoof:99"}`),
		}); err != nil {
			t.Fatalf("send failed: %v", err)
		}
		tn.mu.Lock()
		defer tn.mu.Unlock()
		if _, hasEpoch := tn.sends[0]["route_epoch"]; hasEpoch {
			t.Fatalf("manager sent route_epoch to non-fencing node: %+v", tn.sends[0])
		}
		route, _ := tn.sends[0]["route"].(map[string]any)
		if route["id"] != "as-1" {
			t.Fatalf("route = %+v, want as-1", route)
		}
	})

	t.Run("proactive fence event sent only on lease epoch change", func(t *testing.T) {
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
		pushSessions(t, m, makeMultiAppServerRow("c0de-ev", r1, r2))

		waitFenceEvent := func() nodeNote {
			t.Helper()
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			for {
				select {
				case ev := <-tn.eventCh:
					if ev.event == nodeproto.EventRouteFence {
						return ev
					}
				case <-timer.C:
					t.Fatalf("timed out waiting for %s event", nodeproto.EventRouteFence)
					return nodeNote{}
				}
			}
		}

		// Initial lease emits 1 fence event.
		ev1 := waitFenceEvent()
		l1, _ := d.SessionRouteLease("box", "c0de-ev")
		if !strings.Contains(string(ev1.params), string(l1.Epoch)) {
			t.Fatalf("initial fence event = %s, want epoch %s", ev1.params, l1.Epoch)
		}

		// Unchanged list push emits zero additional fence events.
		pushSessions(t, m, makeMultiAppServerRow("c0de-ev", r1, r2))
		// Failover to as-2 emits a second fence event with the new epoch.
		r1Dead := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: false, Loaded: false}
		pushSessions(t, m, makeMultiAppServerRow("c0de-ev", r1Dead, r2))
		ev2 := waitFenceEvent()
		l2, _ := d.SessionRouteLease("box", "c0de-ev")
		if !strings.Contains(string(ev2.params), string(l2.Epoch)) || !strings.Contains(string(ev2.params), `"as-2"`) {
			t.Fatalf("failover fence event = %s, want as-2 epoch %s", ev2.params, l2.Epoch)
		}
	})
}

type failingRoutePinStore struct {
	*memStore
	mu         sync.Mutex
	settingErr error
	putErr     error
}

func (s *failingRoutePinStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	err := s.settingErr
	s.mu.Unlock()
	if err != nil {
		return false, err
	}
	return s.memStore.Setting(ctx, key, out)
}

func (s *failingRoutePinStore) PutSetting(ctx context.Context, key string, v any) error {
	s.mu.Lock()
	err := s.putErr
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.memStore.PutSetting(ctx, key, v)
}

func TestSetSessionRoutePinStoreFailuresPreserveStateAndPins(t *testing.T) {
	caps := []string{nodeproto.SessionRoutes, nodeproto.SessionRouteLeases, nodeproto.SessionRouteFencing}
	r1 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-1", Live: true, Loaded: true}
	r2 := proto.SessionRoute{Kind: proto.SessionRouteAppServer, ID: "as-2", Live: true, Loaded: true}

	t.Run("PutSetting failure leaves pins, leases, sessions, and node fences unchanged", func(t *testing.T) {
		d, m, _, tn, _, _ := startRouteLeaseFixture(t, caps)
		st := &failingRoutePinStore{memStore: newMemStore()}
		d.opts.Store = st

		pushSessions(t, m, makeMultiAppServerRow("s-save-fail", r1, r2))
		// Drain the initial lease fence notification so only new fences appear below.
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-tn.eventCh:
		case <-timer.C:
			t.Fatal("timed out waiting for initial route fence event")
		}

		lBefore, ok := d.SessionRouteLease("box", "s-save-fail")
		if !ok || lBefore.Holder != r1.Ref() {
			t.Fatalf("initial lease = %+v (ok=%v), want holder as-1", lBefore, ok)
		}

		st.mu.Lock()
		st.putErr = errors.New("store write failed")
		st.mu.Unlock()

		pin := r2.Ref()
		if err := d.SetSessionRoutePin(context.Background(), "box", "s-save-fail", &pin); err == nil {
			t.Fatal("SetSessionRoutePin succeeded despite PutSetting failure")
		}

		// Flush the RPC stream with a synchronous node call so any prematurely queued route.fence would arrive.
		if _, err := d.Call(context.Background(), devicewire.NodeCall{
			MachineID: "box",
			Method:    "node.doctor",
		}); err != nil {
			t.Fatalf("sync call failed: %v", err)
		}

		m.mu.Lock()
		_, hasPin := m.routeLeases.pins["s-save-fail"]
		m.mu.Unlock()
		if hasPin {
			t.Fatal("in-memory pin was retained after PutSetting failed")
		}
		lAfter, ok := d.SessionRouteLease("box", "s-save-fail")
		if !ok || lAfter.Holder != lBefore.Holder || lAfter.Epoch != lBefore.Epoch || lAfter.Pinned != nil {
			t.Fatalf("lease mutated despite PutSetting failure: got=%+v want=%+v", lAfter, lBefore)
		}
		row, _ := d.Session("box", "s-save-fail")
		if rl := row.RouteLease(); rl == nil || rl.Holder != lBefore.Holder || rl.Pinned != nil {
			t.Fatalf("session snapshot mutated despite PutSetting failure: got=%+v", rl)
		}
		select {
		case ev := <-tn.eventCh:
			t.Fatalf("unexpected node event emitted on failed pin save: %s %s", ev.event, ev.params)
		default:
		}
	})

	t.Run("transient Setting read failure does not wipe existing persisted pins", func(t *testing.T) {
		d, m, _, _, _, _ := startRouteLeaseFixture(t, caps)
		st := &failingRoutePinStore{memStore: newMemStore()}
		d.opts.Store = st

		existing := map[string]proto.SessionRouteRef{"s-existing": r1.Ref()}
		if err := st.memStore.PutSetting(context.Background(), routePinsKey("box"), existing); err != nil {
			t.Fatalf("seed pins: %v", err)
		}
		// Simulate a freshly restarted manager whose pins have not been loaded yet.
		m.mu.Lock()
		m.routeLeases.pins = nil
		m.routeLeases.pinsLoaded = false
		m.mu.Unlock()

		st.mu.Lock()
		st.settingErr = errors.New("transient store read failure")
		st.mu.Unlock()

		newPin := r2.Ref()
		if err := d.SetSessionRoutePin(context.Background(), "box", "s-new", &newPin); err == nil {
			t.Fatal("SetSessionRoutePin succeeded despite failed load of existing pins")
		}

		st.mu.Lock()
		st.settingErr = nil
		st.mu.Unlock()

		var persisted map[string]proto.SessionRouteRef
		ok, err := st.Setting(context.Background(), routePinsKey("box"), &persisted)
		if err != nil || !ok {
			t.Fatalf("read persisted pins: ok=%v err=%v", ok, err)
		}
		if got, exists := persisted["s-existing"]; !exists || got != r1.Ref() {
			t.Fatalf("existing persisted pin was wiped on load failure: got=%+v", persisted)
		}

		// Once reads recover, setting s-new merges with s-existing instead of clobbering it.
		if err := d.SetSessionRoutePin(context.Background(), "box", "s-new", &newPin); err != nil {
			t.Fatalf("retry SetSessionRoutePin after recovery failed: %v", err)
		}
		persisted = nil
		if _, err := st.Setting(context.Background(), routePinsKey("box"), &persisted); err != nil {
			t.Fatalf("read merged pins: %v", err)
		}
		if persisted["s-existing"] != r1.Ref() || persisted["s-new"] != r2.Ref() {
			t.Fatalf("merged persisted pins = %+v, want both s-existing and s-new", persisted)
		}
	})
}
