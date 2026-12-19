package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The hub's part of the inbox, which is the manager's (the assistant's items, the extensions' sources): it relays the
// inbox's routes (the watch held to text replies, a reply's receipt, a reply cut off in doubt), answers the manager's
// model calls within the time it waits, and keeps from the snapshot which conversations are the AI twin's.

// The inbox's routes while the manager is away: 503 assistant_offline.
func TestInboxRoutesWithoutTheManager(t *testing.T) {
	h, store := newTestHub(t), newPairStore()
	h.store = store
	if err := store.CreateDeviceToken(t.Context(), db.DeviceToken{ID: "dev_phone", Name: "Phone", Role: roleFull}, hashToken("synthetic-phone")); err != nil {
		t.Fatal(err)
	}
	mux := h.routes()
	for _, path := range []string{"/api/v1/inbox", "/api/v1/inbox/x", "/api/v1/inbox/mutes"} {
		if code, out := call(t, mux, "GET", path, h.cfg.Token, ""); code != http.StatusServiceUnavailable || out["code"] != "assistant_offline" {
			t.Fatalf("%s without the manager: %d %v", path, code, out)
		}
	}
	// GET /api/v1/inbox/{id}/senders requires a registered full user device: master token gets 403, phone gets 503 offline.
	if code, out := call(t, mux, "GET", "/api/v1/inbox/x/senders", h.cfg.Token, ""); code != http.StatusForbidden || out["code"] != codeMessagingWriteNeedsDevice {
		t.Fatalf("/api/v1/inbox/x/senders with master token: %d %v", code, out)
	}
	if code, out := call(t, mux, "GET", "/api/v1/inbox/x/senders", "synthetic-phone", ""); code != http.StatusServiceUnavailable || out["code"] != "assistant_offline" {
		t.Fatalf("/api/v1/inbox/x/senders with phone without manager: %d %v", code, out)
	}
	for _, path := range []string{"/api/v1/inbox/refresh", "/api/v1/inbox/x/reply", "/api/v1/inbox/x/retry", "/api/v1/inbox/x/suggestion", "/api/v1/inbox/x/handoff", "/api/v1/inbox/done", "/api/v1/translate", "/api/v1/translate/message"} {
		if code, out := call(t, mux, "POST", path, h.cfg.Token, `{"text":"好的"}`); code != http.StatusServiceUnavailable || out["code"] != "assistant_offline" {
			t.Fatalf("%s without the manager: %d %v", path, code, out)
		}
	}
}

// inboxFakeManager is the manager on the bus for the hub's tests: it answers the inbox's calls from what it keeps and
// records what it was asked.
type inboxFakeManager struct {
	mu        sync.Mutex
	http      func(ctx context.Context, r assistantwire.HTTPRequest) (any, error) // http.request, when set
	rounds    []assistantwire.InboxRound
	items     map[string]json.RawMessage
	forgotten []string
	repos     map[string][]string
	asked     []string
}

// connectInboxManager connects a fake manager to h's bus (identities in memory without a database).
func connectInboxManager(t *testing.T, h *Hub) (*inboxFakeManager, *rawBus) {
	t.Helper()
	if h.busStore() == nil {
		h.bus.idents = &memIdents{}
	}
	mux := http.NewServeMux()
	h.busRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	m := &inboxFakeManager{items: map[string]json.RawMessage{}, repos: map[string][]string{}}
	r := helloAssistant(t, h, srv, m.handle)
	eventually(t, 5*time.Second, "the manager connected", func() bool { return h.busConnOf(assistantwire.AssistantID) != nil })
	t.Cleanup(func() {
		for _, c := range h.stopBus() {
			_ = c.ws.CloseNow()
		}
	})
	return m, r
}

func (m *inboxFakeManager) handle(ctx context.Context, method string, params json.RawMessage) (any, error) {
	m.mu.Lock()
	if serve := m.http; method == assistantwire.MethodHTTP && serve != nil {
		m.mu.Unlock()
		var r assistantwire.HTTPRequest
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		return serve(ctx, r)
	}
	defer m.mu.Unlock()
	m.asked = append(m.asked, method)
	switch method {
	case assistantwire.MethodTools:
		return map[string]any{"tools": []any{}}, nil
	case assistantwire.MethodInboxCollected:
		var r assistantwire.InboxRound
		if err := json.Unmarshal(params, &r); err != nil {
			return nil, err
		}
		m.rounds = append(m.rounds, r)
		return map[string]any{}, nil
	case assistantwire.MethodInboxItem:
		var a struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(params, &a)
		raw, ok := m.items[a.ID]
		return assistantwire.InboxItemResult{Item: raw, OK: ok}, nil
	case assistantwire.MethodInboxForget:
		var a struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(params, &a)
		m.forgotten = append(m.forgotten, a.Source)
		return map[string]any{"deleted": 1}, nil
	case assistantwire.MethodInboxRepoMutes:
		var a assistantwire.InboxRepoMutes
		_ = json.Unmarshal(params, &a)
		if a.Set {
			if slices.ContainsFunc(a.Repos, func(r string) bool { return !strings.Contains(r, "/") }) {
				return nil, errors.New("not owner/name")
			}
			if a.Add {
				m.repos[a.Source] = append(m.repos[a.Source], a.Repos...)
			} else {
				m.repos[a.Source] = a.Repos
			}
		}
		return map[string]any{"repos": m.repos[a.Source]}, nil
	}
	return map[string]any{}, nil
}

