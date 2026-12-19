package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

// roundsStore is an in-memory assistant.Store plus the root todoStore surface the timeline read asserts. It seeds
// one task row and the feed rows the rounds are derived from; every other durable surface is empty.
type roundsStore struct {
	*platformtest.MemStore
	mu    sync.Mutex
	todos []db.TodoRow
	feed  []db.FeedRow
}

func newRoundsStore() *roundsStore { return &roundsStore{MemStore: &platformtest.MemStore{}} }

func (s *roundsStore) ListTodos(context.Context) ([]db.TodoRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]db.TodoRow(nil), s.todos...), nil
}
func (s *roundsStore) ListAllTodoSpaces(context.Context) ([]db.TodoSpaceRow, error) { return nil, nil }
func (s *roundsStore) ListAllTodoAgents(context.Context) ([]db.TodoAgentRow, error) { return nil, nil }
func (s *roundsStore) ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error) {
	return nil, nil
}
func (s *roundsStore) FeedByRef(_ context.Context, ref string, kinds []string, _ int) ([]db.FeedRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.FeedRow, 0, len(s.feed))
	for _, f := range s.feed {
		if f.Ref == ref && (len(kinds) == 0 || slices.Contains(kinds, f.Kind)) {
			out = append(out, f)
		}
	}
	return out, nil
}

// The remaining todoStore methods are not exercised by the read routes; the interface assertion inside the Service
// still needs the full method set, so they return zero values.
func (s *roundsStore) CreateTodo(context.Context, db.TodoRow) error { return nil }
func (s *roundsStore) UpdateTodo(context.Context, string, *string, *string, *bool, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) EditTodo(context.Context, string, db.TodoEdit, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) SeeTodo(context.Context, string, *time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) AutoSeeTodo(context.Context, string, time.Time, *time.Time, time.Time) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *roundsStore) RestoreTodo(context.Context, string, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) SetTodoSomeday(context.Context, string, *time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) ClaimTodoReminder(context.Context, string, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (s *roundsStore) RetitleTodo(context.Context, string, string, string, time.Time) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *roundsStore) FailTodo(context.Context, string, string, time.Time, ...*db.TodoRun) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) AutoDoneTodo(context.Context, string, string, time.Time, time.Time, func() error, ...*db.TodoRun) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *roundsStore) RetryTodo(context.Context, string, time.Time, ...time.Time) (*db.TodoRow, *db.TodoRun, error) {
	return nil, nil, nil
}
func (s *roundsStore) DeleteTodo(context.Context, string) error { return nil }
func (s *roundsStore) LinkTodoSpace(context.Context, string, string, string, time.Time, db.KeptLinks) (string, error) {
	return "", nil
}
func (s *roundsStore) UnlinkTodoSpace(context.Context, string, string, string, db.KeptLinks) error {
	return nil
}
func (s *roundsStore) RenameTodoSpace(context.Context, string, string, string, db.KeptLinks) (bool, error) {
	return false, nil
}
func (s *roundsStore) LinkTodoAgentWithSource(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error) {
	return nil, nil
}
func (s *roundsStore) LinkTodoAgentOfDoneTask(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error) {
	return nil, nil
}
func (s *roundsStore) AutoLinkUnlinkedTodoAgent(context.Context, string, string, string, string, string, string, string, string, string, time.Time, *db.TodoRun) (bool, []string, error) {
	return false, nil, nil
}
func (s *roundsStore) UnlinkTodoAgent(context.Context, string, string, string) error { return nil }
func (s *roundsStore) UpdateTodoAgentSnapshot(context.Context, string, string, string, string) error {
	return nil
}
func (s *roundsStore) InsertTodoDecision(context.Context, db.TodoDecisionRow) (bool, error) {
	return false, nil
}
func (s *roundsStore) CommitTodoAnswer(context.Context, string, []db.TodoDecisionRow, map[string]any, time.Time) (*db.TodoRow, []db.TodoDecisionRow, error) {
	return nil, nil, nil
}
func (s *roundsStore) SetTodoDecisionSupersedes(context.Context, string, string, string, time.Time) (*db.TodoDecisionRow, error) {
	return nil, nil
}
func (s *roundsStore) ReportConcern(context.Context, db.TodoDecisionRow, string) (*db.TodoRow, bool, error) {
	return nil, false, nil
}
func (s *roundsStore) ListTodoThreads(context.Context) (map[string]db.TodoThread, error) {
	return map[string]db.TodoThread{}, nil
}
func (s *roundsStore) SetTodoThread(context.Context, string, db.TodoThread, time.Time) error {
	return nil
}
func (s *roundsStore) ClearTodoThread(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (s *roundsStore) SetTodoExternalRun(context.Context, string, assistantwire.TodoExternalRun, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) CompareAndSetTodoExternalRun(context.Context, string, db.TodoExternalRunReview, time.Time, *db.TodoExternalRunFollowUp) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) GetTodo(context.Context, string) (*db.TodoRow, error) { return nil, nil }
func (s *roundsStore) ClearTodoExternalRun(context.Context, string, time.Time) (*db.TodoRow, error) {
	return nil, nil
}
func (s *roundsStore) ListTodoSources(context.Context) (map[string]db.TodoSource, error) {
	return map[string]db.TodoSource{}, nil
}
func (s *roundsStore) SetTodoSource(context.Context, string, db.TodoSource) error { return nil }
func (s *roundsStore) StopTodoSourceReport(context.Context, string, time.Time) (bool, error) {
	return false, nil
}
func (s *roundsStore) PlanTodoSourceReport(context.Context, string, string, time.Time, bool, *time.Time) (bool, error) {
	return false, nil
}
func (s *roundsStore) ClaimTodoSourceReport(context.Context, string, time.Time, int) (int, string, bool, bool, error) {
	return 0, "", false, false, nil
}
func (s *roundsStore) ReleaseTodoSourceReport(context.Context, string) error     { return nil }
func (s *roundsStore) ClearTodoSourcePlan(context.Context, string) (bool, error) { return false, nil }

