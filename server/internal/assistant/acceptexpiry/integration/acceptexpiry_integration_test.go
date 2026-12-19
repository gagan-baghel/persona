package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/acceptexpiry"
	"github.com/nwverse/persona/server/internal/assistant/kernel"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type stubTodoWrites interface {
	CreateTodo(context.Context, db.TodoRow) error
	UpdateTodo(context.Context, string, *string, *string, *bool, time.Time) (*db.TodoRow, error)
	EditTodo(context.Context, string, db.TodoEdit, time.Time) (*db.TodoRow, error)
	SeeTodo(context.Context, string, *time.Time) (*db.TodoRow, error)
	AutoSeeTodo(context.Context, string, time.Time, *time.Time, time.Time) (*db.TodoRow, bool, error)
	RestoreTodo(context.Context, string, time.Time) (*db.TodoRow, error)
	SetTodoSomeday(context.Context, string, *time.Time) (*db.TodoRow, error)
	ClaimTodoReminder(context.Context, string, time.Time, time.Time) (bool, error)
	RetitleTodo(context.Context, string, string, string, time.Time) (*db.TodoRow, bool, error)
	FailTodo(context.Context, string, string, time.Time, ...*db.TodoRun) (*db.TodoRow, error)
	AutoDoneTodo(context.Context, string, string, time.Time, time.Time, func() error, ...*db.TodoRun) (*db.TodoRow, bool, error)
	RetryTodo(context.Context, string, time.Time, ...time.Time) (*db.TodoRow, *db.TodoRun, error)
	DeleteTodo(context.Context, string) error
	LinkTodoSpace(context.Context, string, string, string, time.Time, db.KeptLinks) (string, error)
	UnlinkTodoSpace(context.Context, string, string, string, db.KeptLinks) error
	RenameTodoSpace(context.Context, string, string, string, db.KeptLinks) (bool, error)
	LinkTodoAgentWithSource(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error)
	LinkTodoAgentOfDoneTask(context.Context, string, string, string, string, string, string, string, string, string, time.Time, ...*db.TodoRun) ([]string, error)
	AutoLinkUnlinkedTodoAgent(context.Context, string, string, string, string, string, string, string, string, string, time.Time, *db.TodoRun) (bool, []string, error)
	UnlinkTodoAgent(context.Context, string, string, string) error
	UpdateTodoAgentSnapshot(context.Context, string, string, string, string) error
	ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error)
	CommitTodoAnswer(context.Context, string, []db.TodoDecisionRow, map[string]any, time.Time) (*db.TodoRow, []db.TodoDecisionRow, error)
	SetTodoDecisionSupersedes(context.Context, string, string, string, time.Time) (*db.TodoDecisionRow, error)
	ReportConcern(context.Context, db.TodoDecisionRow, string) (*db.TodoRow, bool, error)
	SetTodoThread(context.Context, string, db.TodoThread, time.Time) error
	ClearTodoThread(context.Context, string, time.Time) (bool, error)
	SetTodoExternalRun(context.Context, string, assistantwire.TodoExternalRun, time.Time) (*db.TodoRow, error)
	CompareAndSetTodoExternalRun(context.Context, string, db.TodoExternalRunReview, time.Time, *db.TodoExternalRunFollowUp) (*db.TodoRow, error)
	GetTodo(context.Context, string) (*db.TodoRow, error)
	ClearTodoExternalRun(context.Context, string, time.Time) (*db.TodoRow, error)
	SetTodoSource(context.Context, string, db.TodoSource) error
	StopTodoSourceReport(context.Context, string, time.Time) (bool, error)
	PlanTodoSourceReport(context.Context, string, string, time.Time, bool, *time.Time) (bool, error)
	ClaimTodoSourceReport(context.Context, string, time.Time, int) (int, string, bool, bool, error)
	ReleaseTodoSourceReport(context.Context, string) error
	ClearTodoSourcePlan(context.Context, string) (bool, error)
	PutTodoSupervision(context.Context, db.TodoSupervisionRow) error
	ReviewTodo(context.Context, string, string, bool, time.Time, *db.TodoSupervisionRow, *db.FeedRow, db.TodoReviewGuard, func() error) (*db.TodoRow, bool, error)
	LinkTodoReviewer(context.Context, string, string, string, string, string, string, string, time.Time) error
}

type expiryTestHub struct{}

func (*expiryTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{
		Owner:     "owner",
		Locale:    "en",
		Assistant: assistantwire.Placement{MachineID: "server", Machines: []string{"server"}},
	}, nil
}

