package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/histguard"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// rotatingLogicalStore wraps memHistoryLogicalStore with Postgres ObserveConversationSource rotation semantics:
// when a non-abandoned segment's SourceHistory changes from a non-empty value, LogicalConversation.History rotates.
type rotatingLogicalStore struct {
	*memHistoryLogicalStore
	rotations atomic.Int64
}

func (s *rotatingLogicalStore) ObserveConversationSource(_ context.Context, machine, session, history string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.convs {
		for i := range c.Segments {
			seg := &c.Segments[i]
			if seg.MachineID == machine && seg.SessionID == session {
				if seg.SourceHistory == history {
					return nil
				}
				if seg.SourceHistory != "" && seg.State != "abandoned" && seg.State != "prepared" {
					n := s.rotations.Add(1)
					c.Revision++
					c.History = fmt.Sprintf("logical:rot-%d-%s", n, history)
				}
				seg.SourceHistory = history
				return nil
			}
		}
	}
	return nil
}

type nodeEventHarness struct {
	svc        *assistant.Service
	store      *rotatingLogicalStore
	nodeEvents chan devicewire.NodeEvent
}

func newNodeEventHarness(
	t *testing.T,
	onCall func(machine, method string, params json.RawMessage) (json.RawMessage, error),
) *nodeEventHarness {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	store := &rotatingLogicalStore{memHistoryLogicalStore: newMemHistoryLogicalStore()}
	devs := newStubDevices(onCall)
	events := make(chan devicewire.NodeEvent, 32)
	connected := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		conn := bus.NewConn(r.Context(), ws)
		peer := rpc.New("hub", conn)
		peer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			switch method {
			case assistantwire.MethodHello:
				select {
				case connected <- struct{}{}:
				default:
				}
				return assistant.Hello{
					Owner:     "owner",
					Assistant: assistantwire.Placement{MachineID: "server"},
				}, nil
			case assistant.DeviceDevicesList:
				return map[string]any{
					"devices": []assistantwire.Device{{ID: "server", Name: "Server", Online: true, Reachable: true}},
				}, nil
			default:
				return map[string]any{"ok": true}, nil
			}
		}
		peer.OnEvent = func(event string, params json.RawMessage) {
			if event != devicewire.EventNode {
				return
			}
			var ev devicewire.NodeEvent
			if json.Unmarshal(params, &ev) == nil {
				select {
				case events <- ev:
				default:
				}
			}
		}
		_ = peer.Serve(r.Context(), conn)
	}))
	b := assistant.NewBusHub(assistant.BusOptions{
		Hub:     srv.URL,
		Token:   "jb_test",
		Deploy:  "child",
		Backoff: 10 * time.Millisecond,
		Devices: devs,
		Logf:    func(string, ...any) {},
	})
	svc := assistant.New(assistant.Options{
		Hub:     b,
		Devices: devs,
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	served := make(chan error, 1)
	go func() {
		served <- b.Serve(ctx, svc)
	}()
	t.Cleanup(func() {
		cancel()
		<-served
		srv.Close()
	})
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for assistant service bus hello")
	}
	if err := b.Wait(ctx); err != nil {
		t.Fatalf("bus wait: %v", err)
	}
	return &nodeEventHarness{svc: svc, store: store, nodeEvents: events}
}

func TestProjectItemsPayloadProjectsCommittedToSeqAndDropsInvalid(t *testing.T) {
	from, to, committed := 5, 12, 8
	clearFloor := 100
	p := map[string]json.RawMessage{
		"session_id": json.RawMessage(`"phys-1"`),
	}
	ok := histguard.ProjectItemsPayload(
		p,
		[]proto.Item{{ID: "8#0", Seq: 8, Role: "user", Kind: "text", Text: "hi"}},
		&from, &to, &committed,
		200, "logical:h1", &clearFloor,
		func(it proto.Item) (proto.Item, bool, error) {
			it.Seq += 200
			return it, true, nil
		},
		func(f, tt int) (int, int, error) { return f + 200, tt + 200, nil },
	)
	if !ok {
		t.Fatal("expected projection to succeed")
	}
	var gotCommitted, gotTo int
	if err := json.Unmarshal(p["committed_to_seq"], &gotCommitted); err != nil || gotCommitted != 208 {
		t.Fatalf("committed_to_seq = %d (err %v), want 208", gotCommitted, err)
	}
	if err := json.Unmarshal(p["to_seq"], &gotTo); err != nil || gotTo != 212 {
		t.Fatalf("to_seq = %d (err %v), want 212", gotTo, err)
	}

	// committed_to_seq >= to_seq must be stripped so clients do not treat it as an inflated synthetic tail.
	committedAtTo := 12
	p2 := map[string]json.RawMessage{"committed_to_seq": json.RawMessage(`12`)}
	if !histguard.ProjectItemsPayload(
		p2, []proto.Item{}, &from, &to, &committedAtTo, 200, "logical:h1", nil,
		func(it proto.Item) (proto.Item, bool, error) { return it, true, nil },
		func(f, tt int) (int, int, error) { return f + 200, tt + 200, nil },
	) {
		t.Fatal("expected projection to succeed")
	}
	if _, exists := p2["committed_to_seq"]; exists {
		t.Fatalf("expected committed_to_seq >= to_seq to be deleted, got %s", p2["committed_to_seq"])
	}
}