// roundsHub is the minimal assistant.Hub the Service needs to construct.
type roundsHub struct{}

func (roundsHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Locale: "en", Assistant: assistantwire.Placement{MachineID: "server"}}, nil
}
func (roundsHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (roundsHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (roundsHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}
func (roundsHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (roundsHub) Broadcast(context.Context, assistantwire.Broadcast) {}
func (roundsHub) Snapshot(context.Context, assistantwire.Snapshot) (assistantwire.SnapshotResult, error) {
	return assistantwire.SnapshotResult{}, nil
}
func (roundsHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (roundsHub) Tell(string, any) error                                   { return nil }

func newRoundsService(t *testing.T, st *roundsStore) *assistant.Service {
	t.Helper()
	svc := assistant.New(assistant.Options{
		ID:      assistantwire.AssistantID,
		Hub:     roundsHub{},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	t.Cleanup(func() {})
	return svc
}

func serve(svc *assistant.Service, method, target, role string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	svc.ServeHTTP(w, r)
	return w
}

func seedRoundsTask(t *testing.T, st *roundsStore) {
	t.Helper()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	st.todos = []db.TodoRow{
		{ID: "t1", Title: "Prune the hedge", CreatedAt: now, UpdatedAt: now},
		{ID: "empty", Title: "Blank", CreatedAt: now, UpdatedAt: now},
	}
	// Feed rows are newest first as FeedByRef returns them; each routed instruction starts a round.
	texts := []string{"third instruction", "second instruction", "first instruction"}
	st.feed = make([]db.FeedRow, 0, len(texts))
	for i, text := range texts {
		body, _ := json.Marshal(map[string]string{"text": text, "machine_id": "server", "session_id": "s1"})
		st.feed = append(st.feed, db.FeedRow{
			ID: "f" + string(rune('1'+i)), Conversation: "conv1", At: now.Add(time.Duration(3-i) * time.Minute),
			Kind: "routed", Ref: "t1", Body: body,
		})
	}
}

// The canonical /tasks/{id}/rounds route pages the same {rounds,more} contract as /todos/{id}/timeline, and the
// lifecycle /tasks/{id}/timeline keeps returning {id,manager,events} instead of rounds.
func TestTaskRoundsHTTPContract(t *testing.T) {
	st := newRoundsStore()
	seedRoundsTask(t, st)
	svc := newRoundsService(t, st)

	var rounds assistantwire.TaskRounds
	w := serve(svc, http.MethodGet, "/api/v1/tasks/t1/rounds", "")
	if w.Code != http.StatusOK {
		t.Fatalf("rounds: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rounds); err != nil {
		t.Fatal(err)
	}
	if len(rounds.Rounds) == 0 {
		t.Fatal("expected derived rounds, got none")
	}

	// The legacy twin answers the identical shape with the same rounds.
	var legacy assistantwire.TodoTimeline
	w = serve(svc, http.MethodGet, "/api/v1/todos/t1/timeline?limit=100", "")
	if w.Code != http.StatusOK {
		t.Fatalf("legacy timeline: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Rounds) != len(rounds.Rounds) {
		t.Fatalf("legacy rounds %d vs task rounds %d", len(legacy.Rounds), len(rounds.Rounds))
	}

	// The lifecycle timeline is still the event stream, not the round page.
	w = serve(svc, http.MethodGet, "/api/v1/tasks/t1/timeline", "")
	if w.Code != http.StatusOK {
		t.Fatalf("lifecycle timeline: %d %s", w.Code, w.Body.String())
	}
	var lifecycle assistantwire.TaskTimeline
	if err := json.Unmarshal(w.Body.Bytes(), &lifecycle); err != nil {
		t.Fatal(err)
	}
	if lifecycle.ID != "t1" || lifecycle.Manager != assistantwire.AssistantID || lifecycle.Events == nil {
		t.Fatalf("lifecycle timeline degraded: %+v", lifecycle)
	}
}

func TestTaskRoundsPaginationCursorEmptyAndErrors(t *testing.T) {
	st := newRoundsStore()
	seedRoundsTask(t, st)
	svc := newRoundsService(t, st)

	first := serve(svc, http.MethodGet, "/api/v1/tasks/t1/rounds?limit=2", "")
	if first.Code != http.StatusOK {
		t.Fatalf("first page: %d %s", first.Code, first.Body.String())
	}
	var page assistantwire.TaskRounds
	if err := json.Unmarshal(first.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Rounds) != 2 || !page.More {
		t.Fatalf("limit=2 page = %d rounds more=%v", len(page.Rounds), page.More)
	}
	cursor := page.Rounds[0].ID
	second := serve(svc, http.MethodGet, "/api/v1/tasks/t1/rounds?limit=2&before="+cursor, "")
	if second.Code != http.StatusOK {
		t.Fatalf("cursor page: %d %s", second.Code, second.Body.String())
	}
	var older assistantwire.TaskRounds
	if err := json.Unmarshal(second.Body.Bytes(), &older); err != nil {
		t.Fatal(err)
	}
	for _, r := range older.Rounds {
		if r.ID == cursor {
			t.Fatalf("cursor round %s repeated in older page", cursor)
		}
	}

	// An unknown cursor is the route's 409 round_not_found.
	w := serve(svc, http.MethodGet, "/api/v1/tasks/t1/rounds?before=does-not-exist", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("bad cursor: %d %s", w.Code, w.Body.String())
	}
	var coded struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &coded)
	if coded.Code != "round_not_found" {
		t.Fatalf("bad cursor code = %q", coded.Code)
	}

	// Unknown task: the /tasks family answers task_not_found (the /todos twin keeps todo_not_found).
	w = serve(svc, http.MethodGet, "/api/v1/tasks/missing/rounds", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing task rounds: %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &coded)
	if coded.Code != assistantwire.CodeTaskNotFound {
		t.Fatalf("tasks 404 code = %q, want %s", coded.Code, assistantwire.CodeTaskNotFound)
	}
	w = serve(svc, http.MethodGet, "/api/v1/todos/missing/timeline", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing todo timeline: %d", w.Code)
	}
	_ = json.Unmarshal(w.Body.Bytes(), &coded)
	if coded.Code != "todo_not_found" {
		t.Fatalf("todos 404 code = %q, want todo_not_found", coded.Code)
	}

	// A task with no history answers an empty (non-nil) rounds array, not an error (seeded before the Service load).
	w = serve(svc, http.MethodGet, "/api/v1/tasks/empty/rounds", "")
	if w.Code != http.StatusOK {
		t.Fatalf("empty rounds: %d %s", w.Code, w.Body.String())
	}
	var empty map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if string(empty["rounds"]) != "[]" {
		t.Fatalf("empty rounds must be [], got %s", empty["rounds"])
	}
}