func (*expiryTestHub) DeviceCall(_ context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case assistantwire.DeviceSessionsList:
		return json.Marshal(map[string]any{"sessions": []proto.Session{}})
	case assistantwire.DeviceSessionItems:
		return json.Marshal(map[string]any{"items": []proto.Item{}})
	default:
		return json.Marshal(map[string]any{})
	}
}

func (*expiryTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*expiryTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.Marshal(map[string]any{})
}
func (*expiryTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (*expiryTestHub) Broadcast(context.Context, assistant.Broadcast) {}
func (*expiryTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (*expiryTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*expiryTestHub) Tell(string, any) error                                   { return nil }

type expiryStore struct {
	*platformtest.MemStore
	stubTodoWrites

	mu        sync.Mutex
	todoRows  []db.TodoRow
	supRows   []db.TodoSupervisionRow
	feedRows  []db.FeedRow
	decisions []db.TodoDecisionRow
}

func (s *expiryStore) ListTodos(context.Context) ([]db.TodoRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.TodoRow, len(s.todoRows))
	copy(out, s.todoRows)
	return out, nil
}
func (s *expiryStore) ListAllTodoSpaces(context.Context) ([]db.TodoSpaceRow, error) { return nil, nil }
func (s *expiryStore) ListAllTodoAgents(context.Context) ([]db.TodoAgentRow, error) { return nil, nil }
func (s *expiryStore) ListTodoSupervision(context.Context) ([]db.TodoSupervisionRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.TodoSupervisionRow, len(s.supRows))
	copy(out, s.supRows)
	return out, nil
}
func (s *expiryStore) ListTodoThreads(context.Context) (map[string]db.TodoThread, error) {
	return nil, nil
}
func (s *expiryStore) ListTodoSources(context.Context) (map[string]db.TodoSource, error) {
	return nil, nil
}
func (s *expiryStore) ListTodoDecisions(context.Context, string, bool) ([]db.TodoDecisionRow, error) {
	return nil, nil
}
func (s *expiryStore) InsertTodoDecision(_ context.Context, row db.TodoDecisionRow) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.decisions = append(s.decisions, row)
	return true, nil
}
func (s *expiryStore) OpenTaskPlans(context.Context) ([]db.TaskPlanRow, error) { return nil, nil }
func (s *expiryStore) Feed(_ context.Context, conversation string, _ time.Time, _ int) ([]db.FeedRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.FeedRow
	for _, row := range s.feedRows {
		if row.Conversation == conversation {
			out = append(out, row)
		}
	}
	return out, nil
}

type todoListResponse struct {
	Todos []struct {
		ID  string          `json:"id"`
		Ask json.RawMessage `json:"ask"`
	} `json:"todos"`
}

type feedListResponse struct {
	Items []struct {
		ID   string          `json:"id"`
		Body json.RawMessage `json:"body"`
	} `json:"items"`
}

func newExpiryFixture(t *testing.T, policy string, todos []db.TodoRow, sups []db.TodoSupervisionRow, asks map[string]any, feed []db.FeedRow) (*assistant.Service, *expiryStore) {
	t.Helper()
	ctx := context.Background()
	mem := &platformtest.MemStore{}
	off := false
	if err := mem.PutSetting(ctx, "assistant", assistant.Settings{
		MachineID:           "server",
		Main:                "conv1",
		OrchestrationPolicy: policy,
		PromptDirect:        &off,
	}); err != nil {
		t.Fatal(err)
	}
	rawAsks, err := json.Marshal(asks)
	if err != nil {
		t.Fatal(err)
	}
	mem.SetRaw("assistant.acceptance", rawAsks)
	st := &expiryStore{
		MemStore: mem,
		todoRows: todos,
		supRows:  sups,
		feedRows: feed,
	}
	svc := assistant.New(assistant.Options{
		Hub:     &expiryTestHub{},
		Store:   func() assistant.Store { return st },
		Logf:    t.Logf,
		Modules: kernel.Builtin(),
	})
	return svc, st
}

func getTodoAsks(t *testing.T, svc *assistant.Service) map[string]bool {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/todos", nil)
	req.Header.Set(assistantwire.ManagerHeader, "assistant")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp todoListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode todos: %v", err)
	}
	if len(resp.Todos) == 0 {
		t.Fatalf("GET /api/v1/todos returned 0 todos: body=%s", rec.Body.String())
	}
	hasAsk := map[string]bool{}
	for _, item := range resp.Todos {
		raw := strings.TrimSpace(string(item.Ask))
		hasAsk[item.ID] = raw != "" && raw != "null"
	}
	return hasAsk
}

