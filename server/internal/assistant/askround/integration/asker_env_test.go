package integration_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistant/todo/statestore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// askerHub is the assistant's hub in these tests: one machine ("server") with the conversations the tests name, the
// messages the assistant sends recorded, and the cards each snapshot published, so a test answers them by id as the
// apps do (assistant.Action).
type askerHub struct {
	mu       sync.Mutex
	sessions map[string][]proto.Session
	sends    []recordedSend
	cards    chan proto.Interaction
	seenCard map[string]bool
	gets     map[string]int // session.get calls by session id
}

type recordedSend struct {
	SessionID string
	Text      string
}

func newAskerHub(sessions ...proto.Session) *askerHub {
	return &askerHub{
		sessions: map[string][]proto.Session{"server": sessions},
		cards:    make(chan proto.Interaction, 16),
		seenCard: map[string]bool{},
		gets:     map[string]int{},
	}
}

func (h *askerHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Owner: "owner", Assistant: assistant.Placement{MachineID: "server"}}, nil
}

func (h *askerHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch call.Method {
	case assistant.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": slices.Clone(h.sessions[call.Device])})
	case assistant.DeviceSessionGet:
		var in struct {
			SessionID string `json:"session_id"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.gets[in.SessionID]++
		for _, s := range h.sessions[call.Device] {
			if s.SessionID == in.SessionID {
				return json.Marshal(map[string]any{"session": s, "ok": true})
			}
		}
		return json.Marshal(map[string]any{"ok": false})
	case assistant.DeviceSessionItems:
		return json.Marshal(map[string]any{"items": []proto.Item{}})
	case assistant.DeviceSessionSend, assistantwire.DeviceAssistantSend:
		var in struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.sends = append(h.sends, recordedSend{SessionID: in.SessionID, Text: in.Text})
		return json.Marshal(map[string]any{"ok": true})
	}
	return json.RawMessage(`{}`), nil
}

func (*askerHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*askerHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (*askerHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*askerHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*askerHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*askerHub) Tell(string, any) error                                   { return nil }

// Snapshot records every card the assistant publishes so a test can answer it the way the apps do.
func (h *askerHub) Snapshot(_ context.Context, snap assistant.Snapshot) (assistant.SnapshotResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ix := range snap.Interactions {
		if ix.ID == "" || h.seenCard[ix.ID] {
			continue
		}
		h.seenCard[ix.ID] = true
		select {
		case h.cards <- ix:
		default:
		}
	}
	return assistant.SnapshotResult{}, nil
}

// sessionGets is how many session.get calls named conversation id, as the relay's target lookup makes.
func (h *askerHub) sessionGets(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gets[id]
}

// restoreSession puts s back among the machine's sessions, as a conversation that came back.
func (h *askerHub) restoreSession(s proto.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions["server"] = append(h.sessions["server"], s)
}

// dropSession removes conversation id from the machine's sessions, as a conversation that ended.
func (h *askerHub) dropSession(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var kept []proto.Session
	for _, s := range h.sessions["server"] {
		if s.SessionID != id {
			kept = append(kept, s)
		}
	}
	h.sessions["server"] = kept
}

// told are the texts sent into conversation id, in order.
func (h *askerHub) told(id string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []string
	for _, s := range h.sends {
		if s.SessionID == id {
			out = append(out, s.Text)
		}
	}
	return out
}

// nextCard waits for the next published card.
func (h *askerHub) nextCard(t *testing.T) proto.Interaction {
	t.Helper()
	select {
	case ix := <-h.cards:
		return ix
	case <-time.After(10 * time.Second):
		t.Fatal("no card was published")
		return proto.Interaction{}
	}
}

// askerEnv is the assistant on askerHub with the main conversation m1 and the asking conversation c1x1x1 on server.
type askerEnv struct {
	t   *testing.T
	s   *assistant.Service
	hub *askerHub
	st  assistant.Store
}

func newAskerEnv(t *testing.T) *askerEnv {
	t.Helper()
	return newAskerEnvOn(t, &platformtest.MemStore{})
}

// newAskerEnvOn is newAskerEnv with st as the store.
func newAskerEnvOn(t *testing.T, st assistant.Store) *askerEnv {
	t.Helper()
	hub := newAskerHub(
		proto.Session{SessionID: "m1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		proto.Session{SessionID: "c1x1x1", MachineID: "server", Title: "Release chat", Assistant: true, Status: proto.StatusIdle},
	)
	lg := &testLog{t: t}
	t.Cleanup(lg.stop)
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    lg.logf,
	})
	return &askerEnv{t: t, s: s, hub: hub, st: st}
}

// testLog is t.Logf only while its test runs: the Service's background timers may log after it, and a Logf from
// another goroutine once the test completed fails the run.
type testLog struct {
	t    *testing.T
	mu   sync.Mutex
	done bool
}

func (l *testLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done {
		l.t.Logf(format, args...)
	}
}

func (l *testLog) stop() {
	l.mu.Lock()
	l.done = true
	l.mu.Unlock()
}

// again is a second assistant on the same store, as after a restart.
func (e *askerEnv) again() *askerEnv {
	e.t.Helper()
	return newAskerEnvOn(e.t, e.st)
}

// newAskerDBEnv is newAskerEnv on the run's own database (dbtest), for what must outlive the assistant (the engagement
// record, the decisions' ledger); it skips without PERSONA_TEST_DATABASE_URL, as the root's database tests do.
func newAskerDBEnv(t *testing.T) *askerEnv {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	database, err := db.Open(context.Background(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	database.UseTodoState(statestore.Machine{})
	if err := database.TruncateForTest(context.Background()); err != nil {
		t.Fatal(err)
	}
	return newAskerEnvOn(t, repositorystore.New(database))
}

// expire asks ask_user from c1x1x1 with args and expires its card unanswered, as the hub does at its deadline; the
// to-do the question became is returned with the tool's result.
func (e *askerEnv) expire(args string) (proto.Interaction, string) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		res := e.s.Tool(ctx, assistant.ToolCall{Name: "ask_user", MachineID: "server", SessionID: "c1x1x1", Arguments: json.RawMessage(args)})
		text := ""
		if len(res.Content) > 0 {
			text = res.Content[0].Text
		}
		done <- text
	}()
	ix := e.hub.nextCard(e.t)
	if ix.ToolName != "ask_user" {
		e.t.Fatalf("published card %q, want ask_user", ix.ToolName)
	}
	raw, _ := json.Marshal(proto.Resolution{Dismiss: true, Reason: proto.DismissedExpired})
	if _, err := e.s.Action(ctx, assistant.Action{Op: "answer", InteractionID: ix.ID, Answer: raw}); err != nil {
		e.t.Fatal(err)
	}
	select {
	case text := <-done:
		return ix, text
	case <-ctx.Done():
		e.t.Fatal("ask_user did not return after its card expired")
		return ix, ""
	}
}

// closeTodo closes to-do id from conversation self with todo_complete, as an Agent does, and returns the tool's text.
func (e *askerEnv) closeTodo(self, id string) string {
	e.t.Helper()
	res := e.s.Tool(context.Background(), assistant.ToolCall{Name: "todo_complete", MachineID: "server", SessionID: self,
		Arguments: json.RawMessage(`{"id":"` + id + `"}`)})
	if res.IsError || len(res.Content) == 0 {
		e.t.Fatalf("todo_complete(%s) from %s failed: %+v", id, self, res)
	}
	return res.Content[0].Text
}

// snapshot is the live context snapshot the asking conversation c1x1x1 (or self) starts its turn with. The service
// caches the live snapshot for 45s (snapshotFresh), which is longer than a test: ProfileChanged, which the hub sends
// when the profile changed, drops it so each read is fresh.
func (e *askerEnv) snapshot(self string) string {
	e.t.Helper()
	e.s.ProfileChanged(context.Background())
	return e.s.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: self}).Text
}

// waitFor polls until cond holds, failing the test after a timeout.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) { // sleep-ok: a test poll interval
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// askTodoID is the to-do id the question interaction became, by the package's own convention.
func askTodoID(ix proto.Interaction) string { return "todo_ask_" + strings.TrimPrefix(ix.ID, "ix_") }
