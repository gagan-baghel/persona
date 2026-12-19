package devices

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/streams"
)

// netAuditMemStore is memStore implementing netTunnelAuditStore in memory.
type netAuditMemStore struct {
	*memStore
	mu   sync.Mutex
	rows []db.NetTunnelAudit
}

func newNetAuditMemStore() *netAuditMemStore {
	return &netAuditMemStore{memStore: newMemStore()}
}

func (s *netAuditMemStore) AddNetTunnelAudit(_ context.Context, a db.NetTunnelAudit) error {
	if a.ID == "" || a.FromMachine == "" || a.ToMachine == "" || a.State == "" {
		return errors.New("net tunnel audit: id, machines and state are required")
	}
	if a.Port < 0 || a.Port > 65535 {
		return fmt.Errorf("net tunnel audit: port %d out of range", a.Port)
	}
	if a.Via != "" && !nodeproto.NetVia(a.Via).Valid() {
		return fmt.Errorf("net tunnel audit: invalid via %q", a.Via)
	}
	if !nodeproto.NetState(a.State).Valid() {
		return fmt.Errorf("net tunnel audit: invalid state %q", a.State)
	}
	if (a.State == string(nodeproto.NetStateOpen)) != (a.EndedAt == nil) {
		return errors.New("net tunnel audit: open state must match nil ended_at")
	}
	if a.StartedAt.IsZero() {
		a.StartedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, a)
	return nil
}

func (s *netAuditMemStore) EndNetTunnelAudit(_ context.Context, id string, end db.NetTunnelEnd) (bool, error) {
	if id == "" || end.State == "" || end.State == string(nodeproto.NetStateOpen) {
		return false, errors.New("net tunnel audit: an id and an end state are required")
	}
	if end.At.IsZero() {
		end.At = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.rows {
		if s.rows[i].ID == id && s.rows[i].State == string(nodeproto.NetStateOpen) {
			at := end.At
			s.rows[i].EndedAt = &at
			s.rows[i].BytesOut = end.BytesOut
			s.rows[i].BytesIn = end.BytesIn
			s.rows[i].State = end.State
			s.rows[i].Code = end.Code
			s.rows[i].Error = end.Error
			return true, nil
		}
	}
	return false, nil
}

func (s *netAuditMemStore) CloseOpenNetTunnelAudits(_ context.Context, at time.Time, code string) (int64, error) {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for i := range s.rows {
		if s.rows[i].State == string(nodeproto.NetStateOpen) {
			endAt := at
			if s.rows[i].StartedAt.After(endAt) {
				endAt = s.rows[i].StartedAt
			}
			s.rows[i].EndedAt = &endAt
			s.rows[i].State = string(nodeproto.NetStateCut)
			s.rows[i].Code = code
			n++
		}
	}
	return n, nil
}

func (s *netAuditMemStore) NetTunnelAudits(_ context.Context, machine string, limit int) ([]db.NetTunnelAudit, error) {
	if limit <= 0 || limit > nodeproto.NetAuditMostRows {
		limit = nodeproto.NetAuditDefaultRows
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.NetTunnelAudit, 0, len(s.rows))
	for i := len(s.rows) - 1; i >= 0; i-- {
		r := s.rows[i]
		if machine == "" || r.FromMachine == machine || r.ToMachine == machine {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

func (s *netAuditMemStore) all() []db.NetTunnelAudit {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]db.NetTunnelAudit(nil), s.rows...)
}

func (s *netAuditMemStore) find(id string) (db.NetTunnelAudit, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.rows {
		if r.ID == id {
			return r, true
		}
	}
	return db.NetTunnelAudit{}, false
}

// netStreamEvent records one stream.* event received by a fake tunnel node.
type netStreamEvent struct {
	event  string
	params json.RawMessage
	id     string
	data   []byte
	n      int
	abort  bool
	errMsg string
}

// netFakeNode simulates a node supporting (or optionally lacking) nodeproto.NetTunnel.
type netFakeNode struct {
	mu           sync.Mutex
	id           string
	uid          string
	protocol     int
	capabilities []string
	exposed      []int
	peer         *rpc.Peer
	conns        []net.Conn
	gone         bool
	managerFeats []string
	exposedCalls int
	acceptCalls  int
	events       []netStreamEvent
	netEvents    []string // any net.* event delivered to the node
	eventCh      chan netStreamEvent
	eventSig     chan struct{} // closed and replaced whenever an event is recorded
	mux          *streams.Mux
	acceptFn     func(ctx context.Context, p *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error)
}

func newNetFakeNode(id string, exposed ...int) *netFakeNode {
	return &netFakeNode{
		id:           id,
		uid:          "uid-" + id,
		protocol:     nodeproto.Version,
		capabilities: append(announcedWithoutNetTunnel(), nodeproto.NetTunnel),
		exposed:      slices.Clone(exposed),
		eventCh:      make(chan netStreamEvent, 256),
		eventSig:     make(chan struct{}),
	}
}

func (n *netFakeNode) dial(context.Context) (net.Conn, error) {
	n.mu.Lock()
	if n.gone {
		n.mu.Unlock()
		return nil, errors.New("unreachable")
	}
	managerSide, nodeSide := net.Pipe()
	p := rpc.New("n", nodeSide)
	n.peer = p
	n.conns = append(n.conns, managerSide, nodeSide)
	n.mu.Unlock()

	p.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "node.info":
			var q nodeproto.NodeInfoQuery
			_ = json.Unmarshal(params, &q)
			n.mu.Lock()
			n.managerFeats = slices.Clone(q.ManagerFeatures)
			info := proto.NodeInfo{
				Hostname:     n.id,
				MachineUID:   n.uid,
				OS:           "linux",
				Arch:         "amd64",
				Home:         "/home/me",
				Version:      "test",
				Protocol:     n.protocol,
				ProtocolMin:  nodeproto.MinVersion,
				Capabilities: slices.Clone(n.capabilities),
			}
			n.mu.Unlock()
			return info, nil
		case "sessions.list":
			return map[string]any{"sessions": []proto.Session{}}, nil
		case nodeproto.MethodNetExposed:
			n.mu.Lock()
			n.exposedCalls++
			ports := slices.Clone(n.exposed)
			n.mu.Unlock()
			if ports == nil {
				ports = []int{}
			}
			return nodeproto.NetExposed{Ports: ports}, nil
		case nodeproto.MethodNetAccept:
			n.mu.Lock()
			n.acceptCalls++
			n.mu.Unlock()
			var req nodeproto.NetAccept
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, &rpc.Error{Code: string(nodeproto.NetCodeBadRequest), Message: err.Error()}
			}
			n.mu.Lock()
			fn := n.acceptFn
			n.mu.Unlock()
			if fn != nil {
				return fn(ctx, p, req)
			}
			return nodeproto.NetAcceptReply{StreamVersion: nodeproto.NetStreamVersion}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}
	p.OnEvent = func(event string, params json.RawMessage) {
		n.mu.Lock()
		mux := n.mux
		if strings.HasPrefix(event, "net.") {
			n.netEvents = append(n.netEvents, event)
		}
		n.mu.Unlock()
		if strings.HasPrefix(event, "stream.") {
			var msg struct {
				ID    string `json:"id"`
				Data  []byte `json:"data"`
				N     int    `json:"n"`
				Abort bool   `json:"abort"`
				Error string `json:"error"`
			}
			_ = json.Unmarshal(params, &msg)
			ev := netStreamEvent{
				event:  event,
				params: append(json.RawMessage(nil), params...),
				id:     msg.ID,
				data:   msg.Data,
				n:      msg.N,
				abort:  msg.Abort,
				errMsg: msg.Error,
			}
			n.mu.Lock()
			n.events = append(n.events, ev)
			close(n.eventSig)
			n.eventSig = make(chan struct{})
			n.mu.Unlock()
			select {
			case n.eventCh <- ev:
			default:
			}
			if mux != nil {
				mux.Event(event, params)
			}
		}
	}
	go func() {
		_ = p.Serve(context.Background(), nodeSide)
		_ = nodeSide.Close()
	}()
	return managerSide, nil
}

func (n *netFakeNode) currentPeer() *rpc.Peer {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.peer
}

func (n *netFakeNode) cut() {
	n.mu.Lock()
	n.gone = true
	conns := slices.Clone(n.conns)
	n.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (n *netFakeNode) waitEvent(t *testing.T, event, id string) netStreamEvent {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		n.mu.Lock()
		for _, ev := range n.events {
			if ev.event == event && (id == "" || ev.id == id) {
				n.mu.Unlock()
				return ev
			}
		}
		sig := n.eventSig
		n.mu.Unlock()
		select {
		case <-sig:
		case <-timer.C:
			t.Fatalf("[%s] timed out waiting for %s (id=%q); events=%d", n.id, event, id, len(n.allEvents()))
			return netStreamEvent{}
		}
	}
}

func (n *netFakeNode) waitClose(t *testing.T, id string) netStreamEvent {
	t.Helper()
	return n.waitEvent(t, streams.EventClose, id)
}

func (n *netFakeNode) allEvents() []netStreamEvent {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.events)
}

func (n *netFakeNode) callDial(ctx context.Context, req nodeproto.NetDial) (nodeproto.NetDialReply, error) {
	var out nodeproto.NetDialReply
	err := n.currentPeer().Call(ctx, nodeproto.MethodNetDial, req, &out)
	return out, err
}

func (n *netFakeNode) callList(ctx context.Context) (nodeproto.NetList, error) {
	var out nodeproto.NetList
	err := n.currentPeer().Call(ctx, nodeproto.MethodNetList, nodeproto.NetListQuery{}, &out)
	return out, err
}