func getBriefHandled(t *testing.T, svc *assistant.Service) map[string]bool {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/conversations/conv1/feed", nil)
	req.Header.Set(assistantwire.ManagerHeader, "assistant")
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/assistant/conversations/conv1/feed status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp feedListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode feed: %v", err)
	}
	out := map[string]bool{}
	for _, it := range resp.Items {
		var body struct {
			Accept []struct {
				ID      string `json:"id"`
				Handled bool   `json:"handled"`
			} `json:"accept"`
		}
		if json.Unmarshal(it.Body, &body) == nil {
			for _, row := range body.Accept {
				out[row.ID] = row.Handled
			}
		}
	}
	return out
}

func callTaskDecided(t *testing.T, svc *assistant.Service, todoID, option, said string) proto.ToolResult {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"todo_id": todoID,
		"option":  option,
		"said":    said,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc.Tool(context.Background(), assistant.ToolCall{
		Name:      "task_decided",
		Arguments: raw,
		MachineID: "server",
		SessionID: "conv1",
	})
}

func toolResultText(r proto.ToolResult) string {
	var b strings.Builder
	for _, c := range r.Content {
		b.WriteString(c.Text)
	}
	return b.String()
}

func makeExpiryScenario(now time.Time) ([]db.TodoRow, []db.TodoSupervisionRow, map[string]any, []db.FeedRow) {
	recentClosed := now.Add(-acceptexpiry.Window + 2*time.Hour)
	recentAsked := recentClosed.Add(-time.Minute)

	staleClosed := now.Add(-acceptexpiry.Window - 2*time.Hour)
	staleAsked := staleClosed.Add(-time.Minute)

	veryOldAsked := now.Add(-30 * 24 * time.Hour)

	todos := []db.TodoRow{
		{
			ID: "todo_closed_recent_verify", Title: "Closed recent verify", Origin: "conv1", Priority: "high",
			CreatedAt: recentAsked.Add(-time.Hour), UpdatedAt: recentClosed,
			DoneAt: &recentClosed, DoneBy: db.DoneByReview,
		},
		{
			ID: "todo_closed_stale_verify", Title: "Closed stale verify", Origin: "conv1", Priority: "high",
			CreatedAt: staleAsked.Add(-time.Hour), UpdatedAt: staleClosed,
			DoneAt: &staleClosed, DoneBy: db.DoneByReview,
		},
		{
			ID: "todo_closed_stale_conclusion", Title: "Closed stale conclusion", Origin: "conv1",
			CreatedAt: staleAsked.Add(-time.Hour), UpdatedAt: staleClosed,
			DoneAt: &staleClosed, DoneBy: db.DoneByReview,
		},
		{
			ID: "todo_open_user_check", Title: "Open personal verify", Origin: "conv1",
			CreatedAt: veryOldAsked.Add(-time.Hour), UpdatedAt: veryOldAsked,
		},
		{
			ID: "todo_open_decision", Title: "Open pending decision", Origin: "conv1",
			CreatedAt: veryOldAsked.Add(-time.Hour), UpdatedAt: veryOldAsked,
		},
	}

	sups := []db.TodoSupervisionRow{
		{
			TodoID: "todo_closed_recent_verify", Supervisor: "conv1", State: "accepted",
			UpdatedAt: recentClosed,
			Reviews:   json.RawMessage(`[{"at":"` + recentClosed.Format(time.RFC3339Nano) + `","verdict":"accepted","note":"shipped"}]`),
		},
		{
			TodoID: "todo_closed_stale_verify", Supervisor: "conv1", State: "accepted",
			UpdatedAt: staleClosed,
			Reviews:   json.RawMessage(`[{"at":"` + staleClosed.Format(time.RFC3339Nano) + `","verdict":"accepted","note":"shipped"}]`),
		},
		{
			TodoID: "todo_closed_stale_conclusion", Supervisor: "conv1", State: "accepted",
			UpdatedAt: staleClosed,
			Reviews:   json.RawMessage(`[{"at":"` + staleClosed.Format(time.RFC3339Nano) + `","verdict":"accepted","note":"done"}]`),
		},
		{
			TodoID: "todo_open_user_check", Supervisor: "conv1", State: "user_check",
			UpdatedAt: veryOldAsked,
			Reviews:   json.RawMessage(`[{"at":"` + veryOldAsked.Format(time.RFC3339Nano) + `","verdict":"accepted","user_check":true,"note":"please try"}]`),
		},
		{
			TodoID: "todo_open_decision", Supervisor: "conv1", State: "needs_user",
			UpdatedAt: veryOldAsked,
			Reviews:   json.RawMessage(`[{"at":"` + veryOldAsked.Format(time.RFC3339Nano) + `","verdict":"needs_user","headline":"Ship now?"}]`),
		},
	}

	asks := map[string]any{
		"todo_closed_recent_verify": map[string]any{
			"asked_at": recentAsked.Format(time.RFC3339Nano),
			"changed":  "shipped recent feature",
		},
		"todo_closed_stale_verify": map[string]any{
			"asked_at": staleAsked.Format(time.RFC3339Nano),
			"changed":  "shipped stale feature",
		},
		"todo_closed_stale_conclusion": map[string]any{
			"asked_at":   staleAsked.Format(time.RFC3339Nano),
			"conclusion": true,
			"outcome":    "done",
			"headline":   "finished stale task",
		},
		"todo_open_user_check": map[string]any{
			"asked_at": veryOldAsked.Format(time.RFC3339Nano),
			"changed":  "needs personal check",
		},
		"todo_open_decision": map[string]any{
			"asked_at":   veryOldAsked.Format(time.RFC3339Nano),
			"conclusion": true,
			"outcome":    "decide",
			"headline":   "Ship now?",
			"reason":     "Needs owner approval",
			"why_owner":  "irreversible",
			"recommend":  "Ship",
			"options": []map[string]any{
				{"label": "Ship", "leads_to": "Releases it."},
				{"label": "Hold", "leads_to": "Keeps waiting."},
			},
		},
	}

	briefBody, _ := json.Marshal(map[string]any{
		"accept": []map[string]any{
			{"id": "todo_closed_recent_verify", "asked_at": recentAsked.Format(time.RFC3339Nano)},
			{"id": "todo_closed_stale_verify", "asked_at": staleAsked.Format(time.RFC3339Nano)},
			{"id": "todo_closed_stale_conclusion", "asked_at": staleAsked.Format(time.RFC3339Nano)},
			{"id": "todo_open_user_check", "asked_at": veryOldAsked.Format(time.RFC3339Nano)},
			{"id": "todo_open_decision", "asked_at": veryOldAsked.Format(time.RFC3339Nano)},
		},
	})
	feed := []db.FeedRow{{
		ID:           "feed_brief_1",
		Conversation: "conv1",
		At:           now.Add(-time.Hour),
		Kind:         "brief",
		Body:         briefBody,
	}}
	return todos, sups, asks, feed
}