func TestRefreshSourceHistoryStaleHintDoesNotRollBack(t *testing.T) {
	observed := false
	emitted := false
	rotated := histguard.RefreshSourceHistory(
		t.Context(),
		"src-old",
		func(context.Context) (histguard.ActiveLogicalState, bool) {
			return histguard.NewActiveLogicalState("root", "main", "logical:v2", nil, "node-a", "seg-2", "src-v2", 100), true
		},
		func(context.Context, string, string) (json.RawMessage, error) {
			return json.RawMessage(`{"history":"src-v2","to_seq":5}`), nil
		},
		func(context.Context, string, string, string) error {
			observed = true
			return nil
		},
		nil,
		func(string, map[string]any) { emitted = true },
	)
	if rotated || observed || emitted {
		t.Fatalf("stale hint must not rotate/observe/emit: rotated=%v observed=%v emitted=%v", rotated, observed, emitted)
	}
}

func TestActiveSegmentProjectsLiveTurnInOrder(t *testing.T) {
	h := newNodeEventHarness(t, nil)
	frozen := 40
	h.store.addConversation(&db.LogicalConversation{
		MachineID: "server",
		SessionID: "logical-main",
		History:   "logical:current",
		Epoch:     2,
		Segments: []logwire.Segment{
			makeSegment("seg-1", 1, "node-a", "retired", "claude", "old-h", 0, &frozen, "retired"),
			makeSegment("seg-2", 2, "node-b", "active", "antigravity", "active-h", frozen, nil, "active"),
		},
	})
	events := []struct {
		method, payload, text string
		from, to              int
	}{
		{"session.delta", `{"session_id":"active","text":"Checking"}`, "Checking", 0, 0},
		{"session.delta", `{"session_id":"active","text":""}`, "", 0, 0},
		{"session.items", `{"session_id":"active","history":"active-h","from_seq":1,"to_seq":3,"items":[{"id":"tool","seq":3,"role":"assistant","kind":"tool_use","tool_name":"read"}]}`, "", 41, 43},
		{"session.delta", `{"session_id":"active","text":"The report is ready."}`, "The report is ready.", 0, 0},
		{"session.items", `{"session_id":"active","history":"active-h","from_seq":3,"to_seq":4,"items":[{"id":"reply","seq":4,"role":"assistant","kind":"text","text":"The report is ready."}]}`, "The report is ready.", 43, 44},
		{"session.delta", `{"session_id":"active","text":""}`, "", 0, 0},
	}
	for _, event := range events {
		if h.svc.NodeEvent("node-b", event.method, json.RawMessage(event.payload)) {
			t.Fatalf("a physical %s was also forwarded", event.method)
		}
	}
	for _, want := range events {
		select {
		case ev := <-h.nodeEvents:
			var p struct {
				SessionID string       `json:"session_id"`
				Text      string       `json:"text"`
				History   string       `json:"history"`
				From      int          `json:"from_seq"`
				To        int          `json:"to_seq"`
				Items     []proto.Item `json:"items"`
			}
			if err := json.Unmarshal(ev.Params, &p); err != nil {
				t.Fatal(err)
			}
			if ev.Event != want.method || ev.MachineID != "server" || p.SessionID != "logical-main" {
				t.Fatalf("wrong event identity for %s: %s %+v", want.method, ev.MachineID, ev)
			}
			if want.method == "session.items" {
				if p.History != "logical:current" || p.From != want.from || p.To != want.to ||
					len(p.Items) != 1 || p.Items[0].Seq != want.to || p.Items[0].Text != want.text {
					t.Fatalf("wrong projected items: %s", ev.Params)
				}
			} else if p.Text != want.text {
				t.Fatalf("delta text = %q, want %q", p.Text, want.text)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for %s", want.method)
		}
	}
}

func TestNodeEventSourceHistoryMismatchRefreshesAndPushesBridgeInRealTime(t *testing.T) {
	var pulls atomic.Int32
	h := newNodeEventHarness(t, func(machine, method string, params json.RawMessage) (json.RawMessage, error) {
		if method == assistant.DeviceSessionItems && machine == "node-b" {
			pulls.Add(1)
			return json.RawMessage(`{"history":"src-v2","to_seq":12,"items":[{"id":"12#0","seq":12,"role":"assistant","kind":"text","text":"persisted"}]}`), nil
		}
		return json.RawMessage(`{}`), nil
	})
	h.store.addConversation(&db.LogicalConversation{
		MachineID: "server",
		SessionID: "logical-main",
		History:   "logical:v1",
		Epoch:     2,
		Segments: []logwire.Segment{
			makeSegment("seg-1", 1, "node-a", "phys-1", "claude", "old-h", 0, nil, "retired"),
			makeSegment("seg-2", 2, "node-b", "phys-2", "antigravity", "src-v1", 200, nil, "active"),
		},
	})

	// Physical node emits session.items under rotated generation src-v2 while store still holds src-v1.
	h.svc.NodeEvent("node-b", "session.items", json.RawMessage(`{"session_id":"phys-2","history":"src-v2","from_seq":8,"to_seq":12,"items":[{"id":"12#0","seq":12,"role":"assistant","kind":"text","text":"reply"}]}`))

	var bridge struct {
		SessionID string       `json:"session_id"`
		History   string       `json:"history"`
		FromSeq   int          `json:"from_seq"`
		ToSeq     int          `json:"to_seq"`
		Items     []proto.Item `json:"items"`
	}
	select {
	case ev := <-h.nodeEvents:
		if ev.MachineID != "server" || ev.Event != "session.items" {
			t.Fatalf("unexpected node event: %+v", ev)
		}
		if err := json.Unmarshal(ev.Params, &bridge); err != nil {
			t.Fatalf("unmarshal bridge: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for immediate tip-reset bridge event after source-history switch")
	}
	if bridge.SessionID != "logical-main" || bridge.History == "logical:v1" || bridge.History == "" {
		t.Fatalf("unexpected bridge identity/history: %+v", bridge)
	}
	if bridge.FromSeq != 212 || bridge.ToSeq != 212 || len(bridge.Items) != 0 {
		t.Fatalf("expected zero-width tip-reset at 212, got %+v", bridge)
	}
	if pulls.Load() != 1 {
		t.Fatalf("expected 1 authoritative pull, got %d", pulls.Load())
	}

	// Follow-up live push under src-v2 now matches updated SourceHistory and projects committed_to_seq cleanly.
	h.svc.NodeEvent("node-b", "session.items", json.RawMessage(`{"session_id":"phys-2","history":"src-v2","from_seq":8,"to_seq":13,"committed_to_seq":9,"items":[{"id":"13#0","seq":13,"role":"assistant","kind":"text","text":"next"}]}`))
	select {
	case ev := <-h.nodeEvents:
		var live struct {
			History        string `json:"history"`
			FromSeq        int    `json:"from_seq"`
			ToSeq          int    `json:"to_seq"`
			CommittedToSeq *int   `json:"committed_to_seq"`
		}
		if err := json.Unmarshal(ev.Params, &live); err != nil {
			t.Fatalf("unmarshal follow-up event: %v", err)
		}
		if live.History != bridge.History || live.FromSeq != 208 || live.ToSeq != 213 || live.CommittedToSeq == nil || *live.CommittedToSeq != 209 {
			t.Fatalf("unexpected follow-up live projection: %+v", live)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for follow-up projected session.items")
	}
}

func TestNodeEventDelayedOldHistoryHintDoesNotRollBackAndDuplicateHintsCoalesce(t *testing.T) {
	var pulls atomic.Int32
	pullSeen := make(chan struct{}, 8)
	pullGate := make(chan struct{})
	var currentHistory atomic.Value
	currentHistory.Store("src-v2")

	h := newNodeEventHarness(t, func(machine, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method == assistant.DeviceSessionItems && machine == "node-b" {
			<-pullGate
			pulls.Add(1)
			select {
			case pullSeen <- struct{}{}:
			default:
			}
			return json.RawMessage(fmt.Sprintf(`{"history":%q,"to_seq":15,"items":[]}`, currentHistory.Load().(string))), nil
		}
		return json.RawMessage(`{}`), nil
	})
	h.store.addConversation(&db.LogicalConversation{
		MachineID: "server",
		SessionID: "logical-main",
		History:   "logical:v1",
		Epoch:     2,
		Segments: []logwire.Segment{
			makeSegment("seg-2", 2, "node-b", "phys-2", "antigravity", "src-v1", 50, nil, "active"),
		},
	})

	// Fire 4 concurrent mismatch hints while the first pull is gated: all 4 enter the mismatch path
	// and s.inOrder must coalesce them into 1 authoritative pull and 1 bridge event.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.svc.NodeEvent("node-b", "session.items", json.RawMessage(`{"session_id":"phys-2","history":"src-v2","from_seq":10,"to_seq":15,"items":[]}`))
		}()
	}
	wg.Wait()
	close(pullGate)

	var firstBridge devicewire.NodeEvent
	select {
	case firstBridge = <-h.nodeEvents:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for coalesced bridge event")
	}
	<-pullSeen
	if pulls.Load() != 1 {
		t.Fatalf("expected 1 coalesced pull, got %d", pulls.Load())
	}

	// Now send a delayed old-generation hint (src-v1): authoritative pull confirms src-v2, so no rollback or bridge occurs.
	h.svc.NodeEvent("node-b", "session.items", json.RawMessage(`{"session_id":"phys-2","history":"src-v1","from_seq":1,"to_seq":5,"items":[]}`))
	select {
	case <-pullSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stale-hint verification pull")
	}
	// Send a matching live event so ordering proves no extra bridge was emitted before it.
	h.svc.NodeEvent("node-b", "session.items", json.RawMessage(`{"session_id":"phys-2","history":"src-v2","from_seq":15,"to_seq":16,"items":[{"id":"16#0","seq":16,"role":"assistant","kind":"text","text":"marker"}]}`))
	select {
	case ev := <-h.nodeEvents:
		var marker struct {
			ToSeq int          `json:"to_seq"`
			Items []proto.Item `json:"items"`
		}
		if err := json.Unmarshal(ev.Params, &marker); err != nil {
			t.Fatalf("unmarshal marker: %v", err)
		}
		if marker.ToSeq != 66 || len(marker.Items) != 1 || marker.Items[0].Text != "marker" {
			t.Fatalf("expected marker event next (no duplicate/spurious bridge), got %s (firstBridge=%s)", ev.Params, firstBridge.Params)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for marker event")
	}

	conv, err := h.store.LogicalConversation(t.Context(), "server", "logical-main")
	if err != nil || conv == nil {
		t.Fatalf("LogicalConversation: %v", err)
	}
	active, ok := conv.Active()
	if !ok || active.SourceHistory != "src-v2" {
		t.Fatalf("SourceHistory must remain src-v2 after delayed hint, got %+v", active)
	}
}

func TestObserveLogicalSourceEmitsBridgeOnlyOnRotation(t *testing.T) {
	state := histguard.NewActiveLogicalState("server", "main", "logical:v1", nil, "node-a", "seg-1", "src-v1", 100)
	var emitted []map[string]any
	var loads, changed int
	onChanged := func() { changed++ }
	load := func(context.Context) (histguard.ActiveLogicalState, bool) {
		loads++
		return state, true
	}

	// Steady-state sweep (same stored history) skips logical lookups completely and emits nothing.
	if err := histguard.ObserveLogicalSource(
		t.Context(),
		"src-v1",
		"src-v1",
		10,
		load,
		func(context.Context) error { return nil },
		onChanged,
		func(_ string, payload map[string]any) { emitted = append(emitted, payload) },
	); err != nil {
		t.Fatalf("steady-state ObserveLogicalSource: %v", err)
	}
	if loads != 0 || len(emitted) != 0 || changed != 0 {
		t.Fatalf("steady-state sweep must not query, invalidate or emit bridge: loads=%d changed=%d emitted=%d", loads, changed, len(emitted))
	}

	// Real physical history rotation emits one tip-reset bridge event.
	err := histguard.ObserveLogicalSource(
		t.Context(),
		"src-v1",
		"src-v2",
		14,
		load,
		func(context.Context) error {
			state = histguard.NewActiveLogicalState("server", "main", "logical:v2", nil, "node-a", "seg-1", "src-v2", 100)
			return nil
		},
		onChanged,
		func(_ string, payload map[string]any) { emitted = append(emitted, payload) },
	)
	if err != nil {
		t.Fatalf("ObserveLogicalSource: %v", err)
	}
	if len(emitted) != 1 || changed != 1 || emitted[0]["history"] != "logical:v2" || emitted[0]["from_seq"] != 114 || emitted[0]["to_seq"] != 114 {
		t.Fatalf("unexpected bridge payloads: %+v", emitted)
	}

	// Repeating with the same source history emits nothing and performs no extra lookup.
	loadsBefore := loads
	if err := histguard.ObserveLogicalSource(
		t.Context(),
		"src-v2",
		"src-v2",
		14,
		load,
		func(context.Context) error { return nil },
		onChanged,
		func(_ string, payload map[string]any) { emitted = append(emitted, payload) },
	); err != nil {
		t.Fatalf("repeat ObserveLogicalSource: %v", err)
	}
	if len(emitted) != 1 || loads != loadsBefore || changed != 1 {
		t.Fatalf("expected no duplicate bridge, lookup or invalidation on unchanged history, emitted=%d changed=%d loads=%d->%d", len(emitted), changed, loadsBefore, loads)
	}
}