func (n *netFakeNode) callAudit(ctx context.Context, limit int) (nodeproto.NetAudit, error) {
	var out nodeproto.NetAudit
	err := n.currentPeer().Call(ctx, nodeproto.MethodNetAudit, nodeproto.NetAuditQuery{Limit: limit}, &out)
	return out, err
}

func rpcCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func rawMachineCfg(cfg MachineConfig) json.RawMessage {
	b, _ := json.Marshal(cfg)
	return b
}

// netTestHarness boots a Devices manager with an audit store and configurable fake nodes.
type netTestHarness struct {
	d     *Devices
	st    *netAuditMemStore
	logs  *benchLog
	nodes map[string]*netFakeNode
}

func newNetTestHarness(t *testing.T, cfgs []MachineConfig, nodes map[string]*netFakeNode) *netTestHarness {
	t.Helper()
	d, logs := loggedDevices(t)
	st := newNetAuditMemStore()
	d.opts.Store = st
	d.opts.DialNode = func(machine string) func(context.Context) (net.Conn, error) {
		if n := nodes[machine]; n != nil {
			return n.dial
		}
		return nil
	}
	raws := make([]json.RawMessage, 0, len(cfgs))
	for _, c := range cfgs {
		raws = append(raws, rawMachineCfg(c))
	}
	d.Configure(devicewire.Config{
		HubID:      "hub-test",
		HubName:    "test",
		HubVersion: "test",
		Machines:   raws,
	})
	for _, c := range cfgs {
		n := nodes[c.ID]
		if n == nil || n.gone {
			continue
		}
		m := d.cfgMachine(c.ID)
		eventually(t, 5*time.Second, c.ID+" connected and listed", func() bool {
			if d.machineByID(c.ID) != m {
				return true // absorbed into another entry sharing the same machine_uid
			}
			m.mu.Lock()
			ready := m.online && m.peer != nil && m.sessionsListed
			m.mu.Unlock()
			return ready
		})
	}
	return &netTestHarness{d: d, st: st, logs: logs, nodes: nodes}
}

// Verify feature announcement, legacy nodeHas default, and exposed-port lifecycle.
func TestNetFeatureAndExposedPorts(t *testing.T) {
	if nodeHas(proto.NodeInfo{Hostname: "legacy", Version: "old"}, nodeproto.NetTunnel) {
		t.Fatal("legacy node without protocol handshake must not report NetTunnel")
	}
	a := newNetFakeNode("a", 22)
	old := newNetFakeNode("old")
	old.capabilities = announcedWithoutNetTunnel()

	h := newNetTestHarness(t,
		[]MachineConfig{
			{ID: "a", Name: "Alpha", Kind: "ssh"},
			{ID: "old", Name: "Legacy", Kind: "ssh"},
		},
		map[string]*netFakeNode{"a": a, "old": old},
	)

	a.mu.Lock()
	feats := slices.Clone(a.managerFeats)
	aCalls := a.exposedCalls
	a.mu.Unlock()
	if !slices.Contains(feats, nodeproto.NetTunnel) {
		t.Fatalf("manager did not announce %s in node.info: %v", nodeproto.NetTunnel, feats)
	}
	if aCalls != 1 {
		t.Fatalf("expected 1 initial net.exposed call on capable node, got %d", aCalls)
	}
	old.mu.Lock()
	oldCalls := old.exposedCalls
	old.mu.Unlock()
	if oldCalls != 0 {
		t.Fatalf("manager called net.exposed %d times on node without NetTunnel", oldCalls)
	}

	// net.exposed event updates ports and is never forwarded to the hub.
	if err := a.currentPeer().Notify(nodeproto.MethodNetExposed, nodeproto.NetExposed{Ports: []int{8080, 22, 8080, 0, 70000}}); err != nil {
		t.Fatal(err)
	}
	mA := h.d.machineByID("a")
	eventually(t, 5*time.Second, "exposed ports updated", func() bool {
		_, _, ports, _ := mA.netTargetState()
		return slices.Equal(ports, []int{22, 8080})
	})
	if evs := h.d.host().eventsOf("a", nodeproto.MethodNetExposed); len(evs) != 0 {
		t.Fatalf("net.exposed leaked to hub: %v", evs)
	}

	// Disconnecting forgets exposed ports.
	a.cut()
	eventually(t, 5*time.Second, "a offline and exposed ports forgotten", func() bool {
		mA.mu.Lock()
		defer mA.mu.Unlock()
		return !mA.online && len(mA.netExposed) == 0
	})
}

