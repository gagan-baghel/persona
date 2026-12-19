package botmuxowner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is a Host on platformtest's fake base, with a fleet of its own.
type fakeHost struct {
	*platformtest.FakeBase
	fleet   bool
	nodes   Nodes
	pending map[string]bool
}

func (h *fakeHost) FleetOn() bool                                    { return h.fleet }
func (h *fakeHost) MachinePending(_ context.Context, id string) bool { return h.pending[id] }
func (h *fakeHost) Nodes() Nodes                                     { return h.nodes }

// fakeNodes are computers whose nodes answer botmux.owner_candidates and take node.configure.
type fakeNodes struct {
	machines []devices.Summary
	answers  map[string]proto.BotmuxOwnerCandidates // missing: an older node

	mu         sync.Mutex
	configured map[string][]string
	handing    chan string // each node.configure's machine, when set
}

func (n *fakeNodes) List() []devices.Summary { return n.machines }

func (n *fakeNodes) CallNode(_ context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	switch method {
	case "node.configure":
		var p struct {
			Owner string `json:"botmux_owner_union_id"`
		}
		_ = json.Unmarshal(params, &p)
		n.mu.Lock()
		defer n.mu.Unlock()
		if n.configured == nil {
			n.configured = map[string][]string{}
		}
		n.configured[id] = append(n.configured[id], p.Owner)
		if n.handing != nil {
			n.handing <- id
		}
		return json.RawMessage(`{}`), nil
	case proto.MethodBotmuxOwnerCandidates:
		if a, ok := n.answers[id]; ok {
			return json.Marshal(a)
		}
	}
	return nil, errors.New("unknown method")
}

func (n *fakeNodes) handed(id string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.configured[id]...)
}

func candidates(t *testing.T, h *fakeHost, role string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/agents/botmux-owner-candidates", nil)
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	h.Route("GET /api/v1/agents/botmux-owner-candidates")(w, r)
	return w.Code, w.Body.String()
}

// The suggestions merge what the confirmed computers online answer, sole owners first, at most eight; an offline, a
// pending or an older computer adds nothing, and an id that is not a union_id is dropped. Only full access reads them,
// and no fleet answers an empty list.
func TestCandidatesMergeTheComputersAnswers(t *testing.T) {
	many := proto.BotmuxOwnerCandidates{}
	for i := range 10 {
		many.Candidates = append(many.Candidates, proto.BotmuxOwnerCandidate{UnionID: proto.BotmuxOwnerUnionID(fmt.Sprintf("on_x%d", i)), Bots: 1})
	}
	nodes := &fakeNodes{
		machines: []devices.Summary{{ID: "m1", Online: true}, {ID: "m2", Online: true}, {ID: "m3", Online: true}, {ID: "m4"}, {ID: "m5", Online: true}},
		answers: map[string]proto.BotmuxOwnerCandidates{
			"m1": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_bob", Bots: 3}, {UnionID: "on_alice", Bots: 1, Sole: 1}}},
			"m2": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: " on_alice ", Bots: 2, Sole: 2}, {UnionID: "ou_not_union", Bots: 9, Sole: 9}, {UnionID: "on_carol", Bots: -4}}},
			"m4": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_offline", Bots: 5, Sole: 5}}},
			"m5": {Candidates: []proto.BotmuxOwnerCandidate{{UnionID: "on_pending", Bots: 5, Sole: 5}}},
		},
	}
	h := &fakeHost{FakeBase: platformtest.NewBase(t), nodes: nodes, pending: map[string]bool{"m5": true}}
	New(h).Routes()
	if code, _ := candidates(t, h, "answer"); code != http.StatusForbidden {
		t.Fatalf("answer-only device: %d", code)
	}
	code, body := candidates(t, h, "full")
	var got struct{ Candidates []botmuxOwnerCandidate }
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != http.StatusOK {
		t.Fatalf("candidates: %d %s", code, body)
	}
	want := []botmuxOwnerCandidate{{UnionID: "on_alice", Bots: 3, Sole: 3, Machines: 2}, {UnionID: "on_bob", Bots: 3, Machines: 1}, {UnionID: "on_carol", Machines: 1}}
	if !reflect.DeepEqual(got.Candidates, want) {
		t.Fatalf("candidates = %+v, want %+v", got.Candidates, want)
	}
	if nodes.configured != nil {
		t.Fatalf("reading suggestions must configure nothing: %v", nodes.configured)
	}

	nodes.answers["m3"] = many
	if _, body := candidates(t, h, "full"); json.Unmarshal([]byte(body), &got) != nil || len(got.Candidates) != botmuxOwnerCandidatesMax {
		t.Fatalf("at most %d suggestions: %s", botmuxOwnerCandidatesMax, body)
	}

	h.nodes = nil
	if code, body := candidates(t, h, "full"); code != http.StatusOK || body != "{\"candidates\":[]}\n" {
		t.Fatalf("no fleet: %d %q", code, body)
	}
}

