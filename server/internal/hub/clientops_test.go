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

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/hub/clientop/clientoptest"
	"github.com/nwverse/persona/server/internal/proto"
)

type clientOpsStore struct {
	sharedStore
	mu         sync.Mutex
	ops        map[string]db.ClientOp
	read       chan struct{}
	failFinish error
	failClaim  error
}

func (s *clientOpsStore) BeginClientOp(_ context.Context, op db.ClientOp) (*db.ClientOp, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.ops[op.ID]; ok {
		return &old, false, nil
	}
	op.State = "pending"
	s.ops[op.ID] = op
	return &op, true, nil
}

func (s *clientOpsStore) ClientOp(_ context.Context, id string) (*db.ClientOp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.read != nil {
		select {
		case s.read <- struct{}{}:
		default:
		}
	}
	op, ok := s.ops[id]
	if !ok {
		return nil, nil
	}
	return &op, nil
}

func (s *clientOpsStore) FinishClientOp(_ context.Context, id, state string, result json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failFinish != nil {
		return s.failFinish
	}
	op := s.ops[id]
	op.State, op.Result = state, result
	s.ops[id] = op
	return nil
}

func (s *clientOpsStore) ClaimSend(ctx context.Context, id, machine, session string) (string, error) {
	if s.failClaim != nil {
		return "", s.failClaim
	}
	if s.sharedStore != nil {
		return s.sharedStore.ClaimSend(ctx, id, machine, session)
	}
	return "", nil
}

// SettleClientOps does what db.SettleClientOps does to the receipts kept here: the unknown ones of kinds whose result
// keeps manager's settle with ref take state.
func (s *clientOpsStore) SettleClientOps(_ context.Context, kinds []string, manager, ref, state string) ([]db.SettledOp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var settled []db.SettledOp
	for id, op := range s.ops {
		var result struct{ Settle *todoSettle }
		if op.State != "unknown" || !slices.Contains(kinds, op.Kind) || json.Unmarshal(op.Result, &result) != nil ||
			result.Settle == nil || result.Settle.Manager != manager || result.Settle.Ref != ref {
			continue
		}
		op.State = state
		s.ops[id] = op
		settled = append(settled, db.SettledOp{ID: id, Todo: result.Settle.Todo})
	}
	return settled, nil
}

func TestClientOps(t *testing.T) {
	store := &clientOpsStore{ops: map[string]db.ClientOp{}, read: make(chan struct{}, 1)}
	clientoptest.CheckMessage(t, func(next http.HandlerFunc) http.HandlerFunc {
		return (&Hub{store: store}).withClientOp("message", next)
	}, store.read)
	failStore := &clientOpsStore{ops: map[string]db.ClientOp{}, failFinish: errors.New("db timeout")}
	clientoptest.CheckFinishPersistFailure(t, func(next http.HandlerFunc) http.HandlerFunc {
		return (&Hub{store: failStore}).withClientOp("message", next)
	})
	h := newTestHub(t)
	h.store = &clientOpsStore{sharedStore: newMemStore(), ops: map[string]db.ClientOp{}, failClaim: errors.New("db timeout")}
	var sends atomic.Int32
	pipeNode(t, h, "box", func(context.Context) error { sends.Add(1); return nil })
	postTo := func(h *Hub, mux http.Handler, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, sendPath, strings.NewReader(body))
		r.RemoteAddr, r.Header = "127.0.0.1:12345", http.Header{"Authorization": {"Bearer " + h.cfg.Token}, "X-Persona-Client-Protocol": {"2"}, "X-Persona-Min-Hub-Protocol": {"1"}}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	mux := h.routes()
	clientoptest.CheckClaimSendFailClosed(t, func(body string) *httptest.ResponseRecorder { return postTo(h, mux, body) }, sends.Load)
	// Assistant/main conversation must also fail closed on ClaimSend error and never deliver unguarded.
	hAsst := newTestHub(t)
	hAsst.store = &clientOpsStore{sharedStore: newMemStore(), ops: map[string]db.ClientOp{}, failClaim: errors.New("db timeout")}
	var asstSends atomic.Int32
	pipeNode(t, hAsst, "box", func(context.Context) error { asstSends.Add(1); return nil })
	editSessions(hAsst.byID["box"], func([]proto.Session) []proto.Session { return []proto.Session{{SessionID: "s1", Assistant: true}} })
	hAsst.bus.idents = &memIdents{}
	helloAssistant(t, hAsst, serveTestBusHub(t, hAsst), func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		if method != assistantwire.MethodSendParams {
			return map[string]any{}, nil
		}
		var sp assistantwire.SendParams
		_ = json.Unmarshal(raw, &sp)
		return map[string]any{"params": sp.Params}, nil
	})
	eventually(t, 5*time.Second, "manager connected", func() bool { return hAsst.busConnOf(assistantwire.AssistantID) != nil })
	muxAsst := hAsst.routes()
	clientoptest.CheckClaimSendFailClosed(t, func(body string) *httptest.ResponseRecorder { return postTo(hAsst, muxAsst, body) }, asstSends.Load)
	// Timeout/unknown error retains in-memory dedupe key and replays unknown without resending.
	hTimeout := newTestHub(t)
	var timeoutSends atomic.Int32
	pipeNode(t, hTimeout, "box", func(context.Context) error { timeoutSends.Add(1); return context.DeadlineExceeded })
	muxTimeout := hTimeout.routes()
	clientoptest.CheckTimeoutRetainsDedupe(t, func(body string) *httptest.ResponseRecorder { return postTo(hTimeout, muxTimeout, body) }, timeoutSends.Load)
}