// Verify every net.dial refusal leaves an audit row with the exact code and never forwards to the hub.
func TestNetDialRefusals(t *testing.T) {
	ctx := context.Background()

	t.Run("malformed requests", func(t *testing.T) {
		a := newNetFakeNode("a")
		b := newNetFakeNode("b", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
			map[string]*netFakeNode{"a": a, "b": b},
		)
		cases := []struct {
			name string
			req  nodeproto.NetDial
		}{
			{"missing prefix", nodeproto.NetDial{ID: "bad-1", Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"target prefix instead of initiator", nodeproto.NetDial{ID: "net-mabc-1", Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"empty id suffix", nodeproto.NetDial{ID: nodeproto.NetInitiatorPrefix, Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"empty target", nodeproto.NetDial{ID: "net-n1-1", Machine: "", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"port zero", nodeproto.NetDial{ID: "net-n1-2", Machine: "b", Port: 0, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"port too high", nodeproto.NetDial{ID: "net-n1-3", Machine: "b", Port: 65536, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}},
			{"bad via", nodeproto.NetDial{ID: "net-n1-4", Machine: "b", Port: 22, Via: "curl", StreamVersion: 1}},
			{"bad stream_version", nodeproto.NetDial{ID: "net-n1-5", Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 2}},
		}
		for i, tc := range cases {
			_, err := a.callDial(ctx, tc.req)
			if got := rpcCode(err); got != string(nodeproto.NetCodeBadRequest) {
				t.Fatalf("%s: got code %q (%v), want %s", tc.name, got, err, nodeproto.NetCodeBadRequest)
			}
			rows := h.st.all()
			if len(rows) != i+1 || rows[i].State != string(nodeproto.NetStateRefused) || rows[i].Code != string(nodeproto.NetCodeBadRequest) || rows[i].EndedAt == nil {
				t.Fatalf("%s: audit row %+v", tc.name, rows[i])
			}
		}
		// Unknown net.* method is refused locally and never forwarded to the hub.
		hubRequests := 0
		h.d.host().request = func(context.Context, devicewire.NodeCall) (json.RawMessage, error) {
			hubRequests++
			return nil, errors.New("should not reach hub")
		}
		err := a.currentPeer().Call(ctx, "net.unknown", map[string]any{}, nil)
		if rpcCode(err) != string(nodeproto.NetCodeBadRequest) || hubRequests != 0 {
			t.Fatalf("unknown net.*: err=%v hubRequests=%d", err, hubRequests)
		}
	})

	// A computer's trust label is no tunnel gate (#18462): a work computer opens tunnels and is reached like any other.
	t.Run("work initiator and work target are not refused", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		w := newNetFakeNode("w", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{
				{ID: "a", Name: "Alpha", Kind: "ssh"},
				{ID: "w", Name: "Workstation", Kind: "ssh", Trust: "work"},
			},
			map[string]*netFakeNode{"a": a, "w": w},
		)
		// Work initiator -> personal target.
		r1, err := w.callDial(ctx, nodeproto.NetDial{ID: "net-nw-1", Machine: "a", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
		if err != nil || r1.Tunnel == "" {
			t.Fatalf("work initiator: %+v %v", r1, err)
		}
		// Personal initiator -> work target.
		r2, err := a.callDial(ctx, nodeproto.NetDial{ID: "net-na-1", Machine: "w", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
		if err != nil || r2.Tunnel == "" {
			t.Fatalf("work target: %+v %v", r2, err)
		}
		for _, id := range []nodeproto.NetTunnelID{r1.Tunnel, r2.Tunnel} {
			eventually(t, 5*time.Second, "open audit row "+string(id), func() bool {
				r, ok := h.st.find(string(id))
				return ok && r.State == string(nodeproto.NetStateOpen) && r.Code == ""
			})
		}
	})

	t.Run("pending initiator, pending target, pending unknown", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22)
		p := newNetFakeNode("p", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{
				{ID: "a", Name: "Alpha", Kind: "ssh"},
				{ID: "b", Name: "Beta", Kind: "ssh"},
				{ID: "p", Name: "Pending", Kind: "ssh"},
			},
			map[string]*netFakeNode{"a": a, "b": b, "p": p},
		)
		cfg := h.d.config()
		cfg.Pending = []string{"p"}
		h.d.Configure(cfg)

		// Pending initiator.
		_, err := p.callDial(ctx, nodeproto.NetDial{ID: "net-np-1", Machine: "b", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodePending) {
			t.Fatalf("pending initiator: got %v", err)
		}
		// Pending target.
		_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-1", Machine: "p", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodePending) {
			t.Fatalf("pending target: got %v", err)
		}
		// Pending unknown.
		cfg.Pending = nil
		cfg.PendingUnknown = true
		h.d.Configure(cfg)
		_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-2", Machine: "b", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodePending) {
			t.Fatalf("pending unknown: got %v", err)
		}
		rows := h.st.all()
		if len(rows) != 3 {
			t.Fatalf("expected 3 audit rows, got %d", len(rows))
		}
		for i, r := range rows {
			if r.State != string(nodeproto.NetStateRefused) || r.Code != string(nodeproto.NetCodePending) {
				t.Fatalf("row %d: %+v", i, r)
			}
		}
	})

	t.Run("unknown, same computer (id and uid), offline, outdated, not exposed", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		aTwin := newNetFakeNode("a-twin", 22)
		aTwin.uid = a.uid // same machine UID (absorbed by fleetRegroup)
		aSameUID := newNetFakeNode("a-same-uid", 22)
		off := newNetFakeNode("off", 22)
		off.gone = true
		old := newNetFakeNode("old", 22)
		old.capabilities = announcedWithoutNetTunnel()
		b := newNetFakeNode("b", 22)
		upper := newNetFakeNode("UPPER1", 22)

		h := newNetTestHarness(t,
			[]MachineConfig{
				{ID: "a", Name: "Alpha", Kind: "ssh"},
				{ID: "a-twin", Name: "AlphaTwin", Kind: "ssh"},
				{ID: "a-same-uid", Name: "AlphaSameUID", Kind: "ssh"},
				{ID: "off", Name: "Offline", Kind: "ssh"},
				{ID: "old", Name: "Outdated", Kind: "ssh"},
				{ID: "b", Name: "Beta", Kind: "ssh"},
				{ID: "UPPER1", Name: "Upper", Kind: "ssh"},
			},
			map[string]*netFakeNode{"a": a, "a-twin": aTwin, "a-same-uid": aSameUID, "off": off, "old": old, "b": b, "UPPER1": upper},
		)
		// Also test two distinct ungrouped Machine instances sharing the same MachineUID.
		mSame := h.d.machineByID("a-same-uid")
		mSame.mu.Lock()
		mSame.uid = a.uid
		mSame.mu.Unlock()

		checks := []struct {
			name string
			req  nodeproto.NetDial
			code nodeproto.NetCode
		}{
			{"unknown computer", nodeproto.NetDial{ID: "net-na-1", Machine: "ghost", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeUnknownMachine},
			{"same computer by id", nodeproto.NetDial{ID: "net-na-2", Machine: "a", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeSameComputer},
			{"same computer by absorbed alias", nodeproto.NetDial{ID: "net-na-3", Machine: "a-twin", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeSameComputer},
			{"same computer by ungrouped uid", nodeproto.NetDial{ID: "net-na-3b", Machine: "a-same-uid", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeSameComputer},
			{"offline target", nodeproto.NetDial{ID: "net-na-4", Machine: "off", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeOffline},
			{"outdated target", nodeproto.NetDial{ID: "net-na-5", Machine: "old", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1}, nodeproto.NetCodeOutdated},
			{"port not exposed", nodeproto.NetDial{ID: "net-na-6", Machine: "b", Port: 8080, Via: nodeproto.NetViaForward, StreamVersion: 1}, nodeproto.NetCodeNotExposed},
			// The CLI lower-cases ids (#30064): an upper-case id is still found, and reaches the exposed-port check.
			{"upper-case id given in lower case", nodeproto.NetDial{ID: "net-na-7", Machine: "upper1", Port: 8080, Via: nodeproto.NetViaForward, StreamVersion: 1}, nodeproto.NetCodeNotExposed},
		}
		for i, c := range checks {
			_, err := a.callDial(ctx, c.req)
			if got := rpcCode(err); got != string(c.code) {
				t.Fatalf("%s: got code %q (%v), want %s", c.name, got, err, c.code)
			}
			rows := h.st.all()
			if len(rows) != i+1 || rows[i].State != string(nodeproto.NetStateRefused) || rows[i].Code != string(c.code) {
				t.Fatalf("%s: audit row %+v", c.name, rows[i])
			}
		}
	})

	t.Run("target accept refusals, timeout, and bad stream version", func(t *testing.T) {
		oldWait := netAcceptWait
		netAcceptWait = 120 * time.Millisecond
		t.Cleanup(func() { netAcceptWait = oldWait })

		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22, 8080, 9000, 9001)
		var modeMu sync.Mutex
		mode := "port_closed"
		var lastTargetStreamID nodeproto.NetStreamID
		b.acceptFn = func(ctx context.Context, _ *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error) {
			modeMu.Lock()
			m := mode
			lastTargetStreamID = req.ID
			modeMu.Unlock()
			switch m {
			case "port_closed":
				return nodeproto.NetAcceptReply{}, &rpc.Error{Code: string(nodeproto.NetCodePortClosed), Message: "Nothing is listening on 127.0.0.1:22."}
			case "not_exposed":
				return nodeproto.NetAcceptReply{}, &rpc.Error{Code: string(nodeproto.NetCodeNotExposed), Message: "Port 8080 is no longer exposed."}
			case "timeout":
				<-ctx.Done()
				return nodeproto.NetAcceptReply{}, ctx.Err()
			case "bad_version":
				return nodeproto.NetAcceptReply{StreamVersion: 0}, nil
			default:
				return nodeproto.NetAcceptReply{StreamVersion: 1}, nil
			}
		}
		h := newNetTestHarness(t,
			[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
			map[string]*netFakeNode{"a": a, "b": b},
		)

		// 1. net_port_closed passthrough.
		_, err := a.callDial(ctx, nodeproto.NetDial{ID: "net-na-1", Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodePortClosed) || !strings.Contains(err.Error(), "127.0.0.1:22") {
			t.Fatalf("port_closed: %v", err)
		}

		// 2. net_not_exposed passthrough from target re-check.
		modeMu.Lock()
		mode = "not_exposed"
		modeMu.Unlock()
		_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-2", Machine: "b", Port: 8080, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeNotExposed) {
			t.Fatalf("target not_exposed: %v", err)
		}

		// 3. Timeout -> net_failed and abort close sent to target.
		modeMu.Lock()
		mode = "timeout"
		modeMu.Unlock()
		_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-3", Machine: "b", Port: 9000, Via: nodeproto.NetViaSOCKS, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeFailed) {
			t.Fatalf("timeout: %v", err)
		}
		modeMu.Lock()
		timeoutID := string(lastTargetStreamID)
		modeMu.Unlock()
		if ev := b.waitClose(t, timeoutID); !ev.abort || ev.errMsg != string(nodeproto.NetCodeFailed) {
			t.Fatalf("timeout close to target: %+v", ev)
		}

		// 4. Reply without NetStreamVersion -> net_outdated and abort close sent to target.
		modeMu.Lock()
		mode = "bad_version"
		modeMu.Unlock()
		_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-4", Machine: "b", Port: 9001, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeOutdated) {
			t.Fatalf("bad_version: %v", err)
		}
		modeMu.Lock()
		badVerID := string(lastTargetStreamID)
		modeMu.Unlock()
		if ev := b.waitClose(t, badVerID); !ev.abort || ev.errMsg != string(nodeproto.NetCodeOutdated) {
			t.Fatalf("bad_version close to target: %+v", ev)
		}

		rows := h.st.all()
		wantCodes := []nodeproto.NetCode{
			nodeproto.NetCodePortClosed,
			nodeproto.NetCodeNotExposed,
			nodeproto.NetCodeFailed,
			nodeproto.NetCodeOutdated,
		}
		if len(rows) != len(wantCodes) {
			t.Fatalf("audit rows %d, want %d", len(rows), len(wantCodes))
		}
		for i, wc := range wantCodes {
			if rows[i].State != string(nodeproto.NetStateRefused) || rows[i].Code != string(wc) {
				t.Fatalf("row %d: got state=%s code=%s, want refused/%s", i, rows[i].State, rows[i].Code, wc)
			}
		}
	})

	t.Run("per-computer and total limits", func(t *testing.T) {
		// 10 machines (m0..m9) allow 5 independent pairs of 16 tunnels; 4 pairs reach 64 (NetMaxTunnels).
		var cfgs []MachineConfig
		nodes := map[string]*netFakeNode{}
		for i := range 10 {
			id := fmt.Sprintf("m%d", i)
			cfgs = append(cfgs, MachineConfig{ID: id, Name: id, Kind: "ssh"})
			nodes[id] = newNetFakeNode(id, 22)
		}
		h := newNetTestHarness(t, cfgs, nodes)

		// Fill m0 <-> m1 to NetMaxTunnelsPerComputer (16).
		for i := range nodeproto.NetMaxTunnelsPerComputer {
			_, err := nodes["m0"].callDial(ctx, nodeproto.NetDial{
				ID: nodeproto.NetStreamID(fmt.Sprintf("net-nm0-%d", i)), Machine: "m1", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1,
			})
			if err != nil {
				t.Fatalf("tunnel %d: %v", i, err)
			}
		}
		// 17th from m0 to m2 hits m0's per-computer limit.
		_, err := nodes["m0"].callDial(ctx, nodeproto.NetDial{ID: "net-nm0-over", Machine: "m2", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeLimit) {
			t.Fatalf("initiator per-computer limit: got %v", err)
		}
		// Dial from m2 to m1 hits m1's per-computer limit (target counts too).
		_, err = nodes["m2"].callDial(ctx, nodeproto.NetDial{ID: "net-nm2-over", Machine: "m1", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeLimit) {
			t.Fatalf("target per-computer limit: got %v", err)
		}

		// Fill 3 more pairs (m2<->m3, m4<->m5, m6<->m7) to reach NetMaxTunnels (64 total).
		pairs := [][2]string{{"m2", "m3"}, {"m4", "m5"}, {"m6", "m7"}}
		for _, pair := range pairs {
			for i := range nodeproto.NetMaxTunnelsPerComputer {
				_, err := nodes[pair[0]].callDial(ctx, nodeproto.NetDial{
					ID: nodeproto.NetStreamID(fmt.Sprintf("net-n%s-%d", pair[0], i)), Machine: nodeproto.NetMachineID(pair[1]), Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1,
				})
				if err != nil {
					t.Fatalf("pair %v tunnel %d: %v", pair, i, err)
				}
			}
		}
		// 65th on fresh pair m8 -> m9 hits manager total limit (64).
		_, err = nodes["m8"].callDial(ctx, nodeproto.NetDial{ID: "net-nm8-total", Machine: "m9", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if rpcCode(err) != string(nodeproto.NetCodeLimit) {
			t.Fatalf("manager total limit: got %v", err)
		}
		// Verify refusal rows recorded net_limit.
		limitRows := 0
		for _, r := range h.st.all() {
			if r.State == string(nodeproto.NetStateRefused) && r.Code == string(nodeproto.NetCodeLimit) {
				limitRows++
			}
		}
		if limitRows != 3 {
			t.Fatalf("expected 3 net_limit audit rows, got %d", limitRows)
		}
	})
}

// Verify bidirectional streaming, early banner before net.accept returns, half-close ordering, ID rewriting,
// byte counting into the ended audit row, and zero events forwarded to the hub.
func TestNetBridgeHalfCloseAndAudit(t *testing.T) {
	ctx := context.Background()
	a := newNetFakeNode("a", 22)
	b := newNetFakeNode("b", 22)

	var targetMu sync.Mutex
	var targetServerConn net.Conn
	var targetStreamID nodeproto.NetStreamID
	var acceptTunnelID nodeproto.NetTunnelID

	banner := []byte("SSH-2.0-TestBanner\r\n")
	clientReq := []byte("client-payload-before-half-close")
	serverAfterEOF := []byte("server-response-after-client-eof-0123456789")

	b.acceptFn = func(_ context.Context, p *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error) {
		if !strings.HasPrefix(string(req.ID), nodeproto.NetTargetPrefix) {
			return nodeproto.NetAcceptReply{}, fmt.Errorf("unexpected target stream id %q", req.ID)
		}
		// Use a real TCP loopback pair so CloseWrite works on both ends with streams.Mux.StartHalfClose.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nodeproto.NetAcceptReply{}, err
		}
		srvCh := make(chan net.Conn, 1)
		go func() {
			c, _ := ln.Accept()
			_ = ln.Close()
			srvCh <- c
		}()
		dialConn, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			return nodeproto.NetAcceptReply{}, err
		}
		srvConn := <-srvCh

		b.mu.Lock()
		mux := b.mux
		b.mu.Unlock()
		if err := mux.Open(string(req.ID)); err != nil {
			_ = dialConn.Close()
			_ = srvConn.Close()
			return nodeproto.NetAcceptReply{}, err
		}
		mux.StartHalfClose(string(req.ID), dialConn.(*net.TCPConn), true)

		// Write an early banner BEFORE answering net.accept and wait until the initiator actually receives it, proving
		// the manager registered the tunnel before calling net.accept.
		if _, err := srvConn.Write(banner); err != nil {
			return nodeproto.NetAcceptReply{}, err
		}
		a.waitEvent(t, streams.EventData, "")

		targetMu.Lock()
		targetServerConn = srvConn
		targetStreamID = req.ID
		acceptTunnelID = req.Tunnel
		targetMu.Unlock()
		return nodeproto.NetAcceptReply{StreamVersion: nodeproto.NetStreamVersion}, nil
	}

	h := newNetTestHarness(t,
		[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
		map[string]*netFakeNode{"a": a, "b": b},
	)

	// Attach real streams.Mux to both nodes.
	muxA := streams.New(func(ev string, params any) error { return a.currentPeer().Notify(ev, params) })
	muxB := streams.New(func(ev string, params any) error { return b.currentPeer().Notify(ev, params) })
	a.mu.Lock()
	a.mux = muxA
	a.mu.Unlock()
	b.mu.Lock()
	b.mux = muxB
	b.mu.Unlock()
	t.Cleanup(func() { muxA.CloseAll(); muxB.CloseAll() })

	// Initiator opens stream BEFORE calling net.dial (matching the contract).
	initID := nodeproto.NetStreamID(nodeproto.NetInitiatorPrefix + "tok-1")
	if err := muxA.Open(string(initID)); err != nil {
		t.Fatal(err)
	}

	// Local TCP pair for the initiator's client side.
	lnA, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	clientCh := make(chan net.Conn, 1)
	go func() {
		c, _ := lnA.Accept()
		_ = lnA.Close()
		clientCh <- c
	}()
	muxEndA, err := net.Dial("tcp", lnA.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	clientConn := (<-clientCh).(*net.TCPConn)
	t.Cleanup(func() { _ = clientConn.Close(); _ = muxEndA.Close() })

	reply, err := a.callDial(ctx, nodeproto.NetDial{
		ID:            initID,
		Machine:       "b",
		Port:          22,
		Via:           nodeproto.NetViaSSHProxy,
		StreamVersion: nodeproto.NetStreamVersion,
	})
	if err != nil {
		t.Fatalf("net.dial: %v", err)
	}
	if reply.StreamVersion != nodeproto.NetStreamVersion || reply.Tunnel == "" || reply.Tunnel != acceptTunnelID {
		t.Fatalf("unexpected NetDialReply: %+v (acceptTunnelID=%q)", reply, acceptTunnelID)
	}

	// Open audit row must already be in the store before net.dial answered.
	openRow, ok := h.st.find(string(reply.Tunnel))
	if !ok || openRow.State != string(nodeproto.NetStateOpen) || openRow.EndedAt != nil {
		t.Fatalf("open audit row: ok=%v %+v", ok, openRow)
	}

	// Start initiator's stream after NetDialReply.
	muxA.StartHalfClose(string(initID), muxEndA.(*net.TCPConn), false)

	// 1. Client receives the early SSH banner sent before net.accept returned.
	gotBanner := make([]byte, len(banner))
	if _, err := io.ReadFull(clientConn, gotBanner); err != nil {
		t.Fatalf("read banner: %v", err)
	}
	if !bytes.Equal(gotBanner, banner) {
		t.Fatalf("banner = %q, want %q", gotBanner, banner)
	}

	// 2. Client writes payload and half-closes (CloseWrite -> stream.eof).
	if _, err := clientConn.Write(clientReq); err != nil {
		t.Fatalf("client write: %v", err)
	}
	if err := clientConn.CloseWrite(); err != nil {
		t.Fatalf("client CloseWrite: %v", err)
	}

	// 3. Server reads all client bytes up to EOF, THEN writes response and closes.
	targetMu.Lock()
	srvConn := targetServerConn.(*net.TCPConn)
	tStreamID := string(targetStreamID)
	targetMu.Unlock()
	t.Cleanup(func() { _ = srvConn.Close() })

	gotClient, err := io.ReadAll(srvConn)
	if err != nil {
		t.Fatalf("server ReadAll: %v", err)
	}
	if !bytes.Equal(gotClient, clientReq) {
		t.Fatalf("server got %q, want %q", gotClient, clientReq)
	}
	if _, err := srvConn.Write(serverAfterEOF); err != nil {
		t.Fatalf("server write after EOF: %v", err)
	}
	if err := srvConn.CloseWrite(); err != nil {
		t.Fatalf("server CloseWrite: %v", err)
	}

	// 4. Client reads the rest of server's response through EOF.
	gotServer, err := io.ReadAll(clientConn)
	if err != nil {
		t.Fatalf("client ReadAll: %v", err)
	}
	if !bytes.Equal(gotServer, serverAfterEOF) {
		t.Fatalf("client got %q, want %q", gotServer, serverAfterEOF)
	}

	// 5. Audit row ends as done with exact byte counts; tunnel retired.
	wantOut := int64(len(clientReq))
	wantIn := int64(len(banner) + len(serverAfterEOF))
	eventually(t, 5*time.Second, "audit row done with byte counts", func() bool {
		r, ok := h.st.find(string(reply.Tunnel))
		return ok && r.State == string(nodeproto.NetStateDone) && r.EndedAt != nil && r.BytesOut == wantOut && r.BytesIn == wantIn
	})
	row, _ := h.st.find(string(reply.Tunnel))
	if row.Code != "" || row.Error != "" || row.FromMachine != "a" || row.ToMachine != "b" || row.Port != 22 || row.Via != string(nodeproto.NetViaSSHProxy) {
		t.Fatalf("unexpected finished row: %+v", row)
	}
	if live := h.d.net.snapshot(); len(live) != 0 {
		t.Fatalf("expected 0 live tunnels after close, got %d", len(live))
	}

	// 6. Verify ID rewriting and ordering on both sides (data -> eof -> close; acks relayed too).
	if ev := a.waitClose(t, string(initID)); ev.abort || ev.errMsg != "" {
		t.Fatalf("initiator close event: %+v", ev)
	}
	var aEvents, bEvents []string
	for _, ev := range a.allEvents() {
		if ev.id != string(initID) {
			t.Fatalf("initiator saw unrewritten stream id %q (want %q)", ev.id, initID)
		}
		if ev.event != streams.EventAck {
			aEvents = append(aEvents, ev.event)
		}
	}
	var bSawAck bool
	for _, ev := range b.allEvents() {
		if ev.id != tStreamID {
			t.Fatalf("target saw unrewritten stream id %q (want %q)", ev.id, tStreamID)
		}
		if ev.event == streams.EventAck {
			bSawAck = true
		} else {
			bEvents = append(bEvents, ev.event)
		}
	}
	if !bSawAck {
		t.Fatal("target never received stream.ack relayed from initiator")
	}
	// On initiator: last two non-ack events must be stream.eof then stream.close.
	if len(aEvents) < 3 || aEvents[len(aEvents)-2] != streams.EventEOF || aEvents[len(aEvents)-1] != streams.EventClose {
		t.Fatalf("initiator event order: %v", aEvents)
	}
	// On target: data before eof.
	if len(bEvents) < 2 || bEvents[len(bEvents)-1] != streams.EventEOF {
		t.Fatalf("target event order: %v", bEvents)
	}

	// 7. Nothing of the tunnel was forwarded to the hub.
	h.d.host().mu.Lock()
	hubEvents := slices.Clone(h.d.host().events)
	h.d.host().mu.Unlock()
	for _, ev := range hubEvents {
		if strings.HasPrefix(ev.Event, "stream.") || strings.HasPrefix(ev.Event, "net.") {
			t.Fatalf("tunnel event leaked to hub: %+v", ev)
		}
	}
}

// Verify abort/error stream.close ends the audit row as failed, and unknown net- ids behave per contract.
func TestNetBridgeAbortCloseAndUnknownStreamIDs(t *testing.T) {
	ctx := context.Background()
	a := newNetFakeNode("a", 22)
	b := newNetFakeNode("b", 22)
	var targetID nodeproto.NetStreamID
	b.acceptFn = func(_ context.Context, _ *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error) {
		targetID = req.ID
		return nodeproto.NetAcceptReply{StreamVersion: 1}, nil
	}
	h := newNetTestHarness(t,
		[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
		map[string]*netFakeNode{"a": a, "b": b},
	)

	initID := nodeproto.NetStreamID("net-na-err1")
	reply, err := a.callDial(ctx, nodeproto.NetDial{ID: initID, Machine: "b", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Send some data then an aborting stream.close with an error from initiator.
	_ = a.currentPeer().Notify(streams.EventData, map[string]any{"id": initID, "data": base64.StdEncoding.EncodeToString([]byte("hello"))})
	_ = a.currentPeer().Notify(streams.EventClose, map[string]any{"id": initID, "abort": true, "error": "connection reset"})

	ev := b.waitClose(t, string(targetID))
	if !ev.abort || ev.errMsg != "connection reset" {
		t.Fatalf("relayed abort close: %+v", ev)
	}
	eventually(t, 5*time.Second, "failed audit row", func() bool {
		r, ok := h.st.find(string(reply.Tunnel))
		return ok && r.State == string(nodeproto.NetStateFailed) && r.Code == string(nodeproto.NetCodeFailed) && r.Error == "connection reset" && r.BytesOut == 5
	})

	// Unknown net- ids: data and eof get stream.close {abort: true, error: "no such tunnel"} back; ack and close are dropped.
	_ = a.currentPeer().Notify(streams.EventData, map[string]any{"id": "net-n-ghost-data", "data": base64.StdEncoding.EncodeToString([]byte("x"))})
	if ev := a.waitClose(t, "net-n-ghost-data"); !ev.abort || ev.errMsg != "no such tunnel" {
		t.Fatalf("unknown data close: %+v", ev)
	}
	_ = a.currentPeer().Notify(streams.EventEOF, map[string]any{"id": "net-n-ghost-eof"})
	if ev := a.waitClose(t, "net-n-ghost-eof"); !ev.abort || ev.errMsg != "no such tunnel" {
		t.Fatalf("unknown eof close: %+v", ev)
	}
	before := len(a.allEvents())
	_ = a.currentPeer().Notify(streams.EventAck, map[string]any{"id": "net-n-ghost-ack", "n": 10})
	_ = a.currentPeer().Notify(streams.EventClose, map[string]any{"id": "net-n-ghost-close"})
	// Follow with a fence EOF for an unknown id: because events on a's read loop and bulkNotes are ordered, receiving
	// the fence close proves the preceding unknown ack and close were processed and dropped without reply.
	_ = a.currentPeer().Notify(streams.EventEOF, map[string]any{"id": "net-n-ghost-fence"})
	a.waitClose(t, "net-n-ghost-fence")
	if got := a.allEvents()[before:]; len(got) != 1 || got[0].id != "net-n-ghost-fence" {
		t.Fatalf("ack/close for unknown net- id produced unexpected events: %+v", got)
	}
	// None of these leaked to the hub.
	h.d.host().mu.Lock()
	hubEvents := slices.Clone(h.d.host().events)
	h.d.host().mu.Unlock()
	for _, e := range hubEvents {
		if strings.HasPrefix(e.Event, "stream.") {
			t.Fatalf("unknown net- stream event leaked to hub: %+v", e)
		}
	}
}

// Verify immediate cuts when target or initiator becomes pending, is removed, drops an exposed port, has its Persona
// Link credential revoked, or disconnects; and that a work end is no reason for a cut.
func TestNetLiveCuts(t *testing.T) {
	ctx := context.Background()

	openTunnel := func(t *testing.T, a, b *netFakeNode, initID nodeproto.NetStreamID, port int) (nodeproto.NetTunnelID, string) {
		t.Helper()
		var targetID string
		var mu sync.Mutex
		b.mu.Lock()
		b.acceptFn = func(_ context.Context, _ *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error) {
			mu.Lock()
			targetID = string(req.ID)
			mu.Unlock()
			return nodeproto.NetAcceptReply{StreamVersion: 1}, nil
		}
		b.mu.Unlock()
		reply, err := a.callDial(ctx, nodeproto.NetDial{ID: initID, Machine: nodeproto.NetMachineID(b.id), Port: port, Via: nodeproto.NetViaForward, StreamVersion: 1})
		if err != nil {
			t.Fatalf("openTunnel %s->%s:%d: %v", a.id, b.id, port, err)
		}
		mu.Lock()
		tid := targetID
		mu.Unlock()
		return reply.Tunnel, tid
	}

	// The tunnel layer does not look at a computer's trust label (#18462): a configuration handover, which rechecks
	// every live tunnel, leaves one to or from a work computer open. (Whether a change of an entry reconnects that
	// computer is the device manager's business and not asserted here.)
	t.Run("a work end is not cut by the recheck", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22)
		w := newNetFakeNode("w", 22)
		cfgs := []MachineConfig{
			{ID: "a", Name: "Alpha", Kind: "ssh"},
			{ID: "b", Name: "Beta", Kind: "ssh", Trust: "work"},
			{ID: "w", Name: "Workstation", Kind: "ssh", Trust: "work"},
		}
		h := newNetTestHarness(t, cfgs, map[string]*netFakeNode{"a": a, "b": b, "w": w})
		toWork, bStreamID := openTunnel(t, a, b, "net-na-w1", 22)
		fromWork, aStreamID := openTunnel(t, w, a, "net-nw-w2", 22)

		raw := make([]json.RawMessage, 0, len(cfgs))
		for _, c := range cfgs {
			raw = append(raw, rawMachineCfg(c))
		}
		h.d.Configure(devicewire.Config{HubID: "hub-test", HubName: "test", HubVersion: "test", Machines: raw})
		h.d.netRecheckConfig()

		// Bytes still go both ways through both tunnels after the recheck: a cut would have queued its close first.
		payload := base64.StdEncoding.EncodeToString([]byte("still open"))
		_ = a.currentPeer().Notify(streams.EventData, map[string]any{"id": "net-na-w1", "data": payload})
		b.waitEvent(t, streams.EventData, bStreamID)
		_ = w.currentPeer().Notify(streams.EventData, map[string]any{"id": "net-nw-w2", "data": payload})
		a.waitEvent(t, streams.EventData, aStreamID)
		for _, n := range []*netFakeNode{a, b, w} {
			for _, ev := range n.allEvents() {
				if ev.event == streams.EventClose {
					t.Fatalf("[%s] a tunnel was closed: %+v", n.id, ev)
				}
			}
		}
		for _, id := range []nodeproto.NetTunnelID{toWork, fromWork} {
			if r, ok := h.st.find(string(id)); !ok || r.State != string(nodeproto.NetStateOpen) {
				t.Fatalf("audit row %s: %+v %v (want open)", id, r, ok)
			}
		}
	})

	t.Run("target becomes pending and computer removed", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22)
		c := newNetFakeNode("c", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{
				{ID: "a", Name: "Alpha", Kind: "ssh"},
				{ID: "b", Name: "Beta", Kind: "ssh"},
				{ID: "c", Name: "Gamma", Kind: "ssh"},
			},
			map[string]*netFakeNode{"a": a, "b": b, "c": c},
		)
		tunB, bStreamID := openTunnel(t, a, b, "net-na-p1", 22)
		tunC, cStreamID := openTunnel(t, a, c, "net-na-r1", 22)

		// Mark b pending, remove c.
		h.d.Configure(devicewire.Config{
			HubID: "hub-test", HubName: "test", HubVersion: "test",
			Pending: []string{"b"},
			Machines: []json.RawMessage{
				rawMachineCfg(MachineConfig{ID: "a", Name: "Alpha", Kind: "ssh"}),
				rawMachineCfg(MachineConfig{ID: "b", Name: "Beta", Kind: "ssh"}),
			},
		})

		if ev := a.waitClose(t, "net-na-p1"); !ev.abort || ev.errMsg != string(nodeproto.NetCodePending) {
			t.Fatalf("pending initiator close: %+v", ev)
		}
		if ev := b.waitClose(t, bStreamID); !ev.abort || ev.errMsg != string(nodeproto.NetCodePending) {
			t.Fatalf("pending target close: %+v", ev)
		}
		if ev := a.waitClose(t, "net-na-r1"); !ev.abort || ev.errMsg != string(nodeproto.NetCutRemoved) {
			t.Fatalf("removed initiator close: %+v", ev)
		}
		if ev := c.waitClose(t, cStreamID); !ev.abort || ev.errMsg != string(nodeproto.NetCutRemoved) {
			t.Fatalf("removed target close: %+v", ev)
		}
		eventually(t, 5*time.Second, "pending and removed audit rows", func() bool {
			rb, ok1 := h.st.find(string(tunB))
			rc, ok2 := h.st.find(string(tunC))
			return ok1 && rb.State == string(nodeproto.NetStateCut) && rb.Code == string(nodeproto.NetCodePending) &&
				ok2 && rc.State == string(nodeproto.NetStateCut) && rc.Code == string(nodeproto.NetCutRemoved)
		})
	})

	t.Run("target drops exposed port", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22, 8080)
		h := newNetTestHarness(t,
			[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
			map[string]*netFakeNode{"a": a, "b": b},
		)
		tun22, _ := openTunnel(t, a, b, "net-na-keep", 22)
		tun8080, bStream8080 := openTunnel(t, a, b, "net-na-drop", 8080)

		// Target drops port 8080, keeping 22.
		if err := b.currentPeer().Notify(nodeproto.MethodNetExposed, nodeproto.NetExposed{Ports: []int{22}}); err != nil {
			t.Fatal(err)
		}
		if ev := a.waitClose(t, "net-na-drop"); !ev.abort || ev.errMsg != string(nodeproto.NetCodeNotExposed) {
			t.Fatalf("unexposed initiator close: %+v", ev)
		}
		if ev := b.waitClose(t, bStream8080); !ev.abort || ev.errMsg != string(nodeproto.NetCodeNotExposed) {
			t.Fatalf("unexposed target close: %+v", ev)
		}
		eventually(t, 5*time.Second, "8080 cut and 22 still open", func() bool {
			r8080, ok1 := h.st.find(string(tun8080))
			r22, ok2 := h.st.find(string(tun22))
			return ok1 && r8080.State == string(nodeproto.NetStateCut) && r8080.Code == string(nodeproto.NetCodeNotExposed) &&
				ok2 && r22.State == string(nodeproto.NetStateOpen)
		})
	})

	t.Run("link credential revoked", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		lap := newNetFakeNode("lap", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{
				{ID: "a", Name: "Alpha", Kind: "ssh"},
				{ID: "lap", Name: "Laptop", Kind: kindLink},
			},
			map[string]*netFakeNode{"a": a, "lap": lap},
		)
		// Attach a live Persona Link with tokenID "token-1" to lap.
		_, l := dialTestLink(t, h.d, "lap")
		if l.tokenID != "token-1" {
			t.Fatalf("unexpected test link tokenID %q", l.tokenID)
		}

		tunID, lapStreamID := openTunnel(t, a, lap, "net-na-rev1", 22)

		// Revoking an unrelated credential leaves the tunnel intact.
		otherRev, _ := json.Marshal(bus.DeviceCredential{ID: "token-other"})
		if !h.d.Event(bus.EventCredentialRevoked, otherRev) {
			t.Fatal("EventCredentialRevoked not handled")
		}
		if live := h.d.net.snapshot(); len(live) != 1 {
			t.Fatalf("unrelated revocation cut tunnel: %d live", len(live))
		}

		// Revoking token-1 cuts the tunnel at once on both ends.
		rev, _ := json.Marshal(bus.DeviceCredential{ID: "token-1"})
		h.d.Event(bus.EventCredentialRevoked, rev)
		if ev := a.waitClose(t, "net-na-rev1"); !ev.abort || ev.errMsg != string(nodeproto.NetCutCredentialRevoked) {
			t.Fatalf("revoked initiator close: %+v", ev)
		}
		if ev := lap.waitClose(t, lapStreamID); !ev.abort || ev.errMsg != string(nodeproto.NetCutCredentialRevoked) {
			t.Fatalf("revoked target close: %+v", ev)
		}
		eventually(t, 5*time.Second, "audit row cut/net_credential_revoked", func() bool {
			r, ok := h.st.find(string(tunID))
			return ok && r.State == string(nodeproto.NetStateCut) && r.Code == string(nodeproto.NetCutCredentialRevoked)
		})
	})

	t.Run("target disconnects", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
			map[string]*netFakeNode{"a": a, "b": b},
		)
		tunID, _ := openTunnel(t, a, b, "net-na-off1", 22)

		b.cut()
		if ev := a.waitClose(t, "net-na-off1"); !ev.abort || ev.errMsg != string(nodeproto.NetCodeOffline) {
			t.Fatalf("offline initiator close: %+v", ev)
		}
		eventually(t, 5*time.Second, "audit row cut/net_offline", func() bool {
			r, ok := h.st.find(string(tunID))
			return ok && r.State == string(nodeproto.NetStateCut) && r.Code == string(nodeproto.NetCodeOffline)
		})
	})

	t.Run("pending unknown cuts live tunnel", func(t *testing.T) {
		a := newNetFakeNode("a", 22)
		b := newNetFakeNode("b", 22)
		h := newNetTestHarness(t,
			[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
			map[string]*netFakeNode{"a": a, "b": b},
		)
		tunID, bStreamID := openTunnel(t, a, b, "net-na-pu1", 22)

		cfg := h.d.config()
		cfg.PendingUnknown = true
		h.d.Configure(cfg)

		if ev := a.waitClose(t, "net-na-pu1"); !ev.abort || ev.errMsg != string(nodeproto.NetCodePending) {
			t.Fatalf("initiator close: %+v", ev)
		}
		if ev := b.waitClose(t, bStreamID); !ev.abort || ev.errMsg != string(nodeproto.NetCodePending) {
			t.Fatalf("target close: %+v", ev)
		}
		eventually(t, 5*time.Second, "audit row cut/net_pending", func() bool {
			r, ok := h.st.find(string(tunID))
			return ok && r.State == string(nodeproto.NetStateCut) && r.Code == string(nodeproto.NetCodePending)
		})
	})
}

// Verify net.list filters work, pending, self/same-UID, shows online/offline and exposed ports, and sorts by id.
func TestNetList(t *testing.T) {
	ctx := context.Background()
	a := newNetFakeNode("a", 22)
	b := newNetFakeNode("b", 8080, 22)
	c := newNetFakeNode("c", 9000)
	c.gone = true // offline
	w := newNetFakeNode("w", 22)
	p := newNetFakeNode("p", 22)
	aTwin := newNetFakeNode("a-twin", 22)
	aTwin.uid = a.uid

	h := newNetTestHarness(t,
		[]MachineConfig{
			{ID: "a", Name: "Alpha", Kind: "ssh"},
			{ID: "c", Name: "Gamma", Kind: "ssh"},
			{ID: "b", Name: "Beta", Kind: "ssh"},
			{ID: "w", Name: "Workstation", Kind: "ssh", Trust: "work"},
			{ID: "p", Name: "Pending", Kind: "ssh"},
			{ID: "a-twin", Name: "AlphaTwin", Kind: "ssh"},
		},
		map[string]*netFakeNode{"a": a, "b": b, "c": c, "w": w, "p": p, "a-twin": aTwin},
	)
	cfg := h.d.config()
	cfg.Pending = []string{"p"}
	h.d.Configure(cfg)

	list, err := a.callList(ctx)
	if err != nil {
		t.Fatalf("net.list: %v", err)
	}
	if list.Self != "a" {
		t.Fatalf("self = %q, want a", list.Self)
	}
	if len(list.Computers) != 3 || list.Computers[0].ID != "b" || list.Computers[1].ID != "c" || list.Computers[2].ID != "w" {
		t.Fatalf("computers = %+v, want [b, c, w] sorted by id (a work computer is listed)", list.Computers)
	}
	if !list.Computers[0].Online || !slices.Equal(list.Computers[0].Ports, []int{22, 8080}) || list.Computers[0].Name != "Beta" {
		t.Fatalf("b = %+v", list.Computers[0])
	}
	if list.Computers[1].Online || list.Computers[1].Ports == nil || len(list.Computers[1].Ports) != 0 {
		t.Fatalf("c = %+v (want offline with empty non-nil ports)", list.Computers[1])
	}

	// A work computer lists its peers like any other; a pending one is refused.
	if wl, err := w.callList(ctx); err != nil || wl.Self != "w" || len(wl.Computers) != 3 {
		t.Fatalf("work net.list: %+v %v", wl, err)
	}
	if _, err := p.callList(ctx); rpcCode(err) != string(nodeproto.NetCodePending) {
		t.Fatalf("pending net.list: %v", err)
	}
	cfg.Pending = nil
	cfg.PendingUnknown = true
	h.d.Configure(cfg)
	if _, err := a.callList(ctx); rpcCode(err) != string(nodeproto.NetCodePending) {
		t.Fatalf("pending unknown net.list: %v", err)
	}
}

// Verify net.audit RPC, GET /api/v1/net/audit HTTP route (with role check), and startup close of open rows.
func TestNetAuditRPCAndHTTPAndStartupClose(t *testing.T) {
	ctx := context.Background()
	a := newNetFakeNode("a", 22)
	b := newNetFakeNode("b", 22)
	c := newNetFakeNode("c", 22)
	h := newNetTestHarness(t,
		[]MachineConfig{
			{ID: "a", Name: "Alpha", Kind: "ssh"},
			{ID: "b", Name: "Beta", Kind: "ssh"},
			{ID: "c", Name: "Gamma", Kind: "ssh"},
		},
		map[string]*netFakeNode{"a": a, "b": b, "c": c},
	)

	// Generate rows: a->b refused (not exposed), a->b accepted & closed, b->c accepted & open.
	_, _ = a.callDial(ctx, nodeproto.NetDial{ID: "net-na-1", Machine: "b", Port: 8080, Via: nodeproto.NetViaForward, StreamVersion: 1})
	replyAB, err := a.callDial(ctx, nodeproto.NetDial{ID: "net-na-2", Machine: "b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	_ = a.currentPeer().Notify(streams.EventClose, map[string]any{"id": "net-na-2"})
	eventually(t, 5*time.Second, "a->b done", func() bool {
		r, ok := h.st.find(string(replyAB.Tunnel))
		return ok && r.State == string(nodeproto.NetStateDone)
	})
	replyBC, err := b.callDial(ctx, nodeproto.NetDial{ID: "net-nb-1", Machine: "c", Port: 22, Via: nodeproto.NetViaSOCKS, StreamVersion: 1})
	if err != nil {
		t.Fatal(err)
	}

	// net.audit on a returns only a's 2 rows (newest first), with RFC 3339 UTC times.
	auditA, err := a.callAudit(ctx, 10)
	if err != nil {
		t.Fatalf("net.audit on a: %v", err)
	}
	if len(auditA.Rows) != 2 {
		t.Fatalf("a audit rows = %+v, want 2", auditA.Rows)
	}
	if auditA.Rows[0].ID != replyAB.Tunnel || auditA.Rows[0].State != nodeproto.NetStateDone || auditA.Rows[0].Failure != nil {
		t.Fatalf("a newest row = %+v", auditA.Rows[0])
	}
	if _, err := time.Parse(time.RFC3339, auditA.Rows[0].StartedAt); err != nil || !strings.HasSuffix(auditA.Rows[0].StartedAt, "Z") {
		t.Fatalf("started_at not RFC 3339 UTC: %q", auditA.Rows[0].StartedAt)
	}
	if auditA.Rows[1].State != nodeproto.NetStateRefused || auditA.Rows[1].Failure == nil || auditA.Rows[1].Failure.Code != nodeproto.NetCodeNotExposed {
		t.Fatalf("a refused row = %+v", auditA.Rows[1])
	}

	// net.audit on c returns only b->c (open row, no ended_at, no failure).
	auditC, err := c.callAudit(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(auditC.Rows) != 1 || auditC.Rows[0].ID != replyBC.Tunnel || auditC.Rows[0].State != nodeproto.NetStateOpen || auditC.Rows[0].EndedAt != "" || auditC.Rows[0].Failure != nil {
		t.Fatalf("c audit = %+v", auditC.Rows)
	}

	// GET /api/v1/net/audit for full devices returns all 3 rows, and respects ?machine= and ?limit=.
	mux := h.d.Handler(http.NotFoundHandler())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/net/audit?limit=10", nil))
	var gotAll nodeproto.NetAudit
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &gotAll) != nil || len(gotAll.Rows) != 3 {
		t.Fatalf("GET /api/v1/net/audit: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/net/audit?machine=c&limit=1", nil))
	var gotC nodeproto.NetAudit
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &gotC) != nil || len(gotC.Rows) != 1 || gotC.Rows[0].ID != replyBC.Tunnel {
		t.Fatalf("GET /api/v1/net/audit?machine=c: %d %s", rec.Code, rec.Body)
	}

	// Non-full roles get 403 Forbidden.
	for _, role := range []string{"answer", "link", "peer"} {
		req := httptest.NewRequest("GET", "/api/v1/net/audit", nil)
		req.Header.Set(assistantwire.RoleHeader, role)
		rec = httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("role %q got %d, want 403", role, rec.Code)
		}
	}

	// Startup cleanup (Devices.Run) closes pre-existing open rows with NetCutManagerRestart and logs how many.
	restartLogs := &benchLog{}
	d2 := New(Options{
		Hub:   &fakeHost{},
		Store: h.st,
		Logf:  func(format string, args ...any) { restartLogs.add(fmt.Sprintf(format, args...)) },
	})
	runCtx, cancelRun := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- d2.Run(runCtx) }()
	eventually(t, 5*time.Second, "startup closes open audit rows", func() bool {
		r, ok := h.st.find(string(replyBC.Tunnel))
		return ok && r.State == string(nodeproto.NetStateCut) && r.Code == string(nodeproto.NetCutManagerRestart) && r.EndedAt != nil
	})
	cancelRun()
	<-runDone
	if restartLogs.count("closed 1 open tunnel") == 0 {
		t.Fatalf("expected startup log of closed open rows, got: %v", restartLogs.since(0))
	}
}

func TestBase64JSONByteLen(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 4, 5, 6, 7, 15, 16, 17, 1023, 32768} {
		raw, _ := json.Marshal(bytes.Repeat([]byte("a"), n))
		if got := base64JSONByteLen(raw); got != int64(n) {
			t.Fatalf("len %d (%s): got %d", n, string(raw), got)
		}
		// Unpadded form as well.
		unpadded := `"` + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte("a"), n)) + `"`
		if got := base64JSONByteLen(json.RawMessage(unpadded)); got != int64(n) {
			t.Fatalf("unpadded len %d (%s): got %d", n, unpadded, got)
		}
	}
	for _, bad := range []string{"null", "123", `""`, `"a"`} {
		if got := base64JSONByteLen(json.RawMessage(bad)); got != 0 {
			t.Fatalf("bad %s: got %d, want 0", bad, got)
		}
	}
}

// End-to-end check of net audit writes and queries against real Postgres when PERSONA_TEST_DATABASE_URL is configured.
func TestNetAuditPostgresIntegration(t *testing.T) {
	url := strings.TrimSpace(os.Getenv(dbtest.Env))
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	store, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(store.Close)

	a := newNetFakeNode("pg-a", 22)
	b := newNetFakeNode("pg-b", 22)
	d := New(Options{
		Hub:   &fakeHost{},
		Store: store,
		DialNode: func(machine string) func(context.Context) (net.Conn, error) {
			switch machine {
			case "pg-a":
				return a.dial
			case "pg-b":
				return b.dial
			}
			return nil
		},
	})
	dctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	d.mu.Lock()
	d.ctx, d.got = dctx, true
	d.cfg = devicewire.Config{HubID: "hub-pg", HubName: "pg", HubVersion: "test"}
	d.mu.Unlock()
	close(d.gotCh)
	d.readyOnce.Do(func() { close(d.ready) })

	d.Configure(devicewire.Config{
		HubID: "hub-pg", HubName: "pg", HubVersion: "test",
		Machines: []json.RawMessage{
			rawMachineCfg(MachineConfig{ID: "pg-a", Name: "PGA", Kind: "ssh"}),
			rawMachineCfg(MachineConfig{ID: "pg-b", Name: "PGB", Kind: "ssh"}),
		},
	})
	for _, id := range []string{"pg-a", "pg-b"} {
		m := d.cfgMachine(id)
		eventually(t, 5*time.Second, id+" connected", func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.online && m.peer != nil && m.sessionsListed
		})
	}

	// Malformed request (out-of-range port and bad via) must still satisfy SQL CHECK constraints.
	_, err = a.callDial(ctx, nodeproto.NetDial{ID: "net-npg-bad", Machine: "", Port: 99999, Via: "bad", StreamVersion: 0})
	if rpcCode(err) != string(nodeproto.NetCodeBadRequest) {
		t.Fatalf("bad request: %v", err)
	}

	// Accepted tunnel -> data -> clean close.
	reply, err := a.callDial(ctx, nodeproto.NetDial{ID: "net-npg-ok", Machine: "pg-b", Port: 22, Via: nodeproto.NetViaSSHProxy, StreamVersion: 1})
	if err != nil {
		t.Fatalf("pg dial: %v", err)
	}
	_ = a.currentPeer().Notify(streams.EventData, map[string]any{"id": "net-npg-ok", "data": base64.StdEncoding.EncodeToString([]byte("ping"))})
	_ = a.currentPeer().Notify(streams.EventClose, map[string]any{"id": "net-npg-ok"})

	eventually(t, 5*time.Second, "pg audit done", func() bool {
		aud, err := a.callAudit(ctx, 10)
		if err != nil {
			return false
		}
		for _, r := range aud.Rows {
			if r.ID == reply.Tunnel && r.State == nodeproto.NetStateDone && r.BytesOut == 4 {
				return true
			}
		}
		return false
	})

	// Second open tunnel closed by startup CloseOpenNetTunnelAudits.
	reply2, err := a.callDial(ctx, nodeproto.NetDial{ID: "net-npg-open", Machine: "pg-b", Port: 22, Via: nodeproto.NetViaForward, StreamVersion: 1})
	if err != nil {
		t.Fatalf("pg dial 2: %v", err)
	}
	d.closeOpenNetTunnels(ctx)
	aud, err := d.readNetAudit(ctx, "pg-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	foundCut := false
	for _, r := range aud.Rows {
		if r.ID == reply2.Tunnel && r.State == nodeproto.NetStateCut && r.Failure != nil && r.Failure.Code == nodeproto.NetCutManagerRestart {
			foundCut = true
		}
	}
	if !foundCut {
		t.Fatalf("startup cut row not found in Postgres audit: %+v", aud.Rows)
	}
}

// Verify hub-relayed Devices.Call / Devices.CallNode and Devices.Notify cannot invoke net.* methods on nodes, cannot
// inject or close net-* tunnel streams, and leave hub port streams ("p...") and live tunnels unaffected.
func TestNetHubRelaysCannotBypassBridge(t *testing.T) {
	ctx := context.Background()
	a := newNetFakeNode("a", 22)
	b := newNetFakeNode("b", 22)

	var targetIDMu sync.Mutex
	var targetStreamID nodeproto.NetStreamID
	b.acceptFn = func(_ context.Context, _ *rpc.Peer, req nodeproto.NetAccept) (nodeproto.NetAcceptReply, error) {
		targetIDMu.Lock()
		targetStreamID = req.ID
		targetIDMu.Unlock()
		return nodeproto.NetAcceptReply{StreamVersion: nodeproto.NetStreamVersion}, nil
	}

	h := newNetTestHarness(t,
		[]MachineConfig{{ID: "a", Name: "Alpha", Kind: "ssh"}, {ID: "b", Name: "Beta", Kind: "ssh"}},
		map[string]*netFakeNode{"a": a, "b": b},
	)

	// 1. Devices.Call and Devices.CallNode refuse every net.* method with "forbidden" before machine lookup, and
	// nothing reaches the fake node.
	b.mu.Lock()
	exposedBefore, acceptBefore := b.exposedCalls, b.acceptCalls
	b.mu.Unlock()
	for _, tc := range []struct {
		machine string
		method  string
		params  string
	}{
		{"b", nodeproto.MethodNetAccept, `{"id":"net-mforged-1","port":22,"from":"a","tunnel":"t1","stream_version":1}`},
		{"b", nodeproto.MethodNetExposed, `{}`},
		{"b", nodeproto.MethodNetDial, `{"id":"net-nforged-1","machine":"a","port":22,"via":"forward","stream_version":1}`},
		{"no-such-machine", nodeproto.MethodNetAccept, `{"id":"net-mforged-2","port":22}`},
		{"no-such-machine", nodeproto.MethodNetExposed, `{}`},
	} {
		if _, err := h.d.Call(ctx, devicewire.NodeCall{MachineID: tc.machine, Method: tc.method, Params: json.RawMessage(tc.params)}); rpcCode(err) != "forbidden" {
			t.Fatalf("Devices.Call(%s, %s): got err %v (code %q), want forbidden", tc.machine, tc.method, err, rpcCode(err))
		}
		if _, err := h.d.CallNode(ctx, tc.machine, tc.method, json.RawMessage(tc.params)); rpcCode(err) != "forbidden" {
			t.Fatalf("Devices.CallNode(%s, %s): got err %v (code %q), want forbidden", tc.machine, tc.method, err, rpcCode(err))
		}
	}
	b.mu.Lock()
	exposedAfter, acceptAfter := b.exposedCalls, b.acceptCalls
	b.mu.Unlock()
	if exposedAfter != exposedBefore || acceptAfter != acceptBefore {
		t.Fatalf("hub net.* calls reached fake node: exposed %d->%d accept %d->%d", exposedBefore, exposedAfter, acceptBefore, acceptAfter)
	}
	if len(h.st.all()) != 0 {
		t.Fatalf("blocked hub calls wrote unexpected audit rows: %+v", h.st.all())
	}

	// 2. Open a real tunnel a -> b:22, then fire forged hub Devices.Notify events targeting both ends' live stream IDs
	// and a forged net.exposed event.
	initID := nodeproto.NetStreamID("net-na-intact1")
	reply, err := a.callDial(ctx, nodeproto.NetDial{
		ID:            initID,
		Machine:       "b",
		Port:          22,
		Via:           nodeproto.NetViaForward,
		StreamVersion: nodeproto.NetStreamVersion,
	})
	if err != nil {
		t.Fatalf("net.dial: %v", err)
	}
	targetIDMu.Lock()
	tID := targetStreamID
	targetIDMu.Unlock()

	injectedB64 := base64.StdEncoding.EncodeToString([]byte("secret-payload-do-not-log"))
	forged := []devicewire.NodeEvent{
		{MachineID: "b", Event: streams.EventData, Params: json.RawMessage(fmt.Sprintf(`{"id":%q,"data":%q}`, tID, injectedB64))},
		{MachineID: "b", Event: streams.EventEOF, Params: json.RawMessage(fmt.Sprintf(`{"id":%q}`, tID))},
		{MachineID: "b", Event: streams.EventAck, Params: json.RawMessage(fmt.Sprintf(`{"id":%q,"n":16}`, tID))},
		{MachineID: "b", Event: streams.EventClose, Params: json.RawMessage(fmt.Sprintf(`{"id":%q,"abort":true,"error":"secret-payload-do-not-log"}`, tID))},
		{MachineID: "b", Event: streams.EventClose, Params: json.RawMessage(fmt.Sprintf(`{"ID":%q,"abort":true}`, tID))},
		{MachineID: "b", Event: nodeproto.MethodNetExposed, Params: json.RawMessage(`{"ports":[]}`)},
		{MachineID: "a", Event: streams.EventData, Params: json.RawMessage(fmt.Sprintf(`{"id":%q,"data":%q}`, initID, injectedB64))},
		{MachineID: "a", Event: streams.EventClose, Params: json.RawMessage(fmt.Sprintf(`{"id":%q,"abort":true}`, initID))},
	}
	logMark := len(h.logs.since(0))
	for _, ev := range forged {
		h.d.Notify(ev)
	}

	// Verify each dropped notify was logged without params.
	newLogs := h.logs.since(logMark)
	if len(newLogs) < len(forged) {
		t.Fatalf("expected at least %d drop log lines, got %d: %v", len(forged), len(newLogs), newLogs)
	}
	for _, line := range newLogs {
		if strings.Contains(line, "secret-payload-do-not-log") || strings.Contains(line, injectedB64) || strings.Contains(line, string(tID)) {
			t.Fatalf("drop log leaked params: %q", line)
		}
	}

	// 3. Legitimate hub port streams ("p...") still pass through Devices.Notify and serve as FIFO fences proving none
	// of the forged net-* / net.* events entered either node's queue.
	hubPayload := []byte("hub-port-bytes")
	hubData := json.RawMessage(fmt.Sprintf(`{"id":"p-hub-1","data":%q}`, base64.StdEncoding.EncodeToString(hubPayload)))
	h.d.Notify(devicewire.NodeEvent{MachineID: "b", Event: streams.EventData, Params: hubData})
	h.d.Notify(devicewire.NodeEvent{MachineID: "b", Event: streams.EventClose, Params: json.RawMessage(`{"id":"p-hub-1"}`)})
	h.d.Notify(devicewire.NodeEvent{MachineID: "a", Event: streams.EventData, Params: hubData})

	evB := b.waitEvent(t, streams.EventData, "p-hub-1")
	if !bytes.Equal(evB.data, hubPayload) {
		t.Fatalf("hub stream on b got %q, want %q", evB.data, hubPayload)
	}
	b.waitClose(t, "p-hub-1")
	evA := a.waitEvent(t, streams.EventData, "p-hub-1")
	if !bytes.Equal(evA.data, hubPayload) {
		t.Fatalf("hub stream on a got %q, want %q", evA.data, hubPayload)
	}

	for _, ev := range b.allEvents() {
		if strings.HasPrefix(ev.id, nodeproto.NetStreamPrefix) {
			t.Fatalf("forged net-* stream event reached b: %+v", ev)
		}
	}
	for _, ev := range a.allEvents() {
		if strings.HasPrefix(ev.id, nodeproto.NetStreamPrefix) {
			t.Fatalf("forged net-* stream event reached a: %+v", ev)
		}
	}
	b.mu.Lock()
	bNetEvents := slices.Clone(b.netEvents)
	b.mu.Unlock()
	if len(bNetEvents) != 0 {
		t.Fatalf("forged net.* event reached b: %v", bNetEvents)
	}

	// 4. The live tunnel is still intact: real initiator traffic flows cleanly to b and ends done with exact bytes.
	if live := h.d.net.snapshot(); len(live) != 1 || live[0].id != reply.Tunnel {
		t.Fatalf("live tunnel did not survive forged hub notifies: %+v", live)
	}
	realPayload := []byte("still-alive")
	if err := a.currentPeer().Notify(streams.EventData, map[string]any{"id": initID, "data": base64.StdEncoding.EncodeToString(realPayload)}); err != nil {
		t.Fatal(err)
	}
	gotData := b.waitEvent(t, streams.EventData, string(tID))
	if !bytes.Equal(gotData.data, realPayload) {
		t.Fatalf("live tunnel delivered %q, want %q", gotData.data, realPayload)
	}
	if err := a.currentPeer().Notify(streams.EventClose, map[string]any{"id": initID}); err != nil {
		t.Fatal(err)
	}
	if cl := b.waitClose(t, string(tID)); cl.abort || cl.errMsg != "" {
		t.Fatalf("clean close after forged notifies: %+v", cl)
	}
	eventually(t, 5*time.Second, "live tunnel audit row done", func() bool {
		r, ok := h.st.find(string(reply.Tunnel))
		return ok && r.State == string(nodeproto.NetStateDone) && r.BytesOut == int64(len(realPayload)) && r.BytesIn == 0
	})
}

// announcedWithoutNetTunnel is what this build's node announces, less net_tunnel_v1: an older node's capabilities,
// whether or not this build's node already announces tunnels.
func announcedWithoutNetTunnel() []string {
	return slices.DeleteFunc(slices.Clone(nodeproto.Announced), func(c string) bool { return c == nodeproto.NetTunnel })
}