// A new connection is handed this manager's id, or the default manager's when the assistant runs a fleet and that one
// keeps it; nothing when it cannot be read. A change goes to every confirmed computer online.
func TestNodeCallAndSyncHandTheID(t *testing.T) {
	ctx := context.Background()
	nodes := &fakeNodes{machines: []devices.Summary{{ID: "m1", Online: true}, {ID: "m2", Online: true}, {ID: "m3"}}, handing: make(chan string, 3)}
	h := &fakeHost{FakeBase: platformtest.NewBase(t), nodes: nodes, pending: map[string]bool{"m2": true}}
	c := New(h)
	owner := func() (string, bool) {
		call, ok := c.NodeCall(ctx, "m1")
		var p struct {
			Owner *string `json:"botmux_owner_union_id"`
		}
		if !ok || call.MachineID != "m1" || call.Method != "node.configure" || json.Unmarshal(call.Params, &p) != nil || p.Owner == nil {
			return "", false
		}
		return *p.Owner, true
	}
	if got, ok := owner(); !ok || got != "" {
		t.Fatalf("none saved: %q %v", got, ok)
	}
	if err := c.Save(ctx, "on_mine"); err != nil {
		t.Fatal(err)
	}
	if got, err := c.Read(ctx); err != nil || got != "on_mine" {
		t.Fatalf("read = %q %v", got, err)
	}
	if got, ok := owner(); !ok || got != "on_mine" {
		t.Fatalf("own: %q %v", got, ok)
	}

	h.fleet = true
	h.HandleAppCalls(func(context.Context, string, string, any) (any, error) { return map[string]any{}, nil })
	if got, ok := owner(); !ok || got != "on_mine" {
		t.Fatalf("the default manager: %q %v", got, ok)
	}
	h.HandleAppCalls(func(context.Context, string, string, any) (any, error) {
		return map[string]any{"botmux_owner_union_id": "on_shared"}, nil
	})
	if got, ok := owner(); !ok || got != "on_shared" {
		t.Fatalf("another manager: %q %v", got, ok)
	}
	h.HandleAppCalls(func(context.Context, string, string, any) (any, error) { return nil, errors.New("away") })
	if got, ok := owner(); ok {
		t.Fatalf("an unreadable shared id hands nothing, got %q", got)
	}

	c.SyncToNodes(ctx)
	select {
	case id := <-nodes.handing:
		if id != "m1" || !reflect.DeepEqual(nodes.handed("m1"), []string{"on_mine"}) {
			t.Fatalf("%s was handed %v", id, nodes.handed(id))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("m1 was handed nothing")
	}
	if nodes.handed("m2") != nil || nodes.handed("m3") != nil {
		t.Fatalf("a pending or offline computer gets it when it connects: %v %v", nodes.handed("m2"), nodes.handed("m3"))
	}
	h.nodes = nil
	c.SyncToNodes(ctx) // no fleet: nothing to hand

	h.SetStore(nil)
	if _, err := c.Read(ctx); err == nil {
		t.Fatal("a read needs a database")
	}
	if err := c.Save(ctx, "on_x"); err == nil {
		t.Fatal("a save needs a database")
	}
	h.fleet = false
	if _, ok := c.NodeCall(ctx, "m1"); ok {
		t.Fatal("an unreadable id hands nothing")
	}
}