func TestAutonomousRetiresOnlyStaleClosedRoundsAndPreservesOpenAndRecent(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	todos, sups, asks, feed := makeExpiryScenario(now)
	svc, st := newExpiryFixture(t, settings.OrchestrationAutonomous, todos, sups, asks, feed)

	// 1. GET /api/v1/todos: stale closed rounds retire; recent closed, open user_check, and open decision stay.
	gotAsks := getTodoAsks(t, svc)
	wantAsks := map[string]bool{
		"todo_closed_recent_verify":    true,
		"todo_closed_stale_verify":     false,
		"todo_closed_stale_conclusion": false,
		"todo_open_user_check":         true,
		"todo_open_decision":           true,
	}
	for id, want := range wantAsks {
		if gotAsks[id] != want {
			t.Errorf("autonomous GET /api/v1/todos ask[%s] = %v, want %v", id, gotAsks[id], want)
		}
	}

	// 2. GET /api/v1/feed (briefing): stale closed rows are marked handled; recent and open rows stay open.
	gotHandled := getBriefHandled(t, svc)
	for id, wantWaiting := range wantAsks {
		if gotHandled[id] != !wantWaiting {
			t.Errorf("autonomous briefing handled[%s] = %v, want %v", id, gotHandled[id], !wantWaiting)
		}
	}

	// 3. task_decided:
	// - stale closed verify is already retired -> refused even on Pass
	if res := callTaskDecided(t, svc, "todo_closed_stale_verify", "Pass", "Looks good"); !res.IsError {
		t.Fatalf("autonomous task_decided settled retired closed round: %s", toolResultText(res))
	}
	// - recent closed verify: non-Pass is refused, explicit Pass settles it
	if res := callTaskDecided(t, svc, "todo_closed_recent_verify", "Fix it", "Fix it"); !res.IsError {
		t.Fatalf("autonomous task_decided accepted non-pass option: %s", toolResultText(res))
	}
	if res := callTaskDecided(t, svc, "todo_closed_recent_verify", "Pass", "Looks good"); res.IsError {
		t.Fatalf("autonomous task_decided refused valid Pass on recent closed round: %s", toolResultText(res))
	}
	if afterPass := getTodoAsks(t, svc); afterPass["todo_closed_recent_verify"] {
		t.Fatalf("recent closed round still has ask after task_decided Pass")
	}

	// 4. Snapshot (Service.Context): drops stale closed rounds from the snapshot and persisted book, while keeping
	// open user_check and open decision intact.
	ctxRes := svc.Context(context.Background(), assistant.ContextParams{
		MachineID: "server",
		SessionID: "conv1",
	})
	if strings.Contains(ctxRes.Text, "Closed stale verify") || strings.Contains(ctxRes.Text, "Closed stale conclusion") {
		t.Fatalf("autonomous snapshot still includes retired closed tasks:\n%s", ctxRes.Text)
	}
	if !strings.Contains(ctxRes.Text, "Open personal verify") {
		t.Fatalf("autonomous snapshot dropped open user_check:\n%s", ctxRes.Text)
	}
	rawBook, ok := st.MemStore.Raw("assistant.acceptance")
	if !ok {
		t.Fatalf("missing assistant.acceptance in store")
	}
	var persisted map[string]json.RawMessage
	if err := json.Unmarshal(rawBook, &persisted); err != nil {
		t.Fatalf("decode acceptance book: %v", err)
	}
	if _, ok := persisted["todo_closed_stale_verify"]; ok {
		t.Errorf("retired stale verify remained in assistant.acceptance after autonomous snapshot")
	}
	if _, ok := persisted["todo_closed_stale_conclusion"]; ok {
		t.Errorf("retired stale conclusion remained in assistant.acceptance after autonomous snapshot")
	}
	if _, ok := persisted["todo_open_user_check"]; !ok {
		t.Errorf("open user_check was dropped from assistant.acceptance")
	}
	if _, ok := persisted["todo_open_decision"]; !ok {
		t.Errorf("open decision was dropped from assistant.acceptance")
	}
}