// An answer-only device (the watch) replies with text only, the hub holding it to that before the manager sees the
// request: no documents' status moves, no "/agent …".
func TestInboxReplyFromTheWatchIsTextOnly(t *testing.T) {
	h := newTestHub(t)
	fm, _ := connectInboxManager(t, h)
	relayed := fm.setHTTPOK(`{"id":"x"}`)
	api := http.NewServeMux()
	h.inboxRoutesRelayed(api)
	reply := func(body string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/reply", strings.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, principal{Role: roleAnswer}))
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w.Code
	}
	for _, body := range []string{`{"text":"/agent 看看构建"}`, `{"text":"好","changes":[{"ref":"r1","field":"状态","value":"完成"}]}`, `{"text":"好的","selected_sender":"larkcli:bot"}`, `{"text":"好的","selected_sender":"   "}`} {
		if code := reply(body); code != http.StatusForbidden || relayed.Load() != 0 {
			t.Fatalf("%s from the watch: %d, %d relayed", body, code, relayed.Load())
		}
	}
	if code := reply(`{"text":"好的"}`); code != http.StatusOK || relayed.Load() != 1 {
		t.Fatalf("a text reply from the watch: %d, %d relayed", code, relayed.Load())
	}
}

// GET /api/v1/inbox/{id}/senders and any non-empty selected_sender on inbox
// /reply or /suggestion are held strictly to the user's own registered full
// devices: hub master token, unredeemed pairing code (jp_...), and answer-only
// devices are refused 403 before reaching the manager.
func TestInboxSelectedSenderRequiresRegisteredUserDevice(t *testing.T) {
	h, store := newTestHub(t), newPairStore()
	h.store = store
	h.cfg.Token = "synthetic-master"
	ctx := t.Context()
	if err := store.CreateDeviceToken(ctx, db.DeviceToken{ID: "dev_phone", Name: "Phone", Role: roleFull}, hashToken("synthetic-phone")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDeviceToken(ctx, db.DeviceToken{ID: "dev_watch", Name: "Watch", Role: roleAnswer}, hashToken("synthetic-watch")); err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePairToken(ctx, hashToken("jp_synthetic-pair"), time.Now().Add(time.Hour), ""); err != nil {
		t.Fatal(err)
	}
	fm, _ := connectInboxManager(t, h)
	relayed := fm.setHTTPOK(`{"id":"x","options":[]}`)
	mux := h.routes()

	blocked := []struct{ name, method, path, body string }{
		{"senders", "GET", "/api/v1/inbox/x/senders", ""},
		{"reply with selected_sender", "POST", "/api/v1/inbox/x/reply", `{"text":"ok","selected_sender":"larkcli:user"}`},
		{"reply with whitespace selected_sender", "POST", "/api/v1/inbox/x/reply", `{"text":"ok","selected_sender":"   "}`},
		{"suggestion with selected_sender", "POST", "/api/v1/inbox/x/suggestion", `{"version":1,"action":"confirm","selected_sender":"larkcli:user"}`},
		{"suggestion with whitespace selected_sender", "POST", "/api/v1/inbox/x/suggestion", `{"version":1,"action":"confirm","selected_sender":"   "}`},
	}
	for _, tc := range blocked {
		for _, tok := range []struct{ label, val string }{
			{"master", "synthetic-master"},
			{"pair", "jp_synthetic-pair"},
			{"watch", "synthetic-watch"},
		} {
			before := relayed.Load()
			code, out := call(t, mux, tc.method, tc.path, tok.val, tc.body)
			if code != http.StatusForbidden || relayed.Load() != before {
				t.Fatalf("%s (%s): got %d %v relayed=%d, want 403 and no relay", tc.name, tok.label, code, out, relayed.Load()-before)
			}
		}
		// Registered full device passes cleanly.
		before := relayed.Load()
		code, out := call(t, mux, tc.method, tc.path, "synthetic-phone", tc.body)
		if code != http.StatusOK || relayed.Load() != before+1 {
			t.Fatalf("%s (phone): got %d %v relayed=%d, want 200 and 1 relay", tc.name, code, out, relayed.Load()-before)
		}
	}
}

// receiptStore keeps the apps' operation receipts (client_ops) and drops one when asked (ForgetClientOp).
type receiptStore struct {
	*memStore
	ops *clientOpsStore
}

func (m *inboxFakeManager) setHTTP(fn func(context.Context, assistantwire.HTTPRequest) (any, error)) {
	m.mu.Lock()
	m.http = fn
	m.mu.Unlock()
}

func (m *inboxFakeManager) setHTTPOK(body string) *atomic.Int32 {
	var n atomic.Int32
	m.setHTTP(func(context.Context, assistantwire.HTTPRequest) (any, error) {
		n.Add(1)
		return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	return &n
}

func newReceiptHub(t *testing.T) (*Hub, *receiptStore, http.Handler) {
	t.Helper()
	h, s := newTestHub(t), &receiptStore{memStore: newMemStore(), ops: &clientOpsStore{ops: map[string]db.ClientOp{}}}
	h.store = s
	return h, s, h.routes()
}

func (s *receiptStore) count() int {
	s.ops.mu.Lock()
	defer s.ops.mu.Unlock()
	return len(s.ops.ops)
}

func (s *receiptStore) BeginClientOp(ctx context.Context, op db.ClientOp) (*db.ClientOp, bool, error) {
	return s.ops.BeginClientOp(ctx, op)
}
func (s *receiptStore) ClientOp(ctx context.Context, id string) (*db.ClientOp, error) {
	return s.ops.ClientOp(ctx, id)
}
func (s *receiptStore) FinishClientOp(ctx context.Context, id, state string, result json.RawMessage) error {
	return s.ops.FinishClientOp(ctx, id, state, result)
}
func (s *receiptStore) SettleClientOps(ctx context.Context, kinds []string, manager, ref, state string) ([]db.SettledOp, error) {
	return s.ops.SettleClientOps(ctx, kinds, manager, ref, state)
}
func (s *receiptStore) ForgetClientOp(_ context.Context, id string) error {
	s.ops.mu.Lock()
	defer s.ops.mu.Unlock()
	delete(s.ops.ops, id)
	return nil
}

func cutOffManager(t *testing.T, h *Hub) {
	t.Helper()
	fm, link := connectInboxManager(t, h)
	got := make(chan struct{}, 1)
	fm.setHTTP(func(ctx context.Context, _ assistantwire.HTTPRequest) (any, error) {
		got <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	})
	go func() { <-got; _ = link.ws.CloseNow() }()
}

func TestInboxReplyCutOffIsInDoubt(t *testing.T) {
	h, store, mux := newReceiptHub(t)
	cutOffManager(t, h)
	body := `{"text":"好的","client_id":"c1"}`
	if code, out := call(t, mux, "POST", "/api/v1/inbox/x/reply", h.cfg.Token, body); code != http.StatusBadGateway || out["code"] != assistantwire.CodeAssistantInDoubt || out["delivered"] != "unknown" {
		t.Fatalf("a reply cut off: %d %v", code, out)
	}
	if store.count() != 0 {
		t.Fatal("the receipt of a reply in doubt was kept")
	}
	fm2, _ := connectInboxManager(t, h)
	fm2.setHTTPOK(`{"id":"x","done_by":"replied"}`)
	if code, out := call(t, mux, "POST", "/api/v1/inbox/x/reply", h.cfg.Token, body); code != http.StatusOK || out["done_by"] != "replied" {
		t.Fatalf("the same reply asked again: %d %v", code, out)
	}
	fm2.setHTTP(func(context.Context, assistantwire.HTTPRequest) (any, error) { return nil, errors.New("asked twice") })
	if code, out := call(t, mux, "POST", "/api/v1/inbox/x/reply", h.cfg.Token, body); code != http.StatusOK || out["done_by"] != "replied" {
		t.Fatalf("a repeat after the answer: %d %v", code, out)
	}
}

func TestInboxHandoffReceipt(t *testing.T) {
	h, store, mux := newReceiptHub(t)
	cutOffManager(t, h)
	body := `{"text":"看下这件事","client_id":"6f1c2b9e-4d3a-4c5b-8e7f-0a1b2c3d4e5f"}`
	if code, out := call(t, mux, "POST", "/api/v1/inbox/x/handoff", h.cfg.Token, body); code != http.StatusBadGateway || out["code"] != assistantwire.CodeAssistantInDoubt || out["delivered"] != "unknown" {
		t.Fatalf("a hand-off cut off: %d %v", code, out)
	}
	if store.count() != 0 {
		t.Fatal("the receipt of a hand-off in doubt was kept")
	}
	fm2, _ := connectInboxManager(t, h)
	var asked atomic.Int32
	fm2.setHTTP(func(_ context.Context, r assistantwire.HTTPRequest) (any, error) {
		asked.Add(1)
		if r.Method != http.MethodPost || r.Path != "/api/v1/inbox/x/handoff" {
			return nil, errors.New("asked " + r.Method + " " + r.Path)
		}
		return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"item":{"id":"x"},"session":{"machine_id":"server","session_id":"m1"}}`)}, nil
	})
	for i := range 2 {
		code, out := call(t, mux, "POST", "/api/v1/inbox/x/handoff", h.cfg.Token, body)
		if session, _ := out["session"].(map[string]any); code != http.StatusOK || session["session_id"] != "m1" || asked.Load() != 1 {
			t.Fatalf("hand-off %d: %d %v, the manager asked %d times", i+1, code, out, asked.Load())
		}
	}
	other := `{"text":"看下这件事","client_id":"0a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"}`
	if code, _ := call(t, mux, "POST", "/api/v1/inbox/x/handoff", h.cfg.Token, other); code != http.StatusOK || asked.Load() != 2 {
		t.Fatalf("another client id: %d, the manager asked %d times", code, asked.Load())
	}
}

func TestInboxHandoffNodeUnreachableKeepsNoReceipt(t *testing.T) {
	h, store, mux := newReceiptHub(t)
	fm, _ := connectInboxManager(t, h)
	var asked atomic.Int32
	fm.setHTTP(func(context.Context, assistantwire.HTTPRequest) (any, error) {
		if asked.Add(1) == 1 {
			return assistantwire.HTTPResponse{Status: http.StatusServiceUnavailable,
				Body: []byte(`{"code":"node_unreachable","delivered":"none","retryable":true,"error":"machine is offline"}`)}, nil
		}
		return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(`{"item":{"id":"x"},"session":{"machine_id":"server","session_id":"m1"}}`)}, nil
	})
	body := `{"text":"看下这件事","client_id":"5d0c7a1e-2b3f-4c6d-8e9f-13360a1b2c3d"}`
	if code, out := call(t, mux, "POST", "/api/v1/inbox/x/handoff", h.cfg.Token, body); code != http.StatusServiceUnavailable || out["delivered"] != "none" {
		t.Fatalf("node away: %d %v", code, out)
	}
	if store.count() != 0 {
		t.Fatal("the receipt of a hand-off its node got nothing of was kept")
	}
	for i := range 2 {
		code, out := call(t, mux, "POST", "/api/v1/inbox/x/handoff", h.cfg.Token, body)
		if session, _ := out["session"].(map[string]any); code != http.StatusOK || session["session_id"] != "m1" || asked.Load() != 2 {
			t.Fatalf("node back, hand-off %d: %d %v, the manager asked %d times", i+1, code, out, asked.Load())
		}
	}
}

func TestInboxHandoffImagesHubGuards(t *testing.T) {
	h, _, mux := newReceiptHub(t)
	fm, _ := connectInboxManager(t, h)
	asked := fm.setHTTPOK(`{"ok":true}`)
	paths := []string{"/api/v1/inbox/x/handoff", "/api/v1/inbox/x/handoff/queue"}
	withImg, big := `{"text":"","images":[{"mime":"image/png","data":"AAAA"}]}`, `{"text":"`+strings.Repeat("a", (1<<20)+1024)+`"}`
	for i, p := range paths {
		if code, out := call(t, mux, "POST", p, h.cfg.Token, withImg); code != http.StatusNotImplemented || out["code"] != "inbox_handoff_images_unsupported" || asked.Load() != int32(i) {
			t.Fatalf("legacy %s with images: %d %v asked=%d", p, code, out, asked.Load())
		}
		if code, _ := call(t, mux, "POST", p, h.cfg.Token, `{"text":"ok","images":[]}`); code != http.StatusOK {
			t.Fatalf("legacy %s empty images: %d", p, code)
		}
	}
	h.bus.mu.Lock()
	h.bus.current[assistantwire.AssistantID].presence.Capabilities = append(h.bus.current[assistantwire.AssistantID].presence.Capabilities, assistantwire.CapabilityHandoffImages)
	h.bus.mu.Unlock()
	for _, p := range paths {
		if code, _ := call(t, mux, "POST", p, h.cfg.Token, withImg); code != http.StatusOK {
			t.Fatalf("capable %s with images: %d", p, code)
		}
	}
	if code, _ := call(t, mux, "POST", "/api/v1/inbox/x/reply", h.cfg.Token, big); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("reply >1MiB: %d, want 413", code)
	}
	var gotLen int64
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/x/handoff", strings.NewReader(big))
	req.ContentLength = -1
	h.withReplyReceipt("inbox_handoff", func(_ http.ResponseWriter, r *http.Request) { gotLen = r.ContentLength })(httptest.NewRecorder(), req)
	if gotLen != int64(len(big)) {
		t.Fatalf("chunked handoff ContentLength=%d, want %d", gotLen, len(big))
	}
}