// The cleanup loop recovers pending operations first and keeps exactly 30 UTC days.
type clientOpsCleanupStore struct {
	sharedStore
	recovered bool
	cuts      chan time.Time
}

func (s *clientOpsCleanupStore) RecoverClientOps(context.Context) error {
	s.recovered = true
	return nil
}

func (s *clientOpsCleanupStore) CleanupClientOps(_ context.Context, before time.Time) error {
	s.cuts <- before
	return nil
}

func TestClientOpsCleanupRetention(t *testing.T) {
	store := &clientOpsCleanupStore{cuts: make(chan time.Time, 1)}
	h := &Hub{store: store}
	clientoptest.CheckCleanupRetention(t, h.startClientOps, func() bool { return store.recovered }, store.cuts)
}

// #13360: which answers release an operation's receipt for retry vs stay recorded.
func TestClientOpRetryNodeGotNothing(t *testing.T) {
	clientoptest.CheckRetryRules(t, clientOpRetry, meetingJustMeOp, meetingFollowupOp, todoAnswerOp, todoRouteOp, todoCreateOp)
}

func newGroupReceiptHub(t *testing.T) (*Hub, *receiptStore) {
	t.Helper()
	h := newTestHub(t)
	store := &receiptStore{memStore: newMemStore(), ops: &clientOpsStore{ops: make(map[string]db.ClientOp)}}
	h.store = store
	return h, store
}

func openGroupHub(t *testing.T, handler func(context.Context, assistantwire.HTTPRequest) (any, error)) clientoptest.Memory {
	t.Helper()
	h, store := newGroupReceiptHub(t)
	store.ops.read = make(chan struct{}, 1)
	manager, _ := connectInboxManager(t, h)
	manager.mu.Lock()
	manager.http = handler
	manager.mu.Unlock()
	other := newTestHub(t)
	other.store = store
	return clientoptest.Memory{Handler: h.routes(), Cold: other.routes(), Owner: h.cfg.Token, ColdOwner: other.cfg.Token, Read: store.ops.read, States: func() map[string]string { return receiptStates(store) }}
}

func TestConversationGroupWriteReceipts(t *testing.T) {
	clientoptest.CheckGroupReceipts(t, openGroupHub)
}

func TestConversationGroupWriteLostClientResponse(t *testing.T) {
	clientoptest.CheckLostResponse(t, openGroupHub)
}

func TestConversationGroupWriteManagerScope(t *testing.T) {
	const personal, team = assistantwire.AssistantID, "m-44a001"
	h, store := newGroupReceiptHub(t)
	devices := newPairStore()
	store.memStore.sharedStore = devices
	requireNoError(t, devices.CreateDeviceToken(t.Context(), db.DeviceToken{ID: "device-watch", Role: roleAnswer}, hashToken("example-watch")))
	h.bus.idents = newMemManagerStore()
	srv := serveTestBusHub(t, h)
	mux := srv.Config.Handler
	var personalCalls, teamCalls atomic.Int32
	connect := func(id string, calls *atomic.Int32) *guardManager {
		return connectGuardManager(t, h, srv.URL, id, func(method string, _ json.RawMessage) (any, error) {
			if method != assistantwire.MethodHTTP {
				return nil, nil
			}
			calls.Add(1)
			return assistantwire.HTTPResponse{Status: http.StatusOK, Body: []byte(id)}, nil
		})
	}
	a := connect(personal, &personalCalls)
	connect(team, &teamCalls)
	requireNoError(t, a.call(t, assistantwire.MethodSnapshot, assistantwire.Snapshot{Epoch: "personal", Seq: 1,
		Sessions: []assistantwire.SessionView{{SessionID: "chat-1", MachineID: "box"}}}, nil))

	clientoptest.CheckManagerScope(t, clientoptest.Scope{
		Handler: mux, Owner: h.cfg.Token, Team: team,
		PersonalCalls: &personalCalls, TeamCalls: &teamCalls,
		ReceiptCount: func() int { return len(receiptStates(store)) },
		SwitchDefault: func() {
			requireNoError(t, h.managerStore().PutSetting(t.Context(), managerDefaultKey, team))
			h.ownersChanged()
		},
	})
}

func openGroupDelivery(t *testing.T, store *db.DB) clientoptest.DeliveryHub {
	t.Helper()
	h := newTestHub(t)
	h.store = store
	srv := serveTestBusHub(t, h)
	return clientoptest.DeliveryHub{
		Handler: srv.Config.Handler, Owner: h.cfg.Token, Devices: mirrorOf(h),
		RegisterBox: func() { registerMachine(h, newMachine(h, MachineConfig{ID: "box"})) },
		Connect: func(manager *db.DB, devices assistant.Devices) {
			dialAssistantWithStore(t, h, srv.URL, false, manager, func(o *assistant.BusOptions) { o.Devices = devices })
		},
		ManagerLink: func() (func() error, func()) {
			link := h.busConnOf(assistantwire.AssistantID)
			if link == nil {
				t.Fatal("manager link missing before rename")
			}
			return link.ws.CloseNow, func() {
				waitFor(t, "manager reconnect", func() bool { c := h.busConnOf(assistantwire.AssistantID); return c != nil && c != link })
			}
		},
	}
}

func TestConversationGroupDefiniteRefusalsOverPostgres(t *testing.T) {
	clientoptest.CheckDefiniteRefusals(t, openGroupDelivery)
}

func TestConversationGroupManagerDeliveryOverPostgres(t *testing.T) {
	clientoptest.CheckManagerDelivery(t, openGroupDelivery)
}