func TestDefaultModesNeverRetireClosedRoundsPastWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy string
	}{
		{"guided", settings.OrchestrationGuided},
		{"empty_default", ""},
		{"legacy_model_led", settings.LegacyOrchestrationModelLed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Microsecond)
			todos, sups, asks, feed := makeExpiryScenario(now)
			svc, st := newExpiryFixture(t, tc.policy, todos, sups, asks, feed)

			// 1. GET /api/v1/todos: ALL 5 rounds stay waiting, including >7d closed tasks.
			gotAsks := getTodoAsks(t, svc)
			for _, id := range []string{
				"todo_closed_recent_verify",
				"todo_closed_stale_verify",
				"todo_closed_stale_conclusion",
				"todo_open_user_check",
				"todo_open_decision",
			} {
				if !gotAsks[id] {
					t.Errorf("%s GET /api/v1/todos retired ask[%s], want preserved", tc.name, id)
				}
			}

			// 2. GET /api/v1/feed: none of the >7d closed rounds are marked handled.
			gotHandled := getBriefHandled(t, svc)
			for _, id := range []string{"todo_closed_stale_verify", "todo_closed_stale_conclusion"} {
				if gotHandled[id] {
					t.Errorf("%s briefing marked stale closed round %s handled, want waiting", tc.name, id)
				}
			}

			// 3. Snapshot (Service.Context): keeps >7d closed rounds in the snapshot and persisted book.
			ctxRes := svc.Context(context.Background(), assistant.ContextParams{
				MachineID: "server",
				SessionID: "conv1",
			})
			if !strings.Contains(ctxRes.Text, "Closed stale verify") {
				t.Fatalf("%s snapshot dropped >7d closed verify:\n%s", tc.name, ctxRes.Text)
			}
			rawBook, ok := st.MemStore.Raw("assistant.acceptance")
			if !ok {
				t.Fatalf("missing assistant.acceptance in store")
			}
			var persisted map[string]json.RawMessage
			if err := json.Unmarshal(rawBook, &persisted); err != nil {
				t.Fatalf("decode acceptance book: %v", err)
			}
			for _, id := range []string{"todo_closed_stale_verify", "todo_closed_stale_conclusion"} {
				if _, ok := persisted[id]; !ok {
					t.Errorf("%s snapshot deleted %s from assistant.acceptance, want preserved", tc.name, id)
				}
			}

			// 4. task_decided: explicit Pass still settles >7d closed verify under default mode.
			if res := callTaskDecided(t, svc, "todo_closed_stale_verify", "Pass", "Confirmed"); res.IsError {
				t.Fatalf("%s task_decided refused Pass on >7d closed round: %s", tc.name, toolResultText(res))
			}
		})
	}
}
