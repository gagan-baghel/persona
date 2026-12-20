package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

// legacyFindingsStore adds Done handling to dispositionTestStore so todo_complete
// and PATCH /api/v1/todos/{id} persist closure without Postgres.
type legacyFindingsStore struct {
	*dispositionTestStore
	pipelines map[string]db.TodoRolePipelineRow
}

func (s *legacyFindingsStore) AutoSeeTodo(_ context.Context, id string, _ time.Time, _ *time.Time, at time.Time) (*db.TodoRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.todos[id]
	if !ok {
		return nil, false, nil
	}
	cur.SeenAt = &at
	s.todos[id] = cur
	cp := cur
	return &cp, true, nil
}

func (s *legacyFindingsStore) DeleteTodo(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.todos[id]; !ok {
		return db.ErrTodoNotFound
	}
	delete(s.todos, id)
	delete(s.sups, id)
	delete(s.pipelines, id)
	return nil
}

func (s *legacyFindingsStore) TodoRolePipeline(_ context.Context, todoID string) (*db.TodoRolePipelineRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.pipelines[todoID]
	if !ok {
		return nil, db.ErrTodoRolePipelineNotFound
	}
	cp := row
	cp.Pipeline = append(json.RawMessage(nil), row.Pipeline...)
	return &cp, nil
}

func (s *legacyFindingsStore) TodoRolePipelines(_ context.Context, todoIDs []string) ([]*db.TodoRolePipelineRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*db.TodoRolePipelineRow, 0, len(todoIDs))
	for _, id := range todoIDs {
		row, ok := s.pipelines[id]
		if !ok {
			continue
		}
		cp := row
		cp.Pipeline = append(json.RawMessage(nil), row.Pipeline...)
		out = append(out, &cp)
	}
	return out, nil
}

func (s *legacyFindingsStore) PutTodoRolePipeline(_ context.Context, todoID string, pipeline json.RawMessage, expectedRevision int64, at time.Time) (*db.TodoRolePipelineRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pipelines == nil {
		s.pipelines = map[string]db.TodoRolePipelineRow{}
	}
	cur, exists := s.pipelines[todoID]
	if expectedRevision == 0 && exists || expectedRevision != 0 && (!exists || cur.Revision != expectedRevision) {
		return nil, db.ErrTodoRolePipelineConflict
	}
	next := db.TodoRolePipelineRow{
		TodoID:    todoID,
		Pipeline:  append(json.RawMessage(nil), pipeline...),
		Revision:  expectedRevision + 1,
		UpdatedAt: at,
	}
	s.pipelines[todoID] = next
	cp := next
	cp.Pipeline = append(json.RawMessage(nil), next.Pipeline...)
	return &cp, nil
}

func (s *legacyFindingsStore) DeleteTodoRolePipeline(_ context.Context, todoID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pipelines, todoID)
	return nil
}

func (s *legacyFindingsStore) ReleaseTodoAgent(_ context.Context, todoID, machineID, sessionID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.agents {
		if s.agents[i].TodoID == todoID && s.agents[i].MachineID == machineID && s.agents[i].SessionID == sessionID && s.agents[i].ReleasedAt == nil {
			s.agents[i].ReleasedAt = &at
		}
	}
	return nil
}

func (s *legacyFindingsStore) EditTodo(ctx context.Context, id string, e db.TodoEdit, updatedAt time.Time) (*db.TodoRow, error) {
	row, err := s.dispositionTestStore.EditTodo(ctx, id, e, updatedAt)
	if err != nil {
		return nil, err
	}
	if e.Done != nil {
		s.mu.Lock()
		cur := s.todos[id]
		if *e.Done {
			at := updatedAt
			cur.DoneAt = &at
			cur.DoneBy = ""
		} else {
			cur.DoneAt = nil
			cur.DoneBy = ""
		}
		s.todos[id] = cur
		cp := cur
		s.mu.Unlock()
		return &cp, nil
	}
	return row, nil
}

type legacyFindingsDevices struct {
	*devices.Devices
	hub *readonlyFollowupHub
}

func (d *legacyFindingsDevices) Has(id string) bool         { return id == "box" || id == "server" }
func (d *legacyFindingsDevices) Canonical(id string) string { return id }
func (d *legacyFindingsDevices) Summary(id string) (devices.Summary, bool) {
	if !d.Has(id) {
		return devices.Summary{}, false
	}
	return devices.Summary{ID: id, Name: id, Online: true, Reachable: true}, true
}
func (d *legacyFindingsDevices) List() []devices.Summary {
	return []devices.Summary{
		{ID: "server", Name: "Server", Online: true, Reachable: true},
		{ID: "box", Name: "Box", Online: true, Reachable: true},
	}
}
func (d *legacyFindingsDevices) ConnectedNodeIDs() []string { return []string{"server", "box"} }
func (d *legacyFindingsDevices) Shown(id string) (devices.Shown, bool) {
	return devices.Shown{Listed: d.Has(id)}, d.Has(id)
}
func (d *legacyFindingsDevices) Sessions(id string) ([]proto.Session, bool) {
	if !d.Has(id) {
		return nil, false
	}
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	return append([]proto.Session(nil), d.hub.sessions[id]...), true
}
func (d *legacyFindingsDevices) Session(id, sid string) (proto.Session, bool) {
	if !d.Has(id) {
		return proto.Session{}, false
	}
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	for _, sess := range d.hub.sessions[id] {
		if sess.SessionID == sid {
			return sess, true
		}
	}
	return proto.Session{}, false
}
func (d *legacyFindingsDevices) Call(ctx context.Context, id, method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	return d.hub.DeviceCall(ctx, assistant.DeviceCall{Device: id, Method: method, Params: raw})
}

func newLegacyFindingsFixture(t *testing.T) (*dispositionFixture, *legacyFindingsStore) {
	t.Helper()
	store := &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()}
	fx := newDispositionFixture(t)
	fx.s = assistant.New(assistant.Options{
		Hub:     fx.hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: fx.hub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	if err := store.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id":   "server",
		"main":         "conv1",
		"tasks_kernel": true,
	}); err != nil {
		t.Fatal(err)
	}
	return fx, store
}

type legacyDeleteApprovalHub struct {
	*readonlyFollowupHub
	cards chan []proto.Interaction
}

func (h *legacyDeleteApprovalHub) Snapshot(_ context.Context, s assistant.Snapshot) (assistant.SnapshotResult, error) {
	if len(s.Interactions) > 0 {
		copied := append([]proto.Interaction(nil), s.Interactions...)
		select {
		case h.cards <- copied:
		default:
		}
	}
	return assistant.SnapshotResult{}, nil
}

func newLegacyDeleteFixture(t *testing.T) (*dispositionFixture, *legacyDeleteApprovalHub, *legacyFindingsStore) {
	t.Helper()
	store := &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()}
	fx := newDispositionFixture(t)
	hub := &legacyDeleteApprovalHub{
		readonlyFollowupHub: fx.hub,
		cards:               make(chan []proto.Interaction, 16),
	}
	fx.s = assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return store },
		Logf:  func(string, ...any) {},
	})
	if err := store.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id":   "server",
		"main":         "conv1",
		"tasks_kernel": true,
	}); err != nil {
		t.Fatal(err)
	}
	return fx, hub, store
}

func callTodoDeleteApproved(t *testing.T, s *assistant.Service, hub *legacyDeleteApprovalHub, id string) proto.ToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	args, _ := json.Marshal(map[string]any{"id": id})
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- s.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "conv1", Name: "todo_delete", Arguments: args})
	}()
	answered := map[string]bool{}
	for {
		select {
		case cards := <-hub.cards:
			for _, card := range cards {
				if card.Kind != proto.IxPermission || card.ToolName != "todo_delete" || answered[card.ID] {
					continue
				}
				answered[card.ID] = true
				allow := true
				raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
				if _, err := s.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: raw}); err != nil {
					t.Fatalf("approve todo_delete card %s: %v", card.ID, err)
				}
			}
		case res := <-done:
			return res
		case <-ctx.Done():
			t.Fatalf("todo_delete(%s) timed out waiting for confirmation/result", id)
			return proto.ToolResult{}
		}
	}
}

func seedLegacyInvestigationTodo(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, id string, round int, rawFindings string) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	if err := store.CreateTodo(t.Context(), db.TodoRow{
		ID:        id,
		Title:     "Task " + id,
		Origin:    "conv1",
		ItemType:  db.ItemTypeTask,
		CreatedAt: now,
		UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutTodoSupervision(t.Context(), db.TodoSupervisionRow{
		TodoID:                id,
		Supervisor:            "conv1",
		State:                 "pending_review",
		Round:                 round,
		Reviews:               json.RawMessage(`[]`),
		InvestigationFindings: json.RawMessage(rawFindings),
		UpdatedAt:             now,
	}); err != nil {
		t.Fatal(err)
	}
}

func patchTodoDone(t *testing.T, s *assistant.Service, id string) (int, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/v1/todos/"+id, strings.NewReader(`{"done":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func deleteTodoHTTP(t *testing.T, s *assistant.Service, id string) (int, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/todos/"+id, nil)
	req.Header.Set(assistant.RoleHeader, "full")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func postHandoffHTTP(t *testing.T, s *assistant.Service, id string, payload map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/todos/"+id+"/handoff", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

type legacyMultiLauncherDevices struct {
	*devices.Devices
	hub *multiLauncherFollowupHub
}

func (d *legacyMultiLauncherDevices) Has(id string) bool         { return id == "box" || id == "server" }
func (d *legacyMultiLauncherDevices) Canonical(id string) string { return id }
func (d *legacyMultiLauncherDevices) Summary(id string) (devices.Summary, bool) {
	if !d.Has(id) {
		return devices.Summary{}, false
	}
	return devices.Summary{ID: id, Name: id, Online: true, Reachable: true}, true
}
func (d *legacyMultiLauncherDevices) List() []devices.Summary {
	return []devices.Summary{
		{ID: "server", Name: "Server", Online: true, Reachable: true},
		{ID: "box", Name: "Box", Online: true, Reachable: true},
	}
}
func (d *legacyMultiLauncherDevices) ConnectedNodeIDs() []string { return []string{"server", "box"} }
func (d *legacyMultiLauncherDevices) Shown(id string) (devices.Shown, bool) {
	return devices.Shown{Listed: d.Has(id)}, d.Has(id)
}
func (d *legacyMultiLauncherDevices) Sessions(id string) ([]proto.Session, bool) {
	if !d.Has(id) {
		return nil, false
	}
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	return append([]proto.Session(nil), d.hub.sessions[id]...), true
}
func (d *legacyMultiLauncherDevices) Call(ctx context.Context, id, method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	return d.hub.DeviceCall(ctx, assistant.DeviceCall{Device: id, Method: method, Params: raw})
}

func savedInvestigationJSON(t *testing.T, store *legacyFindingsStore, id string) string {
	t.Helper()
	rows, err := store.ListTodoSupervision(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.TodoID == id {
			return string(r.InvestigationFindings)
		}
	}
	t.Fatalf("supervision row not found for %s", id)
	return ""
}

func setSessionState(hub *readonlyFollowupHub, machine, sessionID, status string, archived bool) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for i := range hub.sessions[machine] {
		if hub.sessions[machine][i].SessionID == sessionID {
			hub.sessions[machine][i].Status = status
			hub.sessions[machine][i].Archived = archived
			return
		}
	}
	hub.sessions[machine] = append(hub.sessions[machine], proto.Session{
		SessionID: sessionID, MachineID: machine, Status: status, Archived: archived, Agent: "claude",
	})
}

func waitPlannedTodoAgent(t *testing.T, store *legacyFindingsStore, title string) (todoID, sessionID string) {
	t.Helper()
	ctx := t.Context()
	waitWorkspaceCond(t, "planned todo and linked agent for "+title, func() bool {
		todos, err := store.ListTodos(ctx)
		if err != nil {
			return false
		}
		for _, td := range todos {
			if td.Title != title {
				continue
			}
			agents, err := store.ListAllTodoAgents(ctx)
			if err != nil {
				return false
			}
			for _, a := range agents {
				if a.TodoID == td.ID && a.ReleasedAt == nil && a.DismissedAt == nil {
					todoID = td.ID
					sessionID = a.SessionID
					return true
				}
			}
		}
		return false
	})
	return todoID, sessionID
}

func legacyParkArgs(todoID string) map[string]any {
	return map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"reason":     "Waiting for external confirmation.",
		"waiting_on": "someone_else",
		"until":      "3d",
		"evidence": map[string]any{
			"kind":       "person_reply",
			"next_actor": "external",
			"target":     "external team",
			"wake":       "External team replies with confirmation.",
			"contact": map[string]any{
				"channel": "GitHub discussion",
				"url":     "https://example.com/messages/42",
				"sender":  "task supervisor",
				"sent_at": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
				"request": "Please confirm.",
				"status":  "sent",
			},
		},
	}
}

func newServiceWithStore(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore) *assistant.Service {
	t.Helper()
	return assistant.New(assistant.Options{
		Hub:     fx.hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: fx.hub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
}

func TestLegacyZeroInvestigationFindingsCloseAndRead(t *testing.T) {
	legacyJSON := `{"version":0,"round":0,"items":null}`
	withRejectionsJSON := `{"version":0,"round":0,"items":null,"closeout_rejections":{"count":2,"last_reason":"Review the current investigation findings before parking or closing this task.","last_at":"2026-12-19T10:00:00Z"}}`

	t.Run("task_review_accepted_and_read_semantics", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			raw  string
		}{
			{"plain_zero", legacyJSON},
			{"with_closeout_rejections", withRejectionsJSON},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fx, store := newLegacyFindingsFixture(t)
				id := "todo_" + tc.name
				seedLegacyInvestigationTodo(t, fx, store, id, 0, tc.raw)

				got := fx.tool("conv1", "todo_get", map[string]any{"id": id})
				if got.IsError {
					t.Fatalf("todo_get failed: %+v", got)
				}
				if strings.Contains(got.Content[0].Text, "investigation_findings:") {
					t.Fatalf("todo_get leaked legacy empty investigation_findings:\n%s", got.Content[0].Text)
				}

				readFindings := fx.tool("conv1", "task_review", map[string]any{"todo_id": id, "verdict": "findings"})
				if readFindings.IsError || readFindings.Content[0].Text != "This task has no investigation findings report." {
					t.Fatalf("findings read = %+v", readFindings)
				}

				reviewZero := fx.tool("conv1", "task_review", map[string]any{
					"todo_id":         id,
					"verdict":         "findings",
					"findings_review": map[string]any{"version": 0},
				})
				if !reviewZero.IsError || !strings.Contains(reviewZero.Content[0].Text, "this task has no investigation findings report to review") {
					t.Fatalf("findings review v0 = %+v", reviewZero)
				}
				if tc.name == "plain_zero" {
					rows, err := store.ListTodoSupervision(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range rows {
						if r.TodoID == id && strings.Contains(string(r.InvestigationFindings), "closeout_rejections") {
							t.Fatalf("findings review v0 unexpectedly wrote closeout_rejections: %s", r.InvestigationFindings)
						}
					}
				}

				accept := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "accepted",
					"note":    "Verified legacy completed task.",
				})
				if accept.IsError {
					t.Fatalf("task_review accepted failed: %+v", accept)
				}
				row, err := store.GetTodo(t.Context(), id)
				if err != nil || row.DoneAt == nil {
					t.Fatalf("expected closed todo, got row=%+v err=%v", row, err)
				}
			})
		}
	})

	t.Run("todo_complete_and_http_patch_close_legacy_zero", func(t *testing.T) {
		fx, store := newLegacyFindingsFixture(t)
		seedLegacyInvestigationTodo(t, fx, store, "todo_complete_legacy", 2, legacyJSON)
		seedLegacyInvestigationTodo(t, fx, store, "todo_patch_legacy", 0, legacyJSON)

		res := fx.tool("conv1", "todo_complete", map[string]any{"id": "todo_complete_legacy"})
		if res.IsError || !strings.Contains(res.Content[0].Text, "Completed:") {
			t.Fatalf("todo_complete failed: %+v", res)
		}
		row, err := store.GetTodo(t.Context(), "todo_complete_legacy")
		if err != nil || row.DoneAt == nil {
			t.Fatalf("todo_complete did not persist DoneAt: row=%+v err=%v", row, err)
		}

		status, body := patchTodoDone(t, fx.s, "todo_patch_legacy")
		if status != http.StatusOK {
			t.Fatalf("PATCH done=true status=%d body=%s", status, body)
		}
		patched, err := store.GetTodo(t.Context(), "todo_patch_legacy")
		if err != nil || patched.DoneAt == nil {
			t.Fatalf("PATCH done=true did not persist DoneAt: row=%+v err=%v", patched, err)
		}
	})

	t.Run("real_and_partial_reports_stay_fail_closed", func(t *testing.T) {
		reportedAt := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
		itemJSON := `[{"id":"f1","summary":"Real finding","next":"Fix real finding","source":"log:1"}]`
		cases := []struct {
			name        string
			raw         string
			wantBlocked bool
			wantSubstr  string
		}{
			{"v1_unconfirmed_items", `{"version":1,"confirmed":0,"round":0,"reported_at":"` + reportedAt + `","worker":{"machine_id":"box","session_id":"w1"},"items":` + itemJSON + `}`, true, "Review the current investigation"},
			{"v1_confirmed_undisposed_items", `{"version":1,"confirmed":1,"round":0,"reported_at":"` + reportedAt + `","worker":{"machine_id":"box","session_id":"w1"},"items":` + itemJSON + `}`, true, "f1"},
			{"v1_stale_empty", `{"version":1,"confirmed":1,"round":0,"stale":true,"reported_at":"` + reportedAt + `","worker":{"machine_id":"box","session_id":"w1"},"items":[]}`, true, "Review the current investigation"},
			{"v1_current_empty", `{"version":1,"confirmed":1,"round":0,"reported_at":"` + reportedAt + `","worker":{"machine_id":"box","session_id":"w1"},"items":[]}`, false, ""},
			{"v0_with_reported_at", `{"version":0,"round":0,"reported_at":"` + reportedAt + `","items":null}`, true, "Review the current investigation"},
			{"v0_with_worker", `{"version":0,"round":0,"worker":{"machine_id":"box","session_id":"w1"},"items":null}`, true, "Review the current investigation"},
			{"v0_with_items", `{"version":0,"round":0,"items":` + itemJSON + `}`, true, "Review the current investigation"},
			{"v0_with_stale", `{"version":0,"round":0,"stale":true,"items":null}`, true, "Review the current investigation"},
			{"v0_with_round", `{"version":0,"round":1,"items":null}`, true, "Review the current investigation"},
			{"v0_with_confirmed", `{"version":0,"confirmed":1,"round":0,"items":null}`, true, "Review the current investigation"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fx, store := newLegacyFindingsFixture(t)
				id := "todo_" + tc.name
				patchID := "todo_patch_" + tc.name
				seedLegacyInvestigationTodo(t, fx, store, id, 0, tc.raw)
				seedLegacyInvestigationTodo(t, fx, store, patchID, 0, tc.raw)

				accept := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "accepted",
					"note":    "Attempt close.",
				})
				if accept.IsError != tc.wantBlocked {
					t.Fatalf("task_review accepted IsError=%t want=%t resp=%+v", accept.IsError, tc.wantBlocked, accept)
				}
				if tc.wantSubstr != "" && !strings.Contains(accept.Content[0].Text, tc.wantSubstr) {
					t.Fatalf("task_review accepted text = %q, want substring %q", accept.Content[0].Text, tc.wantSubstr)
				}

				status, body := patchTodoDone(t, fx.s, patchID)
				if tc.wantBlocked {
					if status != http.StatusConflict {
						t.Fatalf("PATCH done=true status=%d want=409 body=%s", status, body)
					}
				} else {
					if status != http.StatusOK {
						t.Fatalf("PATCH done=true status=%d want=200 body=%s", status, body)
					}
				}
			})
		}
	})

	t.Run("task_review_cancelled_with_live_worker_and_closeout_rejections", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC().Truncate(time.Second)
		reportedAt := now.Add(-time.Minute).Format(time.RFC3339)
		itemJSON := `[{"id":"f1","summary":"Real finding","next":"Fix real finding","source":"log:1"}]`

		fx, store := newLegacyFindingsFixture(t)
		legacyID := "todo_cancel_legacy_live"
		realID := "todo_cancel_real_live"
		seedLegacyInvestigationTodo(t, fx, store, legacyID, 0, withRejectionsJSON)
		seedLegacyInvestigationTodo(t, fx, store, realID, 1, `{"version":1,"confirmed":0,"round":0,"stale":false,"reported_at":"`+reportedAt+`","worker":{"machine_id":"box","session_id":"worker_real_live"},"items":`+itemJSON+`}`)
		if _, err := store.LinkTodoAgentWithSource(ctx, legacyID, "box", "worker_legacy_live", "Worker", "/code/app", "claude", "", "", "", now); err != nil {
			t.Fatal(err)
		}
		if _, err := store.LinkTodoAgentWithSource(ctx, realID, "box", "worker_real_live", "Worker", "/code/app", "claude", "", "", "", now); err != nil {
			t.Fatal(err)
		}
		fx.hub.setSessions("box",
			proto.Session{SessionID: "worker_legacy_live", MachineID: "box", Status: proto.StatusWorking, Agent: "claude"},
			proto.Session{SessionID: "worker_real_live", MachineID: "box", Status: proto.StatusWorking, Agent: "claude"},
		)

		cancelLegacy := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": legacyID,
			"verdict": "cancelled",
			"note":    "Cancel legacy zero-value investigation task.",
		})
		if cancelLegacy.IsError {
			t.Fatalf("cancel legacy zero-value with live worker failed: %+v", cancelLegacy)
		}
		legacyRow, err := store.GetTodo(ctx, legacyID)
		if err != nil || legacyRow.DoneAt == nil || legacyRow.DoneBy != db.DoneByCancelled {
			t.Fatalf("expected cancelled legacy todo, got row=%+v err=%v", legacyRow, err)
		}

		cancelReal := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": realID,
			"verdict": "cancelled",
			"note":    "Attempt cancelling real non-current report with live worker.",
		})
		if !cancelReal.IsError || !strings.Contains(cancelReal.Content[0].Text, "Review the current investigation") {
			t.Fatalf("expected real non-current cancel refusal with live worker, got: %+v", cancelReal)
		}
		realRow, err := store.GetTodo(ctx, realID)
		if err != nil || realRow.DoneAt != nil {
			t.Fatalf("real non-current todo should remain open, got row=%+v err=%v", realRow, err)
		}
	})

	t.Run("newly_opted_in_investigation_stays_fail_closed", func(t *testing.T) {
		t.Run("task_plan_multi_issue_report_persists_required_and_blocks_all_paths", func(t *testing.T) {
			ctx := t.Context()
			fx, store := newLegacyFindingsFixture(t)
			planRes := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
				"title":              "Audit production failures",
				"goal":               "Classify all root causes",
				"role":               "worker",
				"machine":            "box",
				"cwd":                "/code/app",
				"workspace":          "none",
				"why":                "box has the repo",
				"prompt":             "Audit logs and report every issue.",
				"done_when":          []string{"All issues reported"},
				"readonly":           true,
				"multi_issue_report": true,
			}}})
			if planRes.IsError {
				t.Fatalf("task_plan multi_issue_report failed: %+v", planRes)
			}

			var todoID, sessionID string
			waitWorkspaceCond(t, "multi_issue_report todo and linked agent", func() bool {
				todos, err := store.ListTodos(ctx)
				if err != nil {
					return false
				}
				for _, td := range todos {
					if td.Title != "Audit production failures" {
						continue
					}
					agents, err := store.ListAllTodoAgents(ctx)
					if err != nil {
						return false
					}
					for _, a := range agents {
						if a.TodoID == td.ID && a.ReleasedAt == nil && a.DismissedAt == nil {
							todoID = td.ID
							sessionID = a.SessionID
							return true
						}
					}
				}
				return false
			})
			fx.hub.setSessions("box", proto.Session{SessionID: sessionID, MachineID: "box", Status: proto.StatusWorking, Agent: "claude"})

			rows, err := store.ListTodoSupervision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var saved string
			for _, r := range rows {
				if r.TodoID == todoID {
					saved = string(r.InvestigationFindings)
					break
				}
			}
			if !strings.Contains(saved, `"version":0`) || !strings.Contains(saved, `"required":true`) {
				t.Fatalf("new multi_issue_report supervision row missing version:0 / required:true: %s", saved)
			}

			accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Attempt close before first report.",
				"checks":  []map[string]any{{"criterion": "All issues reported", "met": true, "evidence": "Preliminary check before report."}},
			})
			if !accept.IsError || !strings.Contains(accept.Content[0].Text, "findings_required") {
				t.Fatalf("accepted before first report expected findings_required, got: %+v", accept)
			}
			if status, body := patchTodoDone(t, fx.s, todoID); status != http.StatusConflict {
				t.Fatalf("PATCH done=true before first report status=%d want=409 body=%s", status, body)
			}
			cancel := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Attempt cancel with live worker before first report."})
			if !cancel.IsError || !strings.Contains(cancel.Content[0].Text, "Review the current investigation") {
				t.Fatalf("cancelled with live worker before first report expected refusal, got: %+v", cancel)
			}
			// Mark the worker archived so parked and todo_complete reach the findings gate directly instead of stopping at live-worker guards.
			fx.hub.setSessions("box", proto.Session{SessionID: sessionID, MachineID: "box", Archived: true, Agent: "claude"})
			park := fx.tool("conv1", "task_review", legacyParkArgs(todoID))
			if !park.IsError || !strings.Contains(park.Content[0].Text, "Review the current investigation") {
				t.Fatalf("parked before first report expected refusal, got: %+v", park)
			}
			complete := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID})
			if !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
				t.Fatalf("todo_complete before first report expected refusal, got: %+v", complete)
			}
			if row, err := store.GetTodo(ctx, todoID); err != nil || row.DoneAt != nil {
				t.Fatalf("multi_issue_report todo should remain open before first report, got row=%+v err=%v", row, err)
			}

			rep := callAgentTool(t, fx.s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Audit clean","findings":[]}`))
			if rep.IsError {
				t.Fatalf("worker report_to_supervisor(empty) failed: %+v", rep)
			}
			acceptAfter := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Close after clean first report.",
				"checks":  []map[string]any{{"criterion": "All issues reported", "met": true, "evidence": "Audit clean"}},
			})
			if acceptAfter.IsError {
				t.Fatalf("accepted after clean first report failed: %+v", acceptAfter)
			}
			if row, err := store.GetTodo(ctx, todoID); err != nil || row.DoneAt == nil {
				t.Fatalf("expected closed todo after clean first report, got row=%+v err=%v", row, err)
			}
		})

		t.Run("required_zero_without_worker_blocks_close_persists_and_reloads", func(t *testing.T) {
			ctx := t.Context()
			requiredZeroJSON := `{"version":0,"round":0,"required":true,"items":null}`
			fx, store := newLegacyFindingsFixture(t)
			acceptID := "todo_req_accept"
			completeID := "todo_req_complete"
			patchID := "todo_req_patch"
			parkID := "todo_req_park"
			persistID := "todo_req_persist"
			for _, id := range []string{acceptID, completeID, patchID, parkID, persistID} {
				seedLegacyInvestigationTodo(t, fx, store, id, 0, requiredZeroJSON)
			}

			got := fx.tool("conv1", "todo_get", map[string]any{"id": acceptID})
			if got.IsError || !strings.Contains(got.Content[0].Text, "investigation_findings:") {
				t.Fatalf("todo_get hid required investigation_findings: %+v", got)
			}
			readFindings := fx.tool("conv1", "task_review", map[string]any{"todo_id": acceptID, "verdict": "findings"})
			if readFindings.IsError || !strings.Contains(readFindings.Content[0].Text, `"required":true`) {
				t.Fatalf("findings read missing required:true: %+v", readFindings)
			}
			rev0 := fx.tool("conv1", "task_review", map[string]any{
				"todo_id":         acceptID,
				"verdict":         "findings",
				"findings_review": map[string]any{"version": 0},
			})
			if !rev0.IsError || !strings.Contains(rev0.Content[0].Text, "the investigation findings changed or have not been reported for this round. Review the current version") {
				t.Fatalf("findings_review v0 on required zero expected refusal, got: %+v", rev0)
			}
			accept := fx.tool("conv1", "task_review", map[string]any{"todo_id": acceptID, "verdict": "accepted", "note": "Attempt close."})
			if !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
				t.Fatalf("accepted on required zero without worker expected refusal, got: %+v", accept)
			}
			complete := fx.tool("conv1", "todo_complete", map[string]any{"id": completeID})
			if !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
				t.Fatalf("todo_complete on required zero without worker expected refusal, got: %+v", complete)
			}
			if status, body := patchTodoDone(t, fx.s, patchID); status != http.StatusConflict {
				t.Fatalf("PATCH done=true on required zero without worker status=%d want=409 body=%s", status, body)
			}
			park := fx.tool("conv1", "task_review", legacyParkArgs(parkID))
			if !park.IsError || !strings.Contains(park.Content[0].Text, "Review the current investigation") {
				t.Fatalf("parked on required zero without worker expected refusal, got: %+v", park)
			}

			// Trigger closeout_rejections and rework round increment; required:true must persist across saves and reload.
			_ = fx.tool("conv1", "task_review", map[string]any{
				"todo_id":         persistID,
				"verdict":         "findings",
				"findings_review": map[string]any{"version": 0},
			})
			_ = fx.tool("conv1", "task_review", map[string]any{
				"todo_id": persistID,
				"verdict": "rework",
				"note":    "Please submit a findings report.",
			})
			rows, err := store.ListTodoSupervision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var saved string
			var savedRound int
			for _, r := range rows {
				if r.TodoID == persistID {
					saved = string(r.InvestigationFindings)
					savedRound = r.Round
					break
				}
			}
			if savedRound != 1 || !strings.Contains(saved, `"required":true`) || !strings.Contains(saved, `"closeout_rejections"`) {
				t.Fatalf("expected persisted round=1 with required:true and closeout_rejections, got round=%d raw=%s", savedRound, saved)
			}

			fx.s = newServiceWithStore(t, fx, store)
			if res := fx.tool("conv1", "task_review", map[string]any{"todo_id": persistID, "verdict": "accepted", "note": "Attempt close after reload."}); !res.IsError || !strings.Contains(res.Content[0].Text, "Review the current investigation") {
				t.Fatalf("post-reload accepted on required zero expected refusal, got: %+v", res)
			}
			if res := fx.tool("conv1", "todo_complete", map[string]any{"id": persistID}); !res.IsError || !strings.Contains(res.Content[0].Text, "Review the current investigation") {
				t.Fatalf("post-reload todo_complete on required zero expected refusal, got: %+v", res)
			}
			if status, body := patchTodoDone(t, fx.s, persistID); status != http.StatusConflict {
				t.Fatalf("post-reload PATCH done=true on required zero status=%d want=409 body=%s", status, body)
			}
			if row, err := store.GetTodo(ctx, persistID); err != nil || row.DoneAt != nil {
				t.Fatalf("reloaded required todo should remain open, got row=%+v err=%v", row, err)
			}
		})

		t.Run("readonly_task_with_legacy_rejections_still_requires_findings", func(t *testing.T) {
			fx, store := newLegacyFindingsFixture(t)
			id := "todo_readonly_legacy_rejections"
			seedLegacyInvestigationTodo(t, fx, store, id, 0, withRejectionsJSON)
			if err := store.PutSetting(t.Context(), db.TodoStagesKey, map[string]any{id: map[string]bool{"readonly": true}}); err != nil {
				t.Fatal(err)
			}
			accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": id,
				"verdict": "accepted",
				"note":    "Attempt closing readonly task with legacy rejections placeholder.",
			})
			if !accept.IsError || !strings.Contains(accept.Content[0].Text, "findings_required") {
				t.Fatalf("readonly task with legacy rejections expected findings_required, got: %+v", accept)
			}
		})
	})

	t.Run("corrupt_decode_stays_fail_closed_persists_and_recovers", func(t *testing.T) {
		const (
			itemsObjectJSON   = `{"version":0,"round":0,"items":{}}`
			versionStringJSON = `{"version":"1"}`
			overflowJSON      = `{"version":18446744073709551616}`
			partialV1JSON     = `{"version":1,"confirmed":1,"items":{}}`
			nullLiteralJSON   = `null`
			malformedJSON     = `{"version":1`
		)

		t.Run("close_read_review_and_park_blocked", func(t *testing.T) {
			cases := []struct {
				name string
				raw  string
			}{
				{"items_object", itemsObjectJSON},
				{"version_string", versionStringJSON},
				{"version_uint_overflow", overflowJSON},
				{"partial_v1_items_object", partialV1JSON},
				{"json_null_literal", nullLiteralJSON},
				{"malformed_json", malformedJSON},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					ctx := t.Context()
					fx, store := newLegacyFindingsFixture(t)
					acceptID := "todo_corrupt_accept_" + tc.name
					completeID := "todo_corrupt_complete_" + tc.name
					patchID := "todo_corrupt_patch_" + tc.name
					parkID := "todo_corrupt_park_" + tc.name
					// Seed all todos before the first tool call triggers ensureTodosLoaded().
					seedLegacyInvestigationTodo(t, fx, store, acceptID, 0, tc.raw)
					seedLegacyInvestigationTodo(t, fx, store, completeID, 0, tc.raw)
					seedLegacyInvestigationTodo(t, fx, store, patchID, 0, tc.raw)
					seedLegacyInvestigationTodo(t, fx, store, parkID, 0, tc.raw)

					got := fx.tool("conv1", "todo_get", map[string]any{"id": acceptID})
					if got.IsError {
						t.Fatalf("todo_get failed: %+v", got)
					}
					if !strings.Contains(got.Content[0].Text, "investigation_findings:") {
						t.Fatalf("todo_get hid corrupt investigation_findings:\n%s", got.Content[0].Text)
					}

					readFindings := fx.tool("conv1", "task_review", map[string]any{"todo_id": acceptID, "verdict": "findings"})
					if readFindings.IsError {
						t.Fatalf("findings read failed: %+v", readFindings)
					}
					if readFindings.Content[0].Text == "This task has no investigation findings report." {
						t.Fatalf("findings read misreported corrupt payload as unreported: %q", readFindings.Content[0].Text)
					}
					if !strings.Contains(readFindings.Content[0].Text, `"stale":true`) {
						t.Fatalf("findings read missing stale:true marker: %q", readFindings.Content[0].Text)
					}

					for _, ver := range []int{0, 1} {
						rev := fx.tool("conv1", "task_review", map[string]any{
							"todo_id":         acceptID,
							"verdict":         "findings",
							"findings_review": map[string]any{"version": ver},
						})
						if !rev.IsError || !strings.Contains(rev.Content[0].Text, "the investigation findings changed or have not been reported for this round. Review the current version") {
							t.Fatalf("findings review v%d expected fail-closed refusal, got: %+v", ver, rev)
						}
					}

					accept := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": acceptID,
						"verdict": "accepted",
						"note":    "Attempt closing corrupt payload.",
					})
					if !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
						t.Fatalf("task_review accepted expected refusal, got: %+v", accept)
					}
					if row, err := store.GetTodo(ctx, acceptID); err != nil || row.DoneAt != nil {
						t.Fatalf("acceptID should stay open, got row=%+v err=%v", row, err)
					}

					complete := fx.tool("conv1", "todo_complete", map[string]any{"id": completeID})
					if !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
						t.Fatalf("todo_complete expected refusal, got: %+v", complete)
					}
					if row, err := store.GetTodo(ctx, completeID); err != nil || row.DoneAt != nil {
						t.Fatalf("completeID should stay open, got row=%+v err=%v", row, err)
					}

					status, body := patchTodoDone(t, fx.s, patchID)
					if status != http.StatusConflict {
						t.Fatalf("PATCH done=true status=%d want=409 body=%s", status, body)
					}
					if row, err := store.GetTodo(ctx, patchID); err != nil || row.DoneAt != nil {
						t.Fatalf("patchID should stay open, got row=%+v err=%v", row, err)
					}

					park := fx.tool("conv1", "task_review", legacyParkArgs(parkID))
					if !park.IsError || !strings.Contains(park.Content[0].Text, "Review the current investigation") {
						t.Fatalf("task_review parked expected refusal, got: %+v", park)
					}
				})
			}
		})

		t.Run("cancelled_with_live_worker_blocked", func(t *testing.T) {
			cases := []struct {
				name    string
				raw     string
				session string
			}{
				{"items_object", itemsObjectJSON, "worker_corrupt_items"},
				{"version_string", versionStringJSON, "worker_corrupt_version"},
				{"partial_v1_items_object", partialV1JSON, "worker_corrupt_partial_v1"},
			}
			ctx := t.Context()
			now := time.Now().UTC().Truncate(time.Second)
			fx, store := newLegacyFindingsFixture(t)
			var sessions []proto.Session
			for _, tc := range cases {
				id := "todo_corrupt_cancel_" + tc.name
				seedLegacyInvestigationTodo(t, fx, store, id, 0, tc.raw)
				if _, err := store.LinkTodoAgentWithSource(ctx, id, "box", tc.session, "Worker", "/code/app", "claude", "", "", "", now); err != nil {
					t.Fatal(err)
				}
				sessions = append(sessions, proto.Session{SessionID: tc.session, MachineID: "box", Status: proto.StatusWorking, Agent: "claude"})
			}
			fx.hub.setSessions("box", sessions...)

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					id := "todo_corrupt_cancel_" + tc.name
					cancel := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": id,
						"verdict": "cancelled",
						"note":    "Attempt cancelling corrupt payload with live worker.",
					})
					if !cancel.IsError || !strings.Contains(cancel.Content[0].Text, "Review the current investigation") {
						t.Fatalf("cancel expected refusal, got: %+v", cancel)
					}
					if row, err := store.GetTodo(ctx, id); err != nil || row.DoneAt != nil {
						t.Fatalf("cancelled corrupt todo should stay open, got row=%+v err=%v", row, err)
					}
				})
			}
		})

		t.Run("persists_fail_closed_across_supervision_update_and_reload", func(t *testing.T) {
			ctx := t.Context()
			fx, store := newLegacyFindingsFixture(t)
			id := "todo_corrupt_persist"
			seedLegacyInvestigationTodo(t, fx, store, id, 0, itemsObjectJSON)

			// Trigger both closeout_rejections (via failed findings_review v0) and round advance (via rework).
			_ = fx.tool("conv1", "task_review", map[string]any{
				"todo_id":         id,
				"verdict":         "findings",
				"findings_review": map[string]any{"version": 0},
			})
			_ = fx.tool("conv1", "task_review", map[string]any{
				"todo_id": id,
				"verdict": "rework",
				"note":    "Please submit a clean findings report.",
			})

			rows, err := store.ListTodoSupervision(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var saved json.RawMessage
			var savedRound int
			for _, r := range rows {
				if r.TodoID == id {
					saved = r.InvestigationFindings
					savedRound = r.Round
					break
				}
			}
			if savedRound != 1 || !strings.Contains(string(saved), `"stale":true`) || !strings.Contains(string(saved), `"closeout_rejections"`) {
				t.Fatalf("supervision update lost fail-closed state: round=%d raw=%s", savedRound, saved)
			}

			// Simulate hub restart reload from the same store via supervisionFromRow.
			fx.s = newServiceWithStore(t, fx, store)

			accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": id,
				"verdict": "accepted",
				"note":    "Attempt closing after reload.",
			})
			if !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
				t.Fatalf("post-reload accepted expected refusal, got: %+v", accept)
			}
			complete := fx.tool("conv1", "todo_complete", map[string]any{"id": id})
			if !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
				t.Fatalf("post-reload todo_complete expected refusal, got: %+v", complete)
			}
			status, body := patchTodoDone(t, fx.s, id)
			if status != http.StatusConflict {
				t.Fatalf("post-reload PATCH done=true status=%d want=409 body=%s", status, body)
			}
			if row, err := store.GetTodo(ctx, id); err != nil || row.DoneAt != nil {
				t.Fatalf("reloaded corrupt todo should stay open, got row=%+v err=%v", row, err)
			}
		})

		t.Run("worker_rereport_v1_recovers", func(t *testing.T) {
			t.Run("items_object_recovers_with_findings", func(t *testing.T) {
				ctx := t.Context()
				now := time.Now().UTC().Truncate(time.Second)
				fx, store := newLegacyFindingsFixture(t)
				id := "todo_corrupt_recover_items"
				const worker = "worker_recover_items"
				seedLegacyInvestigationTodo(t, fx, store, id, 0, itemsObjectJSON)
				if _, err := store.LinkTodoAgentWithSource(ctx, id, "box", worker, "Worker", "/code/app", "claude", "", "", "", now); err != nil {
					t.Fatal(err)
				}

				res := callAgentTool(t, fx.s, "box", worker, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Re-reported findings","findings":[{"id":"f1","summary":"Recovered issue","next":"Verify recovered issue","source":"log:1"}]}`))
				if res.IsError {
					t.Fatalf("worker report_to_supervisor failed: %+v", res)
				}
				rows, err := store.ListTodoSupervision(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var saved string
				for _, r := range rows {
					if r.TodoID == id {
						saved = string(r.InvestigationFindings)
						break
					}
				}
				if !strings.Contains(saved, `"version":1`) || strings.Contains(saved, `"stale":true`) {
					t.Fatalf("unexpected recovered row: %s", saved)
				}

				blocked := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "accepted",
					"note":    "Attempt closing before confirming v1.",
				})
				if !blocked.IsError || !strings.Contains(blocked.Content[0].Text, "Review the current investigation") {
					t.Fatalf("expected unconfirmed v1 report to block accept, got: %+v", blocked)
				}

				confirm := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "findings",
					"findings_review": map[string]any{
						"version": 1,
						"dispositions": []map[string]any{
							{"id": "f1", "done_evidence": "Verified recovered issue"},
						},
					},
				})
				if confirm.IsError {
					t.Fatalf("confirm recovered v1 failed: %+v", confirm)
				}

				accept := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "accepted",
					"note":    "Close after confirming recovered v1.",
					"checks":  []map[string]any{{"criterion": "Verify recovered issue", "met": true, "evidence": "Verified recovered issue"}},
				})
				if accept.IsError {
					t.Fatalf("accept after confirming recovered v1 failed: %+v", accept)
				}
				if row, err := store.GetTodo(ctx, id); err != nil || row.DoneAt == nil {
					t.Fatalf("expected recovered todo to close, got row=%+v err=%v", row, err)
				}
			})

			t.Run("version_string_recovers_with_empty_findings", func(t *testing.T) {
				ctx := t.Context()
				now := time.Now().UTC().Truncate(time.Second)
				fx, store := newLegacyFindingsFixture(t)
				id := "todo_corrupt_recover_empty"
				const worker = "worker_recover_empty"
				seedLegacyInvestigationTodo(t, fx, store, id, 0, versionStringJSON)
				if _, err := store.LinkTodoAgentWithSource(ctx, id, "box", worker, "Worker", "/code/app", "claude", "", "", "", now); err != nil {
					t.Fatal(err)
				}

				res := callAgentTool(t, fx.s, "box", worker, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"No issues found","findings":[]}`))
				if res.IsError {
					t.Fatalf("worker report_to_supervisor(empty) failed: %+v", res)
				}
				rows, err := store.ListTodoSupervision(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var saved string
				for _, r := range rows {
					if r.TodoID == id {
						saved = string(r.InvestigationFindings)
						break
					}
				}
				if !strings.Contains(saved, `"version":1`) || !strings.Contains(saved, `"confirmed":1`) || strings.Contains(saved, `"stale":true`) {
					t.Fatalf("unexpected recovered empty row: %s", saved)
				}

				accept := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": id,
					"verdict": "accepted",
					"note":    "Close after recovered explicit empty v1.",
				})
				if accept.IsError {
					t.Fatalf("accept after recovered empty v1 failed: %+v", accept)
				}
				if row, err := store.GetTodo(ctx, id); err != nil || row.DoneAt == nil {
					t.Fatalf("expected recovered empty todo to close, got row=%+v err=%v", row, err)
				}
			})
		})
	})

	t.Run("delete_guard_matrix", func(t *testing.T) {
		cases := []struct {
			name        string
			supRound    int
			raw         string
			wantBlocked bool
		}{
			// version=0, stale=false with any initialized or non-zero marker must refuse deletion.
			{"v0_required_true", 0, `{"version":0,"round":0,"required":true,"items":null}`, true},
			{"v0_required_true_items_empty", 0, `{"version":0,"round":0,"required":true,"items":[]}`, true},
			{"v0_items_empty_non_null", 0, `{"version":0,"round":0,"items":[]}`, true},
			{"v0_items_non_empty", 0, `{"version":0,"round":0,"items":[{"id":"f1","summary":"Gap","next":"Fix gap","source":"a.go:1"}]}`, true},
			{"v0_confirmed_gt_zero", 0, `{"version":0,"confirmed":1,"round":0,"items":null}`, true},
			{"v0_round_nonzero", 0, `{"version":0,"round":1,"items":null}`, true},
			{"v0_round_nonzero_matching_sup", 1, `{"version":0,"round":1,"items":null}`, true},
			{"v0_reported_at_nonzero", 0, `{"version":0,"round":0,"reported_at":"2026-12-19T10:00:00Z","items":null}`, true},
			{"v0_worker_machine_nonempty", 0, `{"version":0,"round":0,"worker":{"machine_id":"box"},"items":null}`, true},
			{"v0_worker_session_nonempty", 0, `{"version":0,"round":0,"worker":{"session_id":"sess-1"},"items":null}`, true},
			{"v0_worker_both_nonempty", 0, `{"version":0,"round":0,"worker":{"machine_id":"box","session_id":"sess-1"},"items":null}`, true},
			// Exact legacy all-zero and nil controls remain deletable.
			{"nil_investigation", 0, "", false},
			{"legacy_valid_zero", 0, legacyJSON, false},
			{"legacy_valid_zero_sup_round_1", 1, legacyJSON, false},
			{"legacy_valid_zero_rejections", 0, withRejectionsJSON, false},
			// Corrupt decoded rows (marked Stale=true) remain blocked.
			{"corrupt_v1_partial_items_object", 0, `{"version":1,"confirmed":0,"items":{}}`, true},
			{"corrupt_v0_items_object", 0, `{"version":0,"round":0,"items":{}}`, true},
			{"corrupt_version_string", 0, `{"version":"1"}`, true},
			{"corrupt_json_null_literal", 0, `null`, true},
			{"corrupt_malformed_json", 0, `{"version":1`, true},
			// Real version>0 controls.
			{"v1_unconfirmed_empty", 0, `{"version":1,"confirmed":0,"round":0,"reported_at":"2026-12-19T10:00:00Z","items":[]}`, true},
			{"v1_confirmed_empty", 0, `{"version":1,"confirmed":1,"round":0,"reported_at":"2026-12-19T10:00:00Z","items":[]}`, false},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				fx, hub, store := newLegacyDeleteFixture(t)
				httpID := "todo_del_http_" + tc.name
				toolID := "todo_del_tool_" + tc.name
				seedLegacyInvestigationTodo(t, fx, store, httpID, tc.supRound, tc.raw)
				seedLegacyInvestigationTodo(t, fx, store, toolID, tc.supRound, tc.raw)

				code, body := deleteTodoHTTP(t, fx.s, httpID)
				toolRes := callTodoDeleteApproved(t, fx.s, hub, toolID)
				if tc.wantBlocked {
					if code != http.StatusConflict || !strings.Contains(body, "Review the current investigation") {
						t.Errorf("HTTP DELETE %s: status=%d body=%s, want 409 investigation refusal", tc.name, code, body)
					}
					if _, err := store.GetTodo(ctx, httpID); err != nil {
						t.Errorf("HTTP DELETE %s unexpectedly removed todo: %v", tc.name, err)
					}
					if !toolRes.IsError || len(toolRes.Content) == 0 || !strings.Contains(toolRes.Content[0].Text, "Review the current investigation") {
						t.Errorf("todo_delete %s: result=%+v, want error containing investigation refusal", tc.name, toolRes)
					}
					if _, err := store.GetTodo(ctx, toolID); err != nil {
						t.Errorf("todo_delete %s unexpectedly removed todo: %v", tc.name, err)
					}
				} else {
					if code != http.StatusOK {
						t.Errorf("HTTP DELETE %s: status=%d body=%s, want 200", tc.name, code, body)
					}
					if _, err := store.GetTodo(ctx, httpID); err == nil {
						t.Errorf("HTTP DELETE %s left todo in store", tc.name)
					}
					if toolRes.IsError || len(toolRes.Content) == 0 || !strings.Contains(toolRes.Content[0].Text, "Deleted ") {
						t.Errorf("todo_delete %s: result=%+v, want Deleted reply", tc.name, toolRes)
					}
					if _, err := store.GetTodo(ctx, toolID); err == nil {
						t.Errorf("todo_delete %s left todo in store", tc.name)
					}
				}
			})
		}
	})

	t.Run("real_initialization_and_rollback_safety", func(t *testing.T) {
		t.Run("task_plan_2x2_matrix", func(t *testing.T) {
			for _, readonly := range []bool{false, true} {
				for _, multi := range []bool{false, true} {
					name := "ro=" + boolStr(readonly) + "_multi=" + boolStr(multi)
					t.Run(name, func(t *testing.T) {
						ctx := t.Context()
						fx, store := newLegacyFindingsFixture(t)
						title := "Plan matrix " + name
						planRes := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
							"title":              title,
							"goal":               "Verify initialization matrix",
							"role":               "worker",
							"machine":            "box",
							"cwd":                "/code/app",
							"workspace":          "none",
							"why":                "box has the repo",
							"prompt":             "Complete the assigned check.",
							"done_when":          []string{"Check complete"},
							"readonly":           readonly,
							"multi_issue_report": multi,
						}}})
						if planRes.IsError {
							t.Fatalf("task_plan failed: %+v", planRes)
						}
						startPlanIfOpen(t, fx.s, planRes.Content[0].Text)
						todoID, sessionID := waitPlannedTodoAgent(t, store, title)
						setSessionState(fx.hub, "box", sessionID, proto.StatusWorking, false)

						saved := savedInvestigationJSON(t, store, todoID)
						needReport := readonly || multi
						if !needReport {
							if saved != "" {
								t.Fatalf("plain writable task unexpectedly initialized investigation_findings: %s", saved)
							}
							if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusOK {
								t.Fatalf("plain writable PATCH done=true status=%d body=%s", code, body)
							}
							return
						}
						for _, tok := range []string{`"version":0`, `"required":true`, `"items":[]`} {
							if !strings.Contains(saved, tok) {
								t.Fatalf("saved investigation_findings missing %s: %s", tok, saved)
							}
						}

						wantAcceptSubstr := "Review the current investigation"
						if readonly {
							wantAcceptSubstr = "findings_required"
						}
						accept := fx.tool("conv1", "task_review", map[string]any{
							"todo_id": todoID,
							"verdict": "accepted",
							"note":    "Attempt close before first report.",
							"checks":  []map[string]any{{"criterion": "Check complete", "met": true, "evidence": "Preliminary check."}},
						})
						if !accept.IsError || !strings.Contains(accept.Content[0].Text, wantAcceptSubstr) {
							t.Fatalf("accepted before first report = %+v, want %q", accept, wantAcceptSubstr)
						}
						if readonly {
							uc := fx.tool("conv1", "task_review", map[string]any{
								"todo_id":    todoID,
								"verdict":    "accepted",
								"user_check": true,
								"note":       "Attempt user_check before first report.",
								"checks":     []map[string]any{{"criterion": "Check complete", "met": true, "evidence": "Preliminary check."}},
							})
							if !uc.IsError || !strings.Contains(uc.Content[0].Text, "findings_required") {
								t.Fatalf("user_check before first report = %+v, want findings_required", uc)
							}
							noFindings := callAgentTool(t, fx.s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Done without findings"}`))
							if !noFindings.IsError || !strings.Contains(noFindings.Content[0].Text, "findings_required") {
								t.Fatalf("report_to_supervisor without findings = %+v, want findings_required", noFindings)
							}
						}
						if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
							t.Fatalf("PATCH done=true before first report status=%d want=409 body=%s", code, body)
						}
						cancel := fx.tool("conv1", "task_review", map[string]any{
							"todo_id": todoID,
							"verdict": "cancelled",
							"note":    "Attempt cancel with live worker before first report.",
						})
						if !cancel.IsError || !strings.Contains(cancel.Content[0].Text, "Review the current investigation") {
							t.Fatalf("cancelled with live worker before first report = %+v", cancel)
						}
						setSessionState(fx.hub, "box", sessionID, proto.StatusDone, true)
						park := fx.tool("conv1", "task_review", legacyParkArgs(todoID))
						if !park.IsError || !strings.Contains(park.Content[0].Text, "Review the current investigation") {
							t.Fatalf("parked before first report = %+v", park)
						}
						if complete := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
							t.Fatalf("todo_complete before first report = %+v", complete)
						}
						if dCode, dBody := deleteTodoHTTP(t, fx.s, todoID); dCode != http.StatusConflict || !strings.Contains(dBody, "Review the current investigation") {
							t.Fatalf("DELETE before first report status=%d want=409 body=%s", dCode, dBody)
						}
						if row, err := store.GetTodo(ctx, todoID); err != nil || row.DoneAt != nil {
							t.Fatalf("todo closed before first report: row=%+v err=%v", row, err)
						}

						rep := callAgentTool(t, fx.s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Clean report","findings":[]}`))
						if rep.IsError {
							t.Fatalf("clean report failed: %+v", rep)
						}
						acceptAfter := fx.tool("conv1", "task_review", map[string]any{
							"todo_id": todoID,
							"verdict": "accepted",
							"note":    "Close after clean first report.",
							"checks":  []map[string]any{{"criterion": "Check complete", "met": true, "evidence": "Clean report"}},
						})
						if acceptAfter.IsError {
							t.Fatalf("accept after clean report failed: %+v", acceptAfter)
						}
						if row, err := store.GetTodo(ctx, todoID); err != nil || row.DoneAt == nil {
							t.Fatalf("todo did not close after clean report: row=%+v err=%v", row, err)
						}
					})
				}
			}
		})

		t.Run("task_dispatch_readonly_and_writable", func(t *testing.T) {
			for _, readonly := range []bool{false, true} {
				t.Run("ro="+boolStr(readonly), func(t *testing.T) {
					ctx := t.Context()
					fx, store := newLegacyFindingsFixture(t)
					if err := store.PutSetting(ctx, "assistant", map[string]any{
						"machine_id":        "server",
						"main":              "conv1",
						"tasks_kernel":      true,
						"sota_tool_surface": "compact",
					}); err != nil {
						t.Fatal(err)
					}
					title := "Dispatch ro=" + boolStr(readonly)
					res := fx.tool("conv1", "task_dispatch", map[string]any{
						"title":          title,
						"prompt":         "Execute via task_dispatch.",
						"machine":        "box",
						"cwd":            "/code/app",
						"workspace":      "none",
						"readonly":       readonly,
						"user_requested": true,
						"goal":           "Verify task_dispatch initialization",
						"done_when":      []string{"Dispatch check done"},
					})
					if res.IsError {
						t.Fatalf("task_dispatch failed: %+v", res)
					}
					startPlanIfOpen(t, fx.s, res.Content[0].Text)
					todoID, sessionID := waitPlannedTodoAgent(t, store, title)
					setSessionState(fx.hub, "box", sessionID, proto.StatusWorking, false)
					saved := savedInvestigationJSON(t, store, todoID)
					if !readonly {
						if saved != "" {
							t.Fatalf("writable task_dispatch unexpectedly initialized investigation_findings: %s", saved)
						}
						if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusOK {
							t.Fatalf("writable task_dispatch PATCH status=%d body=%s", code, body)
						}
						return
					}
					for _, tok := range []string{`"version":0`, `"required":true`, `"items":[]`} {
						if !strings.Contains(saved, tok) {
							t.Fatalf("task_dispatch readonly missing %s: %s", tok, saved)
						}
					}
					if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
						t.Fatalf("task_dispatch readonly PATCH status=%d want=409 body=%s", code, body)
					}
					cancel := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID,
						"verdict": "cancelled",
						"note":    "Attempt cancel before report.",
					})
					if !cancel.IsError || !strings.Contains(cancel.Content[0].Text, "Review the current investigation") {
						t.Fatalf("task_dispatch readonly live cancel = %+v", cancel)
					}
					setSessionState(fx.hub, "box", sessionID, proto.StatusDone, true)
					if complete := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
						t.Fatalf("task_dispatch readonly todo_complete = %+v", complete)
					}
					if rep := callAgentTool(t, fx.s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Dispatch clean","findings":[]}`)); rep.IsError {
						t.Fatalf("task_dispatch clean report failed: %+v", rep)
					}
					accept := fx.tool("conv1", "task_review", map[string]any{
						"todo_id":    todoID,
						"verdict":    "accepted",
						"user_check": true,
						"note":       "Ready after clean report.",
						"checks":     []map[string]any{{"criterion": "Dispatch check done", "met": true, "evidence": "Dispatch clean"}},
					})
					if accept.IsError {
						t.Fatalf("task_dispatch accept after clean report failed: %+v", accept)
					}
				})
			}
		})

		t.Run("capability_readonly_and_queued_prelaunch_readonly", func(t *testing.T) {
			t.Run("capability_readonly", func(t *testing.T) {
				fx, store := newLegacyFindingsFixture(t)
				title := "Capability readonly audit"
				res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
					"title":      title,
					"goal":       "Audit via capability=readonly",
					"role":       "worker",
					"machine":    "box",
					"cwd":        "/code/app",
					"workspace":  "none",
					"why":        "box has the repo",
					"prompt":     "Inspect read-only.",
					"done_when":  []string{"Audit done"},
					"capability": "readonly",
				}}})
				if res.IsError {
					t.Fatalf("task_plan capability=readonly failed: %+v", res)
				}
				startPlanIfOpen(t, fx.s, res.Content[0].Text)
				todoID, sessionID := waitPlannedTodoAgent(t, store, title)
				setSessionState(fx.hub, "box", sessionID, proto.StatusWorking, false)
				saved := savedInvestigationJSON(t, store, todoID)
				for _, tok := range []string{`"version":0`, `"required":true`, `"items":[]`} {
					if !strings.Contains(saved, tok) {
						t.Fatalf("capability=readonly missing %s: %s", tok, saved)
					}
				}
				if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
					t.Fatalf("capability=readonly PATCH status=%d want=409 body=%s", code, body)
				}
			})

			t.Run("queued_prelaunch_readonly", func(t *testing.T) {
				ctx := t.Context()
				fx, store := newLegacyFindingsFixture(t)
				title := "Queued prelaunch readonly"
				res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
					"title":     title,
					"goal":      "Wait for placement",
					"role":      "worker",
					"cwd":       "/code/app",
					"workspace": "none",
					"why":       "auto placement",
					"prompt":    "Audit once placed.",
					"done_when": []string{"Audit done"},
					"readonly":  true,
				}}})
				if res.IsError {
					t.Fatalf("queued readonly task_plan failed: %+v", res)
				}
				var todoID string
				todos, err := store.ListTodos(ctx)
				if err != nil {
					t.Fatal(err)
				}
				for _, td := range todos {
					if td.Title == title {
						todoID = td.ID
						break
					}
				}
				if todoID == "" {
					t.Fatal("queued readonly todo was not created")
				}
				saved := savedInvestigationJSON(t, store, todoID)
				for _, tok := range []string{`"version":0`, `"required":true`, `"items":[]`} {
					if !strings.Contains(saved, tok) {
						t.Fatalf("queued readonly missing %s: %s", tok, saved)
					}
				}
				if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
					t.Fatalf("queued readonly PATCH status=%d want=409 body=%s", code, body)
				}
				if complete := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
					t.Fatalf("queued readonly todo_complete = %+v", complete)
				}
				if accept := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "accepted", "note": "Attempt early close.", "checks": []map[string]any{{"criterion": "Audit done", "met": true, "evidence": "none"}}}); !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
					t.Fatalf("queued readonly accept = %+v", accept)
				}
			})
		})

		t.Run("owner_handoff_to_plan_initializes_required_via_startTaskAgent", func(t *testing.T) {
			ctx := t.Context()
			store := &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()}
			baseHub := &readonlyFollowupHub{
				cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
				items:          map[string][]proto.Item{},
			}
			hub := &multiLauncherFollowupHub{readonlyFollowupHub: baseHub}
			hub.setSessions("server",
				proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
			)
			if err := store.PutSetting(ctx, "assistant", map[string]any{
				"machine_id":   "server",
				"main":         "conv1",
				"tasks_kernel": true,
			}); err != nil {
				t.Fatal(err)
			}
			s := assistant.New(assistant.Options{
				Hub:     hub,
				Devices: &legacyMultiLauncherDevices{Devices: devices.New(devices.Options{}), hub: hub},
				Store:   func() assistant.Store { return store },
				Logf:    func(string, ...any) {},
			})
			fx := &dispositionFixture{t: t, s: s, store: store.dispositionTestStore, hub: baseHub}

			title := "Writable then handoff readonly"
			planRes := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
				"title":      title,
				"goal":       "Start writable",
				"role":       "worker",
				"machine":    "box",
				"cwd":        "/code/app",
				"workspace":  "none",
				"launcher":   "claude",
				"permission": "default",
				"why":        "box has the repo",
				"prompt":     "Do initial work.",
				"done_when":  []string{"Handoff complete"},
			}}})
			if planRes.IsError {
				t.Fatalf("initial writable task_plan failed: %+v", planRes)
			}
			startPlanIfOpen(t, fx.s, planRes.Content[0].Text)
			todoID, oldSID := waitPlannedTodoAgent(t, store, title)
			if got := savedInvestigationJSON(t, store, todoID); got != "" {
				t.Fatalf("initial writable todo unexpectedly had investigation_findings: %s", got)
			}
			setSessionState(baseHub, "box", oldSID, proto.StatusDone, false)

			code, body := postHandoffHTTP(t, fx.s, todoID, map[string]any{
				"operation_id": "op_ro_handoff_1",
				"launcher":     "claude",
				"permission":   "plan",
				"prompt":       "Continue read-only and report findings.",
			})
			if code != http.StatusOK {
				t.Fatalf("POST handoff(permission=plan) status=%d body=%s", code, body)
			}
			saved := savedInvestigationJSON(t, store, todoID)
			for _, tok := range []string{`"version":0`, `"required":true`, `"items":[]`} {
				if !strings.Contains(saved, tok) {
					t.Fatalf("handoff(permission=plan) missing %s: %s", tok, saved)
				}
			}
			if pCode, pBody := patchTodoDone(t, fx.s, todoID); pCode != http.StatusConflict {
				t.Fatalf("handoff readonly PATCH status=%d want=409 body=%s", pCode, pBody)
			}
		})

		t.Run("rollback_stripped_required_keeps_items_empty_blocked_after_reload", func(t *testing.T) {
			ctx := t.Context()
			fx, store := newLegacyFindingsFixture(t)
			title := "Rollback safety audit"
			planRes := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
				"title":     title,
				"goal":      "Survive hub rollback",
				"role":      "worker",
				"machine":   "box",
				"cwd":       "/code/app",
				"workspace": "none",
				"why":       "box has the repo",
				"prompt":    "Audit read-only.",
				"done_when": []string{"Audit complete"},
				"readonly":  true,
			}}})
			if planRes.IsError {
				t.Fatalf("task_plan failed: %+v", planRes)
			}
			todoID, sessionID := waitPlannedTodoAgent(t, store, title)
			saved := savedInvestigationJSON(t, store, todoID)
			if !strings.Contains(saved, `"required":true`) || !strings.Contains(saved, `"items":[]`) {
				t.Fatalf("initial row missing required/items[]: %s", saved)
			}

			// Simulate an older hub stripping the unknown "required" field while preserving "items":[].
			store.mu.Lock()
			sup := store.sups[todoID]
			sup.InvestigationFindings = json.RawMessage(`{"version":0,"round":0,"items":[]}`)
			store.sups[todoID] = sup
			store.mu.Unlock()

			fx.s = newServiceWithStore(t, fx, store)
			setSessionState(fx.hub, "box", sessionID, proto.StatusWorking, false)

			if accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Attempt close after rollback.",
				"checks":  []map[string]any{{"criterion": "Audit complete", "met": true, "evidence": "none"}},
			}); !accept.IsError || !strings.Contains(accept.Content[0].Text, "findings_required") {
				t.Fatalf("rollback accepted = %+v, want findings_required", accept)
			}
			if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
				t.Fatalf("rollback PATCH status=%d want=409 body=%s", code, body)
			}
			if cancel := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Attempt live cancel after rollback."}); !cancel.IsError || !strings.Contains(cancel.Content[0].Text, "Review the current investigation") {
				t.Fatalf("rollback live cancel = %+v", cancel)
			}
			setSessionState(fx.hub, "box", sessionID, proto.StatusDone, true)
			if park := fx.tool("conv1", "task_review", legacyParkArgs(todoID)); !park.IsError || !strings.Contains(park.Content[0].Text, "Review the current investigation") {
				t.Fatalf("rollback parked = %+v", park)
			}
			if complete := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !complete.IsError || !strings.Contains(complete.Content[0].Text, "Review the current investigation") {
				t.Fatalf("rollback todo_complete = %+v", complete)
			}
			if dCode, dBody := deleteTodoHTTP(t, fx.s, todoID); dCode != http.StatusConflict || !strings.Contains(dBody, "Review the current investigation") {
				t.Fatalf("rollback DELETE status=%d want=409 body=%s", dCode, dBody)
			}
			if row, err := store.GetTodo(ctx, todoID); err != nil || row.DoneAt != nil {
				t.Fatalf("rollback row closed without report: row=%+v err=%v", row, err)
			}
			if rep := callAgentTool(t, fx.s, "box", sessionID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Post-rollback clean","findings":[]}`)); rep.IsError {
				t.Fatalf("post-rollback clean report failed: %+v", rep)
			}
			if acceptAfter := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Close after post-rollback clean report.",
				"checks":  []map[string]any{{"criterion": "Audit complete", "met": true, "evidence": "Post-rollback clean"}},
			}); acceptAfter.IsError {
				t.Fatalf("post-rollback accept after clean report failed: %+v", acceptAfter)
			}
		})
	})

	t.Run("full_closeout_matrix", func(t *testing.T) {
		shapes := []struct {
			name     string
			required bool
			raw      string
			isLegacy bool
			corrupt  bool
		}{
			{"nil", false, "", true, false},
			{"valid_zero", false, legacyJSON, true, false},
			{"valid_zero_rejections", false, withRejectionsJSON, true, false},
			{"rollback_items_empty", false, `{"version":0,"round":0,"items":[]}`, false, false},
			{"corrupt_items_object", false, `{"version":0,"round":0,"items":{}}`, false, true},
			{"req_valid_zero", true, `{"version":0,"round":0,"required":true,"items":null}`, false, false},
			{"req_valid_zero_rejections", true, `{"version":0,"round":0,"required":true,"items":null,"closeout_rejections":{"count":1,"last_reason":"blocked","last_at":"2026-12-19T10:00:00Z"}}`, false, false},
			{"req_items_empty", true, `{"version":0,"round":0,"required":true,"items":[]}`, false, false},
			{"req_corrupt_items_object", true, `{"version":0,"round":0,"required":true,"items":{}}`, false, true},
		}
		for _, readonly := range []bool{false, true} {
			for _, sh := range shapes {
				name := "ro=" + boolStr(readonly) + "_req=" + boolStr(sh.required) + "_" + sh.name
				t.Run(name, func(t *testing.T) {
					ctx := t.Context()
					now := time.Now().UTC().Truncate(time.Second)
					fx, store := newLegacyFindingsFixture(t)
					ids := map[string]string{
						"accept":   "todo_mx_a_" + name,
						"complete": "todo_mx_c_" + name,
						"patch":    "todo_mx_p_" + name,
						"cancel":   "todo_mx_x_" + name,
					}
					stages := map[string]any{}
					var sessions []proto.Session
					for k, id := range ids {
						seedLegacyInvestigationTodo(t, fx, store, id, 0, sh.raw)
						if readonly {
							stages[id] = map[string]bool{"readonly": true}
						}
						if k == "cancel" {
							sid := "wrk_" + name
							if _, err := store.LinkTodoAgentWithSource(ctx, id, "box", sid, "Worker", "/code/app", "claude", "", "", "", now); err != nil {
								t.Fatal(err)
							}
							sessions = append(sessions, proto.Session{SessionID: sid, MachineID: "box", Status: proto.StatusWorking, Agent: "claude"})
						}
					}
					if len(stages) > 0 {
						if err := store.PutSetting(ctx, db.TodoStagesKey, stages); err != nil {
							t.Fatal(err)
						}
					}
					if len(sessions) > 0 {
						fx.hub.setSessions("box", sessions...)
					}

					// accepted
					wantAcceptBlocked := !sh.isLegacy || readonly
					accept := fx.tool("conv1", "task_review", map[string]any{"todo_id": ids["accept"], "verdict": "accepted", "note": "Matrix close."})
					if accept.IsError != wantAcceptBlocked {
						t.Fatalf("accepted IsError=%t want=%t resp=%+v", accept.IsError, wantAcceptBlocked, accept)
					}
					if wantAcceptBlocked {
						wantMsg := "Review the current investigation"
						if readonly && !sh.corrupt {
							wantMsg = "findings_required"
						}
						if !strings.Contains(accept.Content[0].Text, wantMsg) {
							t.Fatalf("accepted text=%q want %q", accept.Content[0].Text, wantMsg)
						}
					}

					// todo_complete
					wantOtherBlocked := !sh.isLegacy
					complete := fx.tool("conv1", "todo_complete", map[string]any{"id": ids["complete"]})
					if complete.IsError != wantOtherBlocked {
						t.Fatalf("todo_complete IsError=%t want=%t resp=%+v", complete.IsError, wantOtherBlocked, complete)
					}

					// PATCH done=true
					code, body := patchTodoDone(t, fx.s, ids["patch"])
					if wantOtherBlocked && code != http.StatusConflict || !wantOtherBlocked && code != http.StatusOK {
						t.Fatalf("PATCH status=%d wantBlocked=%t body=%s", code, wantOtherBlocked, body)
					}

					// cancelled with live worker
					cancel := fx.tool("conv1", "task_review", map[string]any{"todo_id": ids["cancel"], "verdict": "cancelled", "note": "Matrix cancel."})
					if cancel.IsError != wantOtherBlocked {
						t.Fatalf("cancelled IsError=%t want=%t resp=%+v", cancel.IsError, wantOtherBlocked, cancel)
					}
				})
			}
		}
	})
}

func boolStr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func startPlanIfOpen(t *testing.T, s *assistant.Service, planOut string) {
	t.Helper()
	if !strings.Contains(planOut, "needs the user's Start") {
		return
	}
	planID := cleanupPlanID.FindString(planOut)
	if planID == "" {
		t.Fatalf("open plan output missing plan id: %s", planOut)
	}
	requireCleanupHTTP(t, s, http.MethodPost, "/api/v1/task-plans/"+planID+"/start", map[string]any{})
}

func newRolePipelineFindingsFixture(t *testing.T, collabOn bool) (*dispositionFixture, *legacyFindingsStore) {
	t.Helper()
	fx, store := newLegacyFindingsFixture(t)
	ctx := t.Context()
	if err := store.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":          "server",
		"main":                "conv1",
		"tasks_kernel":        true,
		"collaboration_roles": collabOn,
	}); err != nil {
		t.Fatal(err)
	}
	profiles := models.ModelProfiles{
		Revision: 1,
		Profiles: []assistantwire.ModelProfile{{
			ID:   "test",
			Name: "Test",
			Tiers: map[string]assistantwire.ModelTier{
				"codeinsight": {Launcher: "claude", DisplayName: "Code Insight", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindInvestigate},
				"review":      {Launcher: "claude", DisplayName: "Reviewer", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindReview},
				"dev":         {Launcher: "claude", DisplayName: "Developer", PipelineKind: assistantwire.RolePipelineStageKindImplement, PipelineWorktree: assistantwire.OptionalBoolPtr(false)},
			},
		}},
	}
	if err := store.PutSetting(ctx, models.ModelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "test"}); err != nil {
		t.Fatal(err)
	}
	fx.s = assistant.New(assistant.Options{
		Hub:     fx.hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: fx.hub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	return fx, store
}

func startRolePipelinePlan(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, title string, readonly, multiIssue bool, stages []map[string]any) (todoID, sessionID string) {
	t.Helper()
	task := map[string]any{
		"title":              title,
		"goal":               "Run collaboration pipeline check",
		"role":               "worker",
		"machine":            "box",
		"cwd":                "/code/app",
		"workspace":          "none",
		"why":                "box has the repo",
		"prompt":             "Execute the pipeline.",
		"done_when":          []string{"Pipeline complete"},
		"readonly":           readonly,
		"multi_issue_report": multiIssue,
		"role_pipeline": map[string]any{
			"enabled": true,
			"stages":  stages,
		},
	}
	res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{task}})
	if res.IsError {
		t.Fatalf("task_plan(%s) failed: %+v", title, res)
	}
	startPlanIfOpen(t, fx.s, res.Content[0].Text)
	return waitPlannedTodoAgent(t, store, title)
}

func savedRolePipeline(t *testing.T, store *legacyFindingsStore, todoID string) assistantwire.RolePipeline {
	t.Helper()
	row, err := store.TodoRolePipeline(t.Context(), todoID)
	if err != nil {
		t.Fatalf("TodoRolePipeline(%s): %v", todoID, err)
	}
	var p assistantwire.RolePipeline
	if err := json.Unmarshal(row.Pipeline, &p); err != nil {
		t.Fatalf("unmarshal pipeline(%s): %v", todoID, err)
	}
	p.Revision = row.Revision
	return p
}

func waitActivePipelineSession(t *testing.T, store *legacyFindingsStore, todoID string, stageIndex int, avoidSession string) string {
	t.Helper()
	var got string
	waitWorkspaceCond(t, "active session for pipeline stage", func() bool {
		p := savedRolePipeline(t, store, todoID)
		if p.Current != stageIndex || p.Delivery != nil {
			return false
		}
		agents, err := store.ListAllTodoAgents(t.Context())
		if err != nil {
			return false
		}
		for i := len(agents) - 1; i >= 0; i-- {
			a := agents[i]
			if a.TodoID != todoID || a.ReleasedAt != nil || a.DismissedAt != nil || a.SessionID == "" {
				continue
			}
			if avoidSession != "" && a.SessionID == avoidSession {
				return false
			}
			bound := false
			for _, ss := range p.StageSessions {
				if ss.StageIndex == stageIndex && string(ss.SessionID) == a.SessionID {
					bound = true
					break
				}
			}
			if !bound {
				return false
			}
			got = a.SessionID
			return true
		}
		return false
	})
	return got
}

func postPipelineCancelHTTP(t *testing.T, s *assistant.Service, id string) (int, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/todos/"+id+"/pipeline/cancel", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestLegacyZeroInvestigationFindingsRolePipeline(t *testing.T) {
	head := strings.Repeat("a", 40)
	pureStages := []map[string]any{
		{"role": "@codeinsight", "prompt": "Inspect the repo."},
		{"role": "@review", "prompt": "Review the result."},
	}
	mixedStages := []map[string]any{
		{"role": "@codeinsight", "prompt": "Investigate first."},
		{"role": "@dev", "prompt": "Implement the fix."},
	}

	drivePureReadonly := func(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, title string) (string, string) {
		t.Helper()
		todoID, s0 := startRolePipelinePlan(t, fx, store, title, true, false, pureStages)
		setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
		if saved := savedInvestigationJSON(t, store, todoID); saved != "" {
			t.Fatalf("pure readonly role pipeline initialized investigation_findings: %s", saved)
		}
		// Early acceptance before final stage passes must remain refused.
		early := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID,
			"verdict": "accepted",
			"note":    "Early accept attempt.",
			"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
		})
		if !early.IsError || !strings.Contains(early.Content[0].Text, "findings_required") {
			t.Fatalf("early accepted before final stage = %+v, want findings_required", early)
		}
		// Wrong/unbound session must be refused without advancing Stage 0.
		wrong := callAgentTool(t, fx.s, "box", "sess-wrong-worker", "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"spoof","artifact_ref":"report.md"}`))
		if !wrong.IsError {
			// Verify either tool error or refused text, and pipeline must remain at Stage 0.
			if !strings.Contains(wrong.Content[0].Text, "Nobody receives") && !strings.Contains(wrong.Content[0].Text, "only the current stage worker") {
				t.Fatalf("wrong session report unexpectedly succeeded: %+v", wrong)
			}
		}
		if p := savedRolePipeline(t, store, todoID); p.Current != 0 || p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("wrong session moved pipeline: %+v", p)
		}
		// Linked non-current-stage session must be refused by Reporter with exact message.
		otherSID := "sess-other-linked"
		now := savedRolePipeline(t, store, todoID).CreatedAt
		if _, err := store.LinkTodoAgentWithSource(t.Context(), todoID, "box", otherSID, "Other", "/code/app", "claude", "", "", "", now); err != nil {
			t.Fatal(err)
		}
		setSessionState(fx.hub, "box", otherSID, proto.StatusWorking, false)
		rebuildSvc := func() {
			fx.s = assistant.New(assistant.Options{
				Hub:     fx.hub,
				Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: fx.hub},
				Store:   func() assistant.Store { return store },
				Logf:    func(string, ...any) {},
			})
		}
		rebuildSvc()
		other := callAgentTool(t, fx.s, "box", otherSID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"spoof-linked","artifact_ref":"report.md"}`))
		if !strings.Contains(other.Content[0].Text, "only the current stage worker may report") {
			t.Fatalf("linked non-stage session report = %+v, want only the current stage worker may report", other)
		}
		if p := savedRolePipeline(t, store, todoID); p.Current != 0 || p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("linked non-stage session moved pipeline: %+v", p)
		}
		if err := store.ReleaseTodoAgent(t.Context(), todoID, "box", otherSID, now); err != nil {
			t.Fatal(err)
		}
		setSessionState(fx.hub, "box", otherSID, proto.StatusDone, true)
		rebuildSvc()
		// Stage 0 bound session advances without findings field (Intermediate).
		r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0 done","artifact_ref":"report.md"}`))
		if r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
			t.Fatalf("stage 0 done failed: %+v", r0)
		}
		if p := savedRolePipeline(t, store, todoID); p.Current != 1 || p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("stage 0 did not advance pipeline: %+v", p)
		}
		s1 := waitActivePipelineSession(t, store, todoID, 1, s0)
		setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
		// Stage 1 bound session passes without findings field (WaitReview).
		r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`))
		if r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
			t.Fatalf("stage 1 done failed: %+v", r1)
		}
		if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelinePendingReview {
			t.Fatalf("stage 1 did not reach pending_review: %+v", p)
		}
		// Non-stage done report after PendingReview without findings must still hit findings_required.
		nonStage := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"extra done after pipeline passed"}`))
		if !nonStage.IsError || !strings.Contains(nonStage.Content[0].Text, "findings_required") {
			t.Fatalf("non-stage done after pending_review = %+v, want findings_required", nonStage)
		}
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		return todoID, s1
	}

	t.Run("pure_readonly_pipeline_lifecycle_and_closeout", func(t *testing.T) {
		for _, mode := range []string{"accepted", "todo_complete", "patch", "cancelled", "delete"} {
			t.Run(mode, func(t *testing.T) {
				fx, store := newRolePipelineFindingsFixture(t, true)
				todoID, _ := drivePureReadonly(t, fx, store, "Pure readonly pipeline "+mode)
				switch mode {
				case "accepted":
					res := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID,
						"verdict": "accepted",
						"note":    "Pipeline review passed.",
						"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
					})
					if res.IsError {
						t.Fatalf("accepted failed: %+v", res)
					}
					if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
						t.Fatalf("accepted left pipeline %+v, want completed", p)
					}
				case "todo_complete":
					if res := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); res.IsError {
						t.Fatalf("todo_complete failed: %+v", res)
					}
				case "patch":
					if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusOK {
						t.Fatalf("PATCH done=true status=%d body=%s", code, body)
					}
				case "cancelled":
					res := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Cancel finished pipeline."})
					if res.IsError {
						t.Fatalf("cancelled failed: %+v", res)
					}
				case "delete":
					if code, body := deleteTodoHTTP(t, fx.s, todoID); code != http.StatusOK {
						t.Fatalf("DELETE status=%d body=%s", code, body)
					}
				}
			})
		}
	})

	t.Run("readonly_stage0_writable_pipeline_lifecycle_and_closeout", func(t *testing.T) {
		for _, mode := range []string{"accepted", "todo_complete", "patch", "cancelled"} {
			t.Run(mode, func(t *testing.T) {
				fx, store := newRolePipelineFindingsFixture(t, true)
				todoID, s0 := startRolePipelinePlan(t, fx, store, "Mixed pipeline "+mode, false, false, mixedStages)
				setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
				if saved := savedInvestigationJSON(t, store, todoID); saved != "" {
					t.Fatalf("mixed readonly-stage0 pipeline initialized investigation_findings: %s", saved)
				}
				r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"investigated","artifact_ref":"plan.md"}`))
				if r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
					t.Fatalf("stage 0 done failed: %+v", r0)
				}
				s1 := waitActivePipelineSession(t, store, todoID, 1, s0)
				setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
				r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"implemented","head":"`+head+`"}`))
				if r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
					t.Fatalf("stage 1 done failed: %+v", r1)
				}
				setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
				setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
				switch mode {
				case "accepted":
					res := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID,
						"verdict": "accepted",
						"note":    "Mixed pipeline accepted.",
						"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Commit " + head}},
					})
					if res.IsError {
						t.Fatalf("accepted failed: %+v", res)
					}
					if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
						t.Fatalf("accepted left pipeline %+v, want completed", p)
					}
				case "todo_complete":
					if res := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); res.IsError {
						t.Fatalf("todo_complete failed: %+v", res)
					}
				case "patch":
					if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusOK {
						t.Fatalf("PATCH done=true status=%d body=%s", code, body)
					}
				case "cancelled":
					res := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Cancel mixed pipeline."})
					if res.IsError {
						t.Fatalf("cancelled failed: %+v", res)
					}
				}
			})
		}
	})

	t.Run("negative_controls_fail_closed", func(t *testing.T) {
		t.Run("ordinary_readonly_with_collab_on", func(t *testing.T) {
			fx, store := newRolePipelineFindingsFixture(t, true)
			title := "Ordinary readonly with collab on"
			res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
				"title": title, "goal": "Audit", "role": "worker", "machine": "box", "cwd": "/code/app",
				"workspace": "none", "why": "box", "prompt": "Audit.", "done_when": []string{"Audit done"}, "readonly": true,
			}}})
			if res.IsError {
				t.Fatalf("task_plan failed: %+v", res)
			}
			startPlanIfOpen(t, fx.s, res.Content[0].Text)
			todoID, sid := waitPlannedTodoAgent(t, store, title)
			setSessionState(fx.hub, "box", sid, proto.StatusWorking, false)
			if saved := savedInvestigationJSON(t, store, todoID); !strings.Contains(saved, `"required":true`) || !strings.Contains(saved, `"items":[]`) {
				t.Fatalf("ordinary readonly lost opt-in: %s", saved)
			}
			if r := callAgentTool(t, fx.s, "box", sid, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"no findings"}`)); !r.IsError || !strings.Contains(r.Content[0].Text, "findings_required") {
				t.Fatalf("ordinary readonly done without findings = %+v, want findings_required", r)
			}
			if a := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "accepted", "note": "x", "checks": []map[string]any{{"criterion": "Audit done", "met": true, "evidence": "none"}}}); !a.IsError || !strings.Contains(a.Content[0].Text, "findings_required") {
				t.Fatalf("ordinary readonly accept = %+v, want findings_required", a)
			}
			if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
				t.Fatalf("ordinary readonly PATCH status=%d want=409 body=%s", code, body)
			}
			if c := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "x"}); !c.IsError || !strings.Contains(c.Content[0].Text, "Review the current investigation") {
				t.Fatalf("ordinary readonly cancel = %+v", c)
			}
			setSessionState(fx.hub, "box", sid, proto.StatusDone, true)
			if tc := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !tc.IsError || !strings.Contains(tc.Content[0].Text, "Review the current investigation") {
				t.Fatalf("ordinary readonly todo_complete = %+v", tc)
			}
			if code, body := deleteTodoHTTP(t, fx.s, todoID); code != http.StatusConflict {
				t.Fatalf("ordinary readonly DELETE status=%d want=409 body=%s", code, body)
			}
		})

		t.Run("readonly_pipeline_flag_while_collab_off", func(t *testing.T) {
			fx, store := newRolePipelineFindingsFixture(t, false)
			todoID, sid := startRolePipelinePlan(t, fx, store, "Collab off readonly", true, false, pureStages)
			setSessionState(fx.hub, "box", sid, proto.StatusWorking, false)
			if saved := savedInvestigationJSON(t, store, todoID); !strings.Contains(saved, `"required":true`) || !strings.Contains(saved, `"items":[]`) {
				t.Fatalf("collab-off readonly lost opt-in: %s", saved)
			}
			if r := callAgentTool(t, fx.s, "box", sid, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"no findings"}`)); !r.IsError || !strings.Contains(r.Content[0].Text, "findings_required") {
				t.Fatalf("collab-off done without findings = %+v", r)
			}
			if a := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "accepted", "note": "x", "checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}}}); !a.IsError || !strings.Contains(a.Content[0].Text, "findings_required") {
				t.Fatalf("collab-off accept = %+v, want findings_required", a)
			}
		})

		t.Run("multi_issue_readonly_pipeline_still_requires_findings", func(t *testing.T) {
			fx, store := newRolePipelineFindingsFixture(t, true)
			todoID, s0 := startRolePipelinePlan(t, fx, store, "Multi-issue readonly pipeline", true, true, pureStages)
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if saved := savedInvestigationJSON(t, store, todoID); !strings.Contains(saved, `"required":true`) || !strings.Contains(saved, `"items":[]`) {
				t.Fatalf("multi-issue pipeline lost opt-in: %s", saved)
			}
			if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0","artifact_ref":"report.md"}`)); r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
				t.Fatalf("stage 0 failed: %+v", r0)
			}
			s1 := waitActivePipelineSession(t, store, todoID, 1, s0)
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			// Final stage with explicit findings: [] records version=1 confirmed=1 and unblocks acceptance.
			if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass","findings":[]}`)); r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
				t.Fatalf("stage 1 with findings:[] failed: %+v", r1)
			}
			if saved := savedInvestigationJSON(t, store, todoID); !strings.Contains(saved, `"version":1`) || !strings.Contains(saved, `"confirmed":1`) {
				t.Fatalf("multi-issue final stage did not record findings: %s", saved)
			}
			setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Accepted with findings.",
				"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "findings v1 confirmed"}},
			}); accept.IsError {
				t.Fatalf("multi-issue accept failed: %+v", accept)
			}
		})

		t.Run("multi_issue_readonly_pipeline_without_findings_blocked_on_accept", func(t *testing.T) {
			fx, store := newRolePipelineFindingsFixture(t, true)
			todoID, s0 := startRolePipelinePlan(t, fx, store, "Multi-issue missing findings", true, true, pureStages)
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0","artifact_ref":"report.md"}`)); r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
				t.Fatalf("stage 0 failed: %+v", r0)
			}
			s1 := waitActivePipelineSession(t, store, todoID, 1, s0)
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
				t.Fatalf("stage 1 failed: %+v", r1)
			}
			setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if accept := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID,
				"verdict": "accepted",
				"note":    "Accept without findings.",
				"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
			}); !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
				t.Fatalf("multi-issue pipeline accepted without findings: %+v", accept)
			}
		})

		t.Run("cancelled_readonly_pipeline_stays_fail_closed", func(t *testing.T) {
			fx, store := newRolePipelineFindingsFixture(t, true)
			todoID, s0 := startRolePipelinePlan(t, fx, store, "Cancelled readonly pipeline", true, false, pureStages)
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if code, body := postPipelineCancelHTTP(t, fx.s, todoID); code != http.StatusOK {
				t.Fatalf("cancel pipeline status=%d body=%s", code, body)
			}
			if r := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"after cancel","artifact_ref":"report.md"}`)); !r.IsError || !strings.Contains(r.Content[0].Text, "findings_required") {
				t.Fatalf("done after pipeline cancel = %+v, want findings_required", r)
			}
			if accept := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "accepted", "note": "x", "checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}}}); !accept.IsError || !strings.Contains(accept.Content[0].Text, "findings_required") {
				t.Fatalf("accept after pipeline cancel = %+v, want findings_required", accept)
			}
		})

		t.Run("pipeline_with_v1_unconfirmed_or_corrupt_stays_fail_closed", func(t *testing.T) {
			cases := []struct {
				name string
				raw  string
			}{
				{"v1_unconfirmed", `{"version":1,"round":0,"reported_at":"2026-12-19T10:00:00Z","worker":{"machine_id":"box","session_id":"s1"},"items":[]}`},
				{"corrupt_stale", `{"version":0,"round":0,"items":{}}`},
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					fx, store := newRolePipelineFindingsFixture(t, true)
					todoID, liveSession := drivePureReadonly(t, fx, store, "Pipeline guard "+tc.name)
					store.mu.Lock()
					sup := store.sups[todoID]
					sup.InvestigationFindings = json.RawMessage(tc.raw)
					store.sups[todoID] = sup
					store.mu.Unlock()
					fx.s = assistant.New(assistant.Options{
						Hub:     fx.hub,
						Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: fx.hub},
						Store:   func() assistant.Store { return store },
						Logf:    func(string, ...any) {},
					})
					if accept := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID,
						"verdict": "accepted",
						"note":    "Attempt accept.",
						"checks":  []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
					}); !accept.IsError || !strings.Contains(accept.Content[0].Text, "Review the current investigation") {
						t.Fatalf("%s accepted = %+v", tc.name, accept)
					}
					if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !comp.IsError || !strings.Contains(comp.Content[0].Text, "Review the current investigation") {
						t.Fatalf("%s todo_complete = %+v", tc.name, comp)
					}
					if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
						t.Fatalf("%s PATCH status=%d want=409 body=%s", tc.name, code, body)
					}
					if code, body := deleteTodoHTTP(t, fx.s, todoID); code != http.StatusConflict {
						t.Fatalf("%s DELETE status=%d want=409 body=%s", tc.name, code, body)
					}
					if tc.name == "corrupt_stale" {
						// Live worker must stay blocked on corrupt Stale cancel (stopped workers follow staleInvestigationCancelAllowed).
						setSessionState(fx.hub, "box", liveSession, proto.StatusWorking, false)
						if c := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "x"}); !c.IsError || !strings.Contains(c.Content[0].Text, "Review the current investigation") {
							t.Fatalf("%s cancelled = %+v", tc.name, c)
						}
					}
				})
			}
		})
	})
}

// reopenRolePipelineStore forwards only platform.Store, todohandoff.Store and role-pipeline
// persistence, deliberately omitting todoStore so reopenTodo exercises editTodo's in-memory path
// without requiring Postgres topology.Store while keeping RolePipeline rows durable with CAS.
type reopenRolePipelineStore struct {
	base                    *legacyFindingsStore
	mu                      sync.Mutex
	plans                   map[string]db.TaskPlanRow
	handoffs                []db.TodoContextHandoffRow
	putPipelineErr          error
	putPipelineConflictOnce bool
}

var _ assistant.Store = (*reopenRolePipelineStore)(nil)

func (s *reopenRolePipelineStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	return s.base.Setting(ctx, key, out)
}
func (s *reopenRolePipelineStore) PutSetting(ctx context.Context, key string, v any) error {
	return s.base.PutSetting(ctx, key, v)
}
func (s *reopenRolePipelineStore) PutPlacement(ctx context.Context, r db.PlacementRow) error {
	return s.base.PutPlacement(ctx, r)
}
func (s *reopenRolePipelineStore) PutModelRouting(ctx context.Context, r db.ModelRoutingRow) error {
	return s.base.PutModelRouting(ctx, r)
}
func (s *reopenRolePipelineStore) CreateTaskPlan(ctx context.Context, p db.TaskPlanRow) error {
	if err := s.base.CreateTaskPlan(ctx, p); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plans == nil {
		s.plans = map[string]db.TaskPlanRow{}
	}
	cp := p
	cp.Tasks = append(json.RawMessage(nil), p.Tasks...)
	s.plans[p.ID] = cp
	return nil
}
func (s *reopenRolePipelineStore) TaskPlan(ctx context.Context, id string) (*db.TaskPlanRow, error) {
	return s.base.TaskPlan(ctx, id)
}
func (s *reopenRolePipelineStore) TaskPlansByID(ctx context.Context, ids []string) ([]db.TaskPlanRow, error) {
	return s.base.TaskPlansByID(ctx, ids)
}
func (s *reopenRolePipelineStore) TaskPlans(ctx context.Context, conversation string) ([]db.TaskPlanRow, error) {
	return s.base.TaskPlans(ctx, conversation)
}
func (s *reopenRolePipelineStore) UpdateTaskPlan(ctx context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
	ok, err := s.base.UpdateTaskPlan(ctx, id, from, to, tasks, at)
	if !ok || err != nil {
		return ok, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, exists := s.plans[id]; exists {
		cur.State = to
		cur.Tasks = append(json.RawMessage(nil), tasks...)
		cur.UpdatedAt = at
		s.plans[id] = cur
	}
	return true, nil
}
func (s *reopenRolePipelineStore) TaskPlansMadeSince(_ context.Context, since time.Time) ([]db.TaskPlanRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.TaskPlanRow, 0, len(s.plans))
	for _, row := range s.plans {
		if !row.CreatedAt.Before(since) {
			cp := row
			cp.Tasks = append(json.RawMessage(nil), row.Tasks...)
			out = append(out, cp)
		}
	}
	return out, nil
}
func (s *reopenRolePipelineStore) AppendFeed(ctx context.Context, f db.FeedRow) error {
	return s.base.AppendFeed(ctx, f)
}
func (s *reopenRolePipelineStore) Feed(ctx context.Context, conversation string, since time.Time, limit int) ([]db.FeedRow, error) {
	return s.base.Feed(ctx, conversation, since, limit)
}
func (s *reopenRolePipelineStore) FeedItem(ctx context.Context, id string) (*db.FeedRow, error) {
	return s.base.FeedItem(ctx, id)
}
func (s *reopenRolePipelineStore) MarkFeedSent(ctx context.Context, kind, ref string, at time.Time, patch json.RawMessage) ([]db.FeedRow, error) {
	return s.base.MarkFeedSent(ctx, kind, ref, at, patch)
}
func (s *reopenRolePipelineStore) FeedByRef(ctx context.Context, ref string, kinds []string, limit int) ([]db.FeedRow, error) {
	return s.base.FeedByRef(ctx, ref, kinds, limit)
}
func (s *reopenRolePipelineStore) TodoRolePipeline(ctx context.Context, todoID string) (*db.TodoRolePipelineRow, error) {
	return s.base.TodoRolePipeline(ctx, todoID)
}
func (s *reopenRolePipelineStore) TodoRolePipelines(ctx context.Context, todoIDs []string) ([]*db.TodoRolePipelineRow, error) {
	return s.base.TodoRolePipelines(ctx, todoIDs)
}
func (s *reopenRolePipelineStore) PutTodoRolePipeline(ctx context.Context, todoID string, pipeline json.RawMessage, expectedRevision int64, at time.Time) (*db.TodoRolePipelineRow, error) {
	s.mu.Lock()
	err := s.putPipelineErr
	conflict := s.putPipelineConflictOnce
	if conflict {
		s.putPipelineConflictOnce = false
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, db.ErrTodoRolePipelineConflict
	}
	return s.base.PutTodoRolePipeline(ctx, todoID, pipeline, expectedRevision, at)
}
func (s *reopenRolePipelineStore) setPipelineErr(err error) {
	s.mu.Lock()
	s.putPipelineErr = err
	s.mu.Unlock()
}
func (s *reopenRolePipelineStore) armPipelineConflictOnce() {
	s.mu.Lock()
	s.putPipelineConflictOnce = true
	s.mu.Unlock()
}
func (s *reopenRolePipelineStore) DeleteTodoRolePipeline(ctx context.Context, todoID string) error {
	return s.base.DeleteTodoRolePipeline(ctx, todoID)
}
func (s *reopenRolePipelineStore) CreateTodoContextHandoff(_ context.Context, r db.TodoContextHandoffRow) (*db.TodoContextHandoffRow, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.OperationID != "" {
		for i := range s.handoffs {
			if s.handoffs[i].TodoID == r.TodoID && s.handoffs[i].OperationID == r.OperationID {
				cp := s.handoffs[i]
				return &cp, false, nil
			}
		}
	}
	s.handoffs = append(s.handoffs, r)
	cp := r
	return &cp, true, nil
}
func (s *reopenRolePipelineStore) UpdateTodoContextHandoffDelivery(_ context.Context, id, targetMachine, targetSession, targetAgent, status, deliveryError string, at time.Time) (*db.TodoContextHandoffRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.handoffs {
		if s.handoffs[i].ID == id {
			s.handoffs[i].TargetMachine = targetMachine
			s.handoffs[i].TargetSession = targetSession
			s.handoffs[i].TargetAgent = targetAgent
			s.handoffs[i].DeliveryStatus = status
			s.handoffs[i].DeliveryError = deliveryError
			s.handoffs[i].UpdatedAt = at
			cp := s.handoffs[i]
			return &cp, nil
		}
	}
	return nil, nil
}
func (s *reopenRolePipelineStore) GetTodoContextHandoff(_ context.Context, id string) (*db.TodoContextHandoffRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.handoffs {
		if s.handoffs[i].ID == id {
			cp := s.handoffs[i]
			return &cp, nil
		}
	}
	return nil, nil
}
func (s *reopenRolePipelineStore) GetTodoContextHandoffByOperation(_ context.Context, todoID, operationID string) (*db.TodoContextHandoffRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.handoffs {
		if s.handoffs[i].TodoID == todoID && s.handoffs[i].OperationID == operationID {
			cp := s.handoffs[i]
			return &cp, nil
		}
	}
	return nil, nil
}
func (s *reopenRolePipelineStore) ListTodoContextHandoffs(_ context.Context, todoID string) ([]db.TodoContextHandoffRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.TodoContextHandoffRow
	for i := len(s.handoffs) - 1; i >= 0; i-- {
		if s.handoffs[i].TodoID == todoID {
			out = append(out, s.handoffs[i])
		}
	}
	return out, nil
}

type reopenFailStartHub struct {
	*readonlyFollowupHub
	mu             sync.Mutex
	failStart      error
	failSend       error
	onStart        func()
	onSend         func()
	startCalls     int
	sendCalls      int
	interruptCalls int
}

func (h *reopenFailStartHub) counts() (starts, sends int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.startCalls, h.sendCalls
}

func (h *reopenFailStartHub) interruptCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.interruptCalls
}

func (h *reopenFailStartHub) resetCounts() {
	h.mu.Lock()
	h.startCalls, h.sendCalls, h.interruptCalls = 0, 0, 0
	h.mu.Unlock()
}

func (h *reopenFailStartHub) setFailSend(err error) {
	h.mu.Lock()
	h.failSend = err
	h.mu.Unlock()
}

func (h *reopenFailStartHub) Tell(event string, params any) error {
	if event == assistantwire.EventFleetInteraction {
		if fi, ok := params.(assistantwire.FleetInteraction); ok {
			select {
			case h.ixCh <- fi.Interaction:
			default:
			}
		}
	}
	return h.readonlyFollowupHub.Tell(event, params)
}

func (h *reopenFailStartHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	if p.Method == assistantwire.DeviceSessionStart || p.Method == devicewire.MethodStartBackendSession {
		h.mu.Lock()
		h.startCalls++
		fail := h.failStart
		cb := h.onStart
		h.mu.Unlock()
		if cb != nil {
			cb()
		}
		if fail != nil {
			return nil, fail
		}
	}
	if p.Method == "session.interrupt" {
		var m map[string]any
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &m)
		sid, _ := m["session_id"].(string)
		h.mu.Lock()
		h.interruptCalls++
		h.mu.Unlock()
		h.resumeFakeHub.mu.Lock()
		for i := range h.resumeFakeHub.sessions[p.Device] {
			if h.resumeFakeHub.sessions[p.Device][i].SessionID == sid {
				h.resumeFakeHub.sessions[p.Device][i].Status = proto.StatusIdle
				h.resumeFakeHub.sessions[p.Device][i].State = proto.StateIdle
				break
			}
		}
		h.resumeFakeHub.mu.Unlock()
		return json.RawMessage(`{"settled":true}`), nil
	}
	if p.Method == assistantwire.DeviceSessionSend || p.Method == assistantwire.DeviceSessionSendOnce {
		h.mu.Lock()
		h.sendCalls++
		fail := h.failSend
		cb := h.onSend
		h.mu.Unlock()
		if cb != nil {
			cb()
		}
		if fail != nil {
			return nil, fail
		}
	}
	if p.Method == assistantwire.DeviceSessionStart || p.Method == devicewire.MethodStartBackendSession {
		var m map[string]any
		b, _ := json.Marshal(p.Params)
		_ = json.Unmarshal(b, &m)
		if rsid, _ := m["resume_session_id"].(string); rsid != "" {
			h.wsMu.Lock()
			h.backendStarts = append(h.backendStarts, m)
			h.wsMu.Unlock()
			h.resumeFakeHub.mu.Lock()
			var resumed proto.Session
			found := false
			for i := range h.resumeFakeHub.sessions[p.Device] {
				if h.resumeFakeHub.sessions[p.Device][i].SessionID == rsid {
					h.resumeFakeHub.sessions[p.Device][i].Status = proto.StatusWorking
					h.resumeFakeHub.sessions[p.Device][i].State = proto.StateWorking
					h.resumeFakeHub.sessions[p.Device][i].Archived = false
					h.resumeFakeHub.sessions[p.Device][i].Capabilities = &proto.SessionCapabilities{Read: true, Send: true}
					resumed = h.resumeFakeHub.sessions[p.Device][i]
					found = true
					break
				}
			}
			h.resumeFakeHub.mu.Unlock()
			if found {
				return json.Marshal(map[string]any{"session": resumed})
			}
		}
		launcher, _ := m["launcher"].(string)
		agent, _ := m["agent"].(string)
		if launcher == "codex" || agent == "codex" {
			h.wsMu.Lock()
			h.backendStarts = append(h.backendStarts, m)
			h.nextSessionSeq++
			sid := "sess-codex-" + time.Now().Format("150405.000000000")
			h.wsMu.Unlock()
			cwd, _ := m["cwd"].(string)
			sess := proto.Session{
				SessionID: sid, MachineID: p.Device, Agent: "codex", Launcher: "codex",
				Cwd: cwd, Status: proto.StatusWorking, State: proto.StateWorking, StartedByPersona: true, UpdatedAt: time.Now().UTC(),
			}
			h.resumeFakeHub.mu.Lock()
			h.resumeFakeHub.sessions[p.Device] = append(h.resumeFakeHub.sessions[p.Device], sess)
			h.resumeFakeHub.mu.Unlock()
			return json.Marshal(map[string]any{"session": sess})
		}
	}
	return h.readonlyFollowupHub.DeviceCall(ctx, p)
}

type httpTodoSnapshot struct {
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	DoneAt *time.Time `json:"done_at"`
	Agents []struct {
		SessionID   string     `json:"session_id"`
		ReleasedAt  *time.Time `json:"released_at"`
		DismissedAt *time.Time `json:"dismissed_at"`
	} `json:"agents"`
	Supervision *struct {
		State         string          `json:"state"`
		FollowedUpAt  *time.Time      `json:"followed_up_at"`
		Investigation json.RawMessage `json:"investigation_findings"`
	} `json:"supervision"`
}

func getHTTPTodo(t *testing.T, s *assistant.Service, todoID string) (httpTodoSnapshot, bool) {
	t.Helper()
	code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos status=%d body=%s", code, body)
	}
	var resp struct {
		Todos []httpTodoSnapshot `json:"todos"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode /api/v1/todos: %v", err)
	}
	for _, td := range resp.Todos {
		if td.ID == todoID {
			return td, true
		}
	}
	return httpTodoSnapshot{}, false
}

func waitHTTPTodoByTitle(t *testing.T, s *assistant.Service, title string) (string, string) {
	t.Helper()
	var todoID, sid string
	waitWorkspaceCond(t, "todo agent for "+title, func() bool {
		code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
		if code != http.StatusOK {
			return false
		}
		var resp struct {
			Todos []httpTodoSnapshot `json:"todos"`
		}
		if json.Unmarshal(body, &resp) != nil {
			return false
		}
		for _, td := range resp.Todos {
			if td.Title != title {
				continue
			}
			for i := len(td.Agents) - 1; i >= 0; i-- {
				a := td.Agents[i]
				if a.SessionID != "" && a.ReleasedAt == nil && a.DismissedAt == nil {
					todoID, sid = td.ID, a.SessionID
					return true
				}
			}
		}
		return false
	})
	return todoID, sid
}

func waitHTTPActiveSession(t *testing.T, s *assistant.Service, todoID, avoidSession string) string {
	t.Helper()
	var got string
	waitWorkspaceCond(t, "new active session for "+todoID, func() bool {
		td, ok := getHTTPTodo(t, s, todoID)
		if !ok {
			return false
		}
		for i := len(td.Agents) - 1; i >= 0; i-- {
			a := td.Agents[i]
			if a.SessionID != "" && a.ReleasedAt == nil && a.DismissedAt == nil && a.SessionID != avoidSession {
				got = a.SessionID
				return true
			}
		}
		return false
	})
	return got
}

func waitHTTPPipelineStageSession(t *testing.T, s *assistant.Service, store *legacyFindingsStore, todoID string, stageIndex int, minRev int64, avoidSession string) string {
	t.Helper()
	var got string
	waitWorkspaceCond(t, "pipeline stage session for "+todoID, func() bool {
		p := savedRolePipeline(t, store, todoID)
		if p.Revision <= minRev || p.Current != stageIndex || p.Delivery != nil {
			return false
		}
		td, ok := getHTTPTodo(t, s, todoID)
		if !ok {
			return false
		}
		for i := len(td.Agents) - 1; i >= 0; i-- {
			a := td.Agents[i]
			if a.SessionID == "" || a.ReleasedAt != nil || a.DismissedAt != nil || (avoidSession != "" && a.SessionID == avoidSession) {
				continue
			}
			for _, ss := range p.StageSessions {
				if ss.StageIndex == stageIndex && string(ss.SessionID) == a.SessionID {
					got = a.SessionID
					return true
				}
			}
		}
		return false
	})
	return got
}

func newReopenRolePipelineFixture(t *testing.T) (*dispositionFixture, *legacyFindingsStore, *reopenFailStartHub) {
	t.Helper()
	fx, base, _, hub := newReopenRolePipelineFixtureWithStore(t)
	return fx, base, hub
}

func newReopenRolePipelineFixtureWithStore(t *testing.T) (*dispositionFixture, *legacyFindingsStore, *reopenRolePipelineStore, *reopenFailStartHub) {
	t.Helper()
	base := &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()}
	store := &reopenRolePipelineStore{base: base}
	fx := newDispositionFixture(t)
	hub := &reopenFailStartHub{readonlyFollowupHub: fx.hub}
	fx.hub = hub.readonlyFollowupHub
	ctx := t.Context()
	if err := base.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":          "server",
		"main":                "conv1",
		"tasks_kernel":        true,
		"collaboration_roles": true,
	}); err != nil {
		t.Fatal(err)
	}
	profiles := models.ModelProfiles{
		Revision: 1,
		Profiles: []assistantwire.ModelProfile{{
			ID:   "test",
			Name: "Test",
			Tiers: map[string]assistantwire.ModelTier{
				"codeinsight": {Launcher: "claude", DisplayName: "Code Insight", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindInvestigate},
				"review":      {Launcher: "claude", DisplayName: "Reviewer", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindReview},
				"codexreview": {Launcher: "codex", Runtime: "codex", DisplayName: "Codex Reviewer", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindReview},
				"dev":         {Launcher: "claude", DisplayName: "Developer", PipelineKind: assistantwire.RolePipelineStageKindImplement, PipelineWorktree: assistantwire.OptionalBoolPtr(false)},
			},
		}},
	}
	if err := base.PutSetting(ctx, models.ModelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	if err := base.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "test"}); err != nil {
		t.Fatal(err)
	}
	fx.s = assistant.New(assistant.Options{
		Hub:     hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: hub.readonlyFollowupHub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	t.Cleanup(fx.s.Close)
	return fx, base, store, hub
}

func setSessionStopped(hub *readonlyFollowupHub, machine, sessionID string) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for i := range hub.sessions[machine] {
		if hub.sessions[machine][i].SessionID == sessionID {
			hub.sessions[machine][i].Status = proto.StatusOffline
			hub.sessions[machine][i].State = proto.StateIdle
			hub.sessions[machine][i].Archived = false
			hub.sessions[machine][i].Capabilities = &proto.SessionCapabilities{Read: true, Send: false, StopCause: proto.StopTaskCompleted}
			return
		}
	}
}

func startRolePipelineHTTP(t *testing.T, fx *dispositionFixture, title string, stages []map[string]any) (string, string) {
	t.Helper()
	res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title": title, "goal": "Round 1 readonly pipeline", "role": "worker",
		"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
		"prompt": "Execute the pipeline.", "done_when": []string{"Pipeline complete"},
		"readonly":      true,
		"role_pipeline": map[string]any{"enabled": true, "stages": stages},
	}}})
	if res.IsError {
		t.Fatalf("task_plan(%s) failed: %+v", title, res)
	}
	startPlanIfOpen(t, fx.s, res.Content[0].Text)
	return waitHTTPTodoByTitle(t, fx.s, title)
}

func setSessionIdle(hub *readonlyFollowupHub, machine, sessionID string) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for i := range hub.sessions[machine] {
		if hub.sessions[machine][i].SessionID == sessionID {
			hub.sessions[machine][i].Status = proto.StatusIdle
			hub.sessions[machine][i].State = proto.StateIdle
			hub.sessions[machine][i].Archived = false
			hub.sessions[machine][i].Capabilities = &proto.SessionCapabilities{Read: true, Send: true}
			return
		}
	}
}

func runToolAutoApprove(t *testing.T, fx *dispositionFixture, conv, name string, args map[string]any) proto.ToolResult {
	t.Helper()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case ix := <-fx.hub.ixCh:
				allow := true
				raw, _ := json.Marshal(proto.Resolution{Allow: &allow})
				_, _ = fx.s.Action(context.Background(), assistant.Action{Op: "answer", InteractionID: ix.ID, Answer: raw})
			case <-stop:
				return
			}
		}
	}()
	res := fx.tool(conv, name, args)
	close(stop)
	wg.Wait()
	return res
}

func postConversationRouteHTTP(t *testing.T, s *assistant.Service, todoID, text string) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"todo_id": todoID, "text": text})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/assistant/conversations/conv1/route", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func postTodoLinkAgentHTTP(t *testing.T, s *assistant.Service, todoID, machine, sid, cwd, agent string) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"title": "Replacement", "cwd": cwd, "agent": agent})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/todos/"+todoID+"/agents/"+machine+"/"+sid, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func postPipelineHotSwapHTTP(t *testing.T, s *assistant.Service, todoID string, body map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/todos/"+todoID+"/pipeline/hot-swap", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func postTodoHandoffHTTP(t *testing.T, s *assistant.Service, todoID string, body map[string]any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/todos/"+todoID+"/handoff", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func patchTodoOpenHTTP(t *testing.T, s *assistant.Service, todoID string) (int, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/v1/todos/"+todoID, strings.NewReader(`{"done":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func setCollabRolesSetting(t *testing.T, s *assistant.Service, on bool) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"machine_id": "server", "main": "conv1", "collaboration_roles": on})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/assistant", strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/assistant collaboration_roles=%t status=%d body=%s", on, w.Code, w.Body.String())
	}
}

func TestLegacyZeroInvestigationFindingsRolePipelineReopenContinuation(t *testing.T) {
	head := strings.Repeat("a", 40)
	pureStages := []map[string]any{
		{"role": "@codeinsight", "prompt": "Inspect the repo."},
		{"role": "@review", "prompt": "Review the result."},
	}

	driveAndCloseRound1 := func(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, title, closeMode string) (todoID, s0, s1 string, rev int64) {
		t.Helper()
		res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title": title, "goal": "Round 1 readonly pipeline", "role": "worker",
			"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
			"prompt": "Inspect the repository.", "done_when": []string{"Pipeline complete"},
			"readonly":      true,
			"role_pipeline": map[string]any{"enabled": true, "stages": pureStages},
		}}})
		if res.IsError {
			t.Fatalf("round 1 task_plan failed: %+v", res)
		}
		startPlanIfOpen(t, fx.s, res.Content[0].Text)
		todoID, s0 = waitHTTPTodoByTitle(t, fx.s, title)
		setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
		r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0 done","artifact_ref":"report.md"}`))
		if r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
			t.Fatalf("round 1 stage 0 done failed: %+v", r0)
		}
		s1 = waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, 0, s0)
		setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
		r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`))
		if r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
			t.Fatalf("round 1 stage 1 done failed: %+v", r1)
		}
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		switch closeMode {
		case "accepted":
			if acc := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Round 1 accepted.",
				"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
			}); acc.IsError {
				t.Fatalf("round 1 accepted failed: %+v", acc)
			}
			if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
				t.Fatalf("round 1 accepted pipeline state=%s, want completed", p.State)
			}
		case "todo_complete":
			if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
				t.Fatalf("round 1 todo_complete failed: %+v", comp)
			}
			if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelinePendingReview {
				t.Fatalf("round 1 todo_complete pipeline state=%s, want pending_review", p.State)
			}
		case "patch":
			if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusOK {
				t.Fatalf("round 1 PATCH done=true status=%d body=%s", code, body)
			}
			if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelinePendingReview {
				t.Fatalf("round 1 patch pipeline state=%s, want pending_review", p.State)
			}
		default:
			t.Fatalf("unknown closeMode %q", closeMode)
		}
		td, ok := getHTTPTodo(t, fx.s, todoID)
		if !ok || td.DoneAt == nil {
			t.Fatalf("round 1 todo %s did not close: %+v", todoID, td)
		}
		return todoID, s0, s1, savedRolePipeline(t, store, todoID).Revision
	}

	assertRound2FailClosedThenClose := func(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, todoID, s2 string, wantPipeline assistantwire.RolePipelineState, expectPreInit bool) {
		t.Helper()
		if p := savedRolePipeline(t, store, todoID); p.State != wantPipeline {
			t.Fatalf("round 2 altered prior pipeline state=%s, want %s", p.State, wantPipeline)
		}
		td, ok := getHTTPTodo(t, fx.s, todoID)
		if !ok || td.DoneAt != nil || td.Supervision == nil {
			t.Fatalf("round 2 todo not open/supervised: %+v", td)
		}
		inv := string(td.Supervision.Investigation)
		if expectPreInit && (!strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) || !strings.Contains(inv, `"version":0`)) {
			t.Fatalf("round 2 investigation_findings = %s, want version=0 required=true items=[]", inv)
		}
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Attempt accept without findings.",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
		}); !acc.IsError || !strings.Contains(acc.Content[0].Text, "findings_required") {
			t.Fatalf("round 2 accept without findings = %+v, want findings_required", acc)
		}
		if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
			t.Fatalf("round 2 PATCH done=true status=%d want=409 body=%s", code, body)
		}
		setSessionState(fx.hub, "box", s2, proto.StatusWorking, false)
		if c := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Attempt cancel."}); !c.IsError || !strings.Contains(c.Content[0].Text, "Review the current investigation") {
			t.Fatalf("round 2 cancel without findings = %+v", c)
		}
		setSessionState(fx.hub, "box", s2, proto.StatusDone, true)
		if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !comp.IsError || !strings.Contains(comp.Content[0].Text, "Review the current investigation") {
			t.Fatalf("round 2 todo_complete without findings = %+v", comp)
		}
		if code, body := deleteTodoHTTP(t, fx.s, todoID); code != http.StatusConflict {
			t.Fatalf("round 2 DELETE status=%d want=409 body=%s", code, body)
		}
		setSessionState(fx.hub, "box", s2, proto.StatusWorking, false)
		if rep := callAgentTool(t, fx.s, "box", s2, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"no findings"}`)); !rep.IsError || !strings.Contains(rep.Content[0].Text, "findings_required") {
			t.Fatalf("round 2 done without findings = %+v, want findings_required", rep)
		}
		td, _ = getHTTPTodo(t, fx.s, todoID)
		if inv = string(td.Supervision.Investigation); !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
			t.Fatalf("round 2 rejected done report did not persist required/items: %s", inv)
		}
		if rep := callAgentTool(t, fx.s, "box", s2, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"verified clean","findings":[]}`)); rep.IsError {
			t.Fatalf("round 2 done with findings:[] failed: %+v", rep)
		}
		td, _ = getHTTPTodo(t, fx.s, todoID)
		if inv = string(td.Supervision.Investigation); !strings.Contains(inv, `"version":1`) || !strings.Contains(inv, `"confirmed":1`) || !strings.Contains(inv, `"required":true`) {
			t.Fatalf("round 2 findings after report = %s, want version=1 confirmed=1 required=true", inv)
		}
		setSessionState(fx.hub, "box", s2, proto.StatusDone, true)
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Round 2 accepted after findings.",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "findings v1 confirmed"}},
		}); acc.IsError {
			t.Fatalf("round 2 accept after findings failed: %+v", acc)
		}
	}

	wantStateFor := func(closeMode string) assistantwire.RolePipelineState {
		if closeMode == "accepted" {
			return assistantwire.RolePipelineCompleted
		}
		return assistantwire.RolePipelinePendingReview
	}

	t.Run("continues_ordinary_readonly_after_close", func(t *testing.T) {
		for _, closeMode := range []string{"accepted", "todo_complete", "patch"} {
			t.Run(closeMode, func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Continues reopen "+closeMode, closeMode)
				res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
					"title": "Follow-up readonly " + closeMode, "goal": "Second readonly round", "role": "worker",
					"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
					"prompt": "Audit again in round 2.", "done_when": []string{"Pipeline complete"},
					"readonly": true, "continues": todoID, "continues_why": "Follow-up readonly round after prior pipeline closed.",
				}}})
				if res.IsError {
					t.Fatalf("round 2 task_plan continues failed: %+v", res)
				}
				startPlanIfOpen(t, fx.s, res.Content[0].Text)
				s2 := waitHTTPActiveSession(t, fx.s, todoID, s1)
				assertRound2FailClosedThenClose(t, fx, store, todoID, s2, wantStateFor(closeMode), true)
			})
		}
	})

	t.Run("owner_handoff_readonly_after_close", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			closeMode   string
			launcher    string
			tier        string
			permission  string
			predPlanMod bool
		}{
			{"accepted", "accepted", "claude", "", "plan", false},
			{"todo_complete", "todo_complete", "claude", "", "plan", false},
			{"patch", "patch", "claude", "", "", true},
			{"patch_readonly_tier", "patch", "", "codeinsight", "", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Handoff reopen "+tc.name, tc.closeMode)
				if tc.predPlanMod {
					fx.hub.mu.Lock()
					for i := range fx.hub.sessions["box"] {
						if fx.hub.sessions["box"][i].SessionID == s1 {
							fx.hub.sessions["box"][i].PermissionMode = "plan"
						}
					}
					fx.hub.mu.Unlock()
				}
				fx.hub.wsMu.Lock()
				startsBefore := len(fx.hub.backendStarts)
				fx.hub.wsMu.Unlock()
				req := map[string]any{"machine": "box", "prompt": "Continue readonly round 2."}
				if tc.launcher != "" {
					req["launcher"] = tc.launcher
				}
				if tc.tier != "" {
					req["tier"] = tc.tier
				}
				if tc.permission != "" {
					req["permission"] = tc.permission
				}
				if code, body := postTodoHandoffHTTP(t, fx.s, todoID, req); code != http.StatusOK {
					t.Fatalf("POST handoff status=%d body=%s", code, body)
				}
				fx.hub.wsMu.Lock()
				if len(fx.hub.backendStarts) <= startsBefore {
					fx.hub.wsMu.Unlock()
					t.Fatalf("handoff did not launch a replacement worker")
				}
				launchPrompt, _ := fx.hub.backendStarts[len(fx.hub.backendStarts)-1]["prompt"].(string)
				fx.hub.wsMu.Unlock()
				if !strings.Contains(launchPrompt, "findings") {
					t.Fatalf("handoff prompt omitted investigation reporting instructions: %q", launchPrompt)
				}
				s2 := waitHTTPActiveSession(t, fx.s, todoID, s1)
				assertRound2FailClosedThenClose(t, fx, store, todoID, s2, wantStateFor(tc.closeMode), true)
			})
		}

		t.Run("owner_handoff_rejected_start_leaves_closed_pipeline_intact", func(t *testing.T) {
			fx, store, hub := newReopenRolePipelineFixture(t)
			todoID, _, _, _ := driveAndCloseRound1(t, fx, store, "Handoff rejected", "accepted")
			hub.failStart = errors.New("node refused session start")
			code, body := postTodoHandoffHTTP(t, fx.s, todoID, map[string]any{
				"machine": "box", "launcher": "claude", "permission": "plan", "prompt": "Should fail.",
			})
			if code != http.StatusConflict || !strings.Contains(body, "target_start_rejected") {
				t.Fatalf("rejected handoff status=%d body=%s, want 409 target_start_rejected", code, body)
			}
			td, ok := getHTTPTodo(t, fx.s, todoID)
			if !ok || td.DoneAt == nil {
				t.Fatalf("rejected handoff reopened todo: %+v", td)
			}
			if td.Supervision == nil || td.Supervision.FollowedUpAt == nil || !strings.Contains(string(td.Supervision.Investigation), `"required":true`) || !strings.Contains(string(td.Supervision.Investigation), `"items":[]`) {
				t.Fatalf("rejected handoff missing write-ahead boundary/required investigation: %+v", td.Supervision)
			}
			if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
				t.Fatalf("rejected handoff altered prior pipeline state=%s, want completed", p.State)
			}
		})
	})

	t.Run("continues_with_new_role_pipeline_clears_old_state", func(t *testing.T) {
		for _, closeMode := range []string{"accepted", "todo_complete"} {
			t.Run(closeMode, func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, oldS0, oldS1, oldRev := driveAndCloseRound1(t, fx, store, "Pipeline replace "+closeMode, closeMode)
				res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
					"title": "Round 2 pipeline " + closeMode, "goal": "Second pipeline round", "role": "worker",
					"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
					"prompt": "Run round 2 pipeline.", "done_when": []string{"Pipeline complete"},
					"readonly": true, "continues": todoID, "continues_why": "Follow-up readonly round after prior pipeline closed.",
					"role_pipeline": map[string]any{"enabled": true, "stages": pureStages},
				}}})
				if res.IsError {
					t.Fatalf("round 2 pipeline task_plan failed: %+v", res)
				}
				startPlanIfOpen(t, fx.s, res.Content[0].Text)
				s0 := waitHTTPPipelineStageSession(t, fx.s, store, todoID, 0, oldRev, oldS1)
				p := savedRolePipeline(t, store, todoID)
				if p.Revision <= oldRev || p.State != assistantwire.RolePipelineRunning || p.Current != 0 || len(p.Attempts) != 0 || len(p.StageHeads) != 0 {
					t.Fatalf("new pipeline kept stale state: %+v (oldRev=%d)", p, oldRev)
				}
				for _, ss := range p.StageSessions {
					if string(ss.SessionID) == oldS0 || string(ss.SessionID) == oldS1 {
						t.Fatalf("new pipeline retained round 1 session %s: %+v", ss.SessionID, p.StageSessions)
					}
				}
				if td, _ := getHTTPTodo(t, fx.s, todoID); td.Supervision != nil && len(td.Supervision.Investigation) != 0 {
					t.Fatalf("round 2 pipeline initialized investigation_findings: %s", td.Supervision.Investigation)
				}
				// Early acceptance before Round 2 stages pass must remain refused.
				if early := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": todoID, "verdict": "accepted", "note": "Too early.",
					"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
				}); !early.IsError || !strings.Contains(early.Content[0].Text, "findings_required") {
					t.Fatalf("round 2 early accept = %+v, want findings_required", early)
				}
				setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
				if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"round 2 stage 0","artifact_ref":"r2.md"}`)); r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
					t.Fatalf("round 2 stage 0 failed: %+v", r0)
				}
				s1 := waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, oldRev, s0)
				setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
				if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"round 2 review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
					t.Fatalf("round 2 stage 1 failed: %+v", r1)
				}
				setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
				setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
				if acc := fx.tool("conv1", "task_review", map[string]any{
					"todo_id": todoID, "verdict": "accepted", "note": "Round 2 pipeline accepted.",
					"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Round 2 stage 1 passed."}},
				}); acc.IsError {
					t.Fatalf("round 2 pipeline accept failed: %+v", acc)
				}
				if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
					t.Fatalf("round 2 accept pipeline state=%s, want completed", p.State)
				}
			})
		}
	})

	t.Run("continues_while_collab_off_then_reenabled_stays_fail_closed", func(t *testing.T) {
		fx, store, _ := newReopenRolePipelineFixture(t)
		todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Collab toggle reopen", "accepted")
		setCollabRolesSetting(t, fx.s, false)
		res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title": "Follow-up collab off", "goal": "Reopen while collab off", "role": "worker",
			"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
			"prompt": "Audit while collab off.", "done_when": []string{"Pipeline complete"},
			"readonly": true, "continues": todoID, "continues_why": "Follow-up readonly round after prior pipeline closed.",
		}}})
		if res.IsError {
			t.Fatalf("task_plan while collab off failed: %+v", res)
		}
		startPlanIfOpen(t, fx.s, res.Content[0].Text)
		s2 := waitHTTPActiveSession(t, fx.s, todoID, s1)
		setCollabRolesSetting(t, fx.s, true)
		assertRound2FailClosedThenClose(t, fx, store, todoID, s2, assistantwire.RolePipelineCompleted, true)
	})

	t.Run("manual_reopen_then_reuse_todo_plan_stays_fail_closed", func(t *testing.T) {
		fx, store, _ := newReopenRolePipelineFixture(t)
		todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Manual reopen reuse", "accepted")
		if code, body := patchTodoOpenHTTP(t, fx.s, todoID); code != http.StatusOK {
			t.Fatalf("PATCH done=false status=%d body=%s", code, body)
		}
		res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title": "Reuse after manual reopen", "goal": "Second readonly round", "role": "worker",
			"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
			"prompt": "Audit again after manual reopen.", "done_when": []string{"Pipeline complete"},
			"readonly": true, "todo_id": todoID,
		}}})
		if res.IsError {
			t.Fatalf("task_plan todo_id reuse failed: %+v", res)
		}
		startPlanIfOpen(t, fx.s, res.Content[0].Text)
		s2 := waitHTTPActiveSession(t, fx.s, todoID, s1)
		assertRound2FailClosedThenClose(t, fx, store, todoID, s2, assistantwire.RolePipelineCompleted, true)
	})

	t.Run("direct_todo_reopen_resume_same_session", func(t *testing.T) {
		for _, closeMode := range []string{"accepted", "todo_complete", "patch"} {
			t.Run(closeMode, func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Direct reopen resume "+closeMode, closeMode)
				setSessionStopped(fx.hub, "box", s1)
				res := runToolAutoApprove(t, fx, "conv1", "todo_reopen", map[string]any{
					"id": todoID, "resume": true, "resume_why": "Re-audit in round 2.", "text": "Continue auditing the same repo.",
				})
				if res.IsError {
					t.Fatalf("todo_reopen resume failed: %+v", res)
				}
				assertRound2FailClosedThenClose(t, fx, store, todoID, s1, wantStateFor(closeMode), false)
			})
		}
	})

	t.Run("task_card_message_start_task_successor", func(t *testing.T) {
		for _, closeMode := range []string{"accepted", "todo_complete", "patch"} {
			t.Run(closeMode, func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, s0, s1, _ := driveAndCloseRound1(t, fx, store, "Card successor "+closeMode, closeMode)
				setSessionStopped(fx.hub, "box", s0)
				setSessionStopped(fx.hub, "box", s1)
				if closeMode != "accepted" {
					if code, body := patchTodoOpenHTTP(t, fx.s, todoID); code != http.StatusOK {
						t.Fatalf("PATCH done=false status=%d body=%s", code, body)
					}
				}
				if code, body := postConversationRouteHTTP(t, fx.s, todoID, "Check one more detail in round 2."); code != http.StatusOK {
					t.Fatalf("POST route status=%d body=%s", code, body)
				}
				s2 := waitHTTPActiveSession(t, fx.s, todoID, s1)
				waitWorkspaceCond(t, "successor reopen "+todoID, func() bool {
					td, ok := getHTTPTodo(t, fx.s, todoID)
					return ok && td.DoneAt == nil
				})
				if closeMode == "accepted" {
					// successorOpens records ResumedAt before the worker reports, so early accept fails closed with unjudged-round refusal first.
					if acc := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID, "verdict": "accepted", "note": "Attempt accept before judging.",
						"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
					}); !acc.IsError || !strings.Contains(acc.Content[0].Text, "new round of work that has not been judged yet") {
						t.Fatalf("round 2 successor accept without findings = %+v, want unjudged refusal", acc)
					}
					if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
						t.Fatalf("round 2 PATCH done=true status=%d want=409 body=%s", code, body)
					}
					setSessionState(fx.hub, "box", s2, proto.StatusWorking, false)
					if c := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "cancelled", "note": "Attempt cancel."}); !c.IsError || !strings.Contains(c.Content[0].Text, "Review the current investigation") {
						t.Fatalf("round 2 cancel without findings = %+v", c)
					}
					setSessionState(fx.hub, "box", s2, proto.StatusDone, true)
					if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !comp.IsError || !strings.Contains(comp.Content[0].Text, "Review the current investigation") {
						t.Fatalf("round 2 todo_complete without findings = %+v", comp)
					}
					if code, body := deleteTodoHTTP(t, fx.s, todoID); code != http.StatusConflict {
						t.Fatalf("round 2 DELETE status=%d want=409 body=%s", code, body)
					}
					setSessionState(fx.hub, "box", s2, proto.StatusWorking, false)
					if rep := callAgentTool(t, fx.s, "box", s2, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"no findings"}`)); !rep.IsError || !strings.Contains(rep.Content[0].Text, "findings_required") {
						t.Fatalf("round 2 done without findings = %+v, want findings_required", rep)
					}
					if rep := callAgentTool(t, fx.s, "box", s2, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"verified clean","findings":[]}`)); rep.IsError {
						t.Fatalf("round 2 done with findings:[] failed: %+v", rep)
					}
					td, _ := getHTTPTodo(t, fx.s, todoID)
					if inv := string(td.Supervision.Investigation); !strings.Contains(inv, `"version":1`) || !strings.Contains(inv, `"confirmed":1`) || !strings.Contains(inv, `"required":true`) {
						t.Fatalf("round 2 findings after report = %s, want version=1 confirmed=1 required=true", inv)
					}
					setSessionState(fx.hub, "box", s2, proto.StatusDone, true)
					// ResumedAt still gates task_review(accepted) until a completion judgment clears it; todo_complete proves the findings gate itself opened.
					if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
						t.Fatalf("round 2 todo_complete after findings failed: %+v", comp)
					}
					return
				}
				assertRound2FailClosedThenClose(t, fx, store, todoID, s2, wantStateFor(closeMode), false)
			})
		}
	})

	t.Run("agent_send_same_session_reopen_and_open_followup", func(t *testing.T) {
		t.Run("accepted_idle_same_session_reopen", func(t *testing.T) {
			fx, store, _ := newReopenRolePipelineFixture(t)
			todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Agent send accepted", "accepted")
			setSessionIdle(fx.hub, "box", s1)
			res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
				"machine": "box", "session_id": s1, "text": "Please run one more readonly check.",
			})
			if res.IsError {
				t.Fatalf("agent_send accepted failed: %+v", res)
			}
			waitWorkspaceCond(t, "agent_send reopen "+todoID, func() bool {
				td, ok := getHTTPTodo(t, fx.s, todoID)
				return ok && td.DoneAt == nil
			})
			assertRound2FailClosedThenClose(t, fx, store, todoID, s1, assistantwire.RolePipelineCompleted, false)
		})

		for _, closeMode := range []string{"todo_complete", "patch"} {
			t.Run(closeMode+"_resume_stopped_same_session", func(t *testing.T) {
				fx, store, _ := newReopenRolePipelineFixture(t)
				todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Agent send resume "+closeMode, closeMode)
				setSessionStopped(fx.hub, "box", s1)
				res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
					"machine": "box", "session_id": s1, "todo_id": todoID, "resume": true,
					"resume_why": "Follow-up check.", "text": "Re-check one detail.",
				})
				if res.IsError {
					t.Fatalf("agent_send resume failed: %+v", res)
				}
				assertRound2FailClosedThenClose(t, fx, store, todoID, s1, assistantwire.RolePipelinePendingReview, false)
			})
		}

		t.Run("open_pending_review_idle_followup", func(t *testing.T) {
			fx, store, _ := newReopenRolePipelineFixture(t)
			todoID, s0 := startRolePipelineHTTP(t, fx, "Agent send open pending", pureStages)
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0 done","artifact_ref":"report.md"}`)); r0.IsError {
				t.Fatalf("stage 0 failed: %+v", r0)
			}
			s1 := waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, 0, s0)
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError {
				t.Fatalf("stage 1 failed: %+v", r1)
			}
			setSessionIdle(fx.hub, "box", s1)
			res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
				"machine": "box", "session_id": s1, "text": "Re-check edge case after review.",
			})
			if res.IsError {
				t.Fatalf("agent_send open followup failed: %+v", res)
			}
			td, _ := getHTTPTodo(t, fx.s, todoID)
			if td.Supervision == nil {
				t.Fatalf("agent_send open followup missing supervision: %+v", td)
			}
			if inv := string(td.Supervision.Investigation); !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
				t.Fatalf("agent_send open followup did not persist required/items: %s", inv)
			}
			assertRound2FailClosedThenClose(t, fx, store, todoID, s1, assistantwire.RolePipelinePendingReview, true)
		})
	})

	t.Run("pipeline_cancel_store_error_and_cas_conflict", func(t *testing.T) {
		fx, store, rstore, _ := newReopenRolePipelineFixtureWithStore(t)
		todoID, s0 := startRolePipelineHTTP(t, fx, "Cancel error and CAS", pureStages)
		setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
		rstore.setPipelineErr(errors.New("db write unavailable"))
		if code, body := postPipelineCancelHTTP(t, fx.s, todoID); code != http.StatusServiceUnavailable {
			t.Fatalf("cancel on store error status=%d body=%s, want 503", code, body)
		}
		if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("cancel store error mutated state=%s, want running", p.State)
		}
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "x",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
		}); !acc.IsError || !strings.Contains(acc.Content[0].Text, "findings_required") {
			t.Fatalf("accept after failed cancel = %+v", acc)
		}
		rstore.setPipelineErr(nil)
		rstore.armPipelineConflictOnce()
		if code, body := postPipelineCancelHTTP(t, fx.s, todoID); code != http.StatusConflict || !strings.Contains(body, "pipeline_conflict") {
			t.Fatalf("cancel on CAS conflict status=%d body=%s, want 409 pipeline_conflict", code, body)
		}
		if code, body := postPipelineCancelHTTP(t, fx.s, todoID); code != http.StatusOK {
			t.Fatalf("cancel retry after CAS conflict status=%d body=%s, want 200", code, body)
		}
		if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCancelled {
			t.Fatalf("cancel retry left state=%s, want cancelled", p.State)
		}
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "x",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
		}); !acc.IsError || !strings.Contains(acc.Content[0].Text, "findings_required") {
			t.Fatalf("accept after cancel = %+v", acc)
		}
	})

	t.Run("reopen_with_failed_pipeline_cancel_stays_fail_closed", func(t *testing.T) {
		for _, closeMode := range []string{"accepted", "todo_complete"} {
			t.Run(closeMode, func(t *testing.T) {
				fx, store, rstore, _ := newReopenRolePipelineFixtureWithStore(t)
				todoID, _, s1, _ := driveAndCloseRound1(t, fx, store, "Failed cancel reopen "+closeMode, closeMode)
				if code, body := patchTodoOpenHTTP(t, fx.s, todoID); code != http.StatusOK {
					t.Fatalf("PATCH done=false status=%d body=%s", code, body)
				}
				rstore.setPipelineErr(errors.New("db down during cancel"))
				if code, body := postPipelineCancelHTTP(t, fx.s, todoID); code != http.StatusConflict && code != http.StatusServiceUnavailable {
					t.Fatalf("cancel while reopened status=%d body=%s", code, body)
				}
				res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
					"title": "Blocked replace " + closeMode, "goal": "Replace fails on write error", "role": "worker",
					"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
					"prompt": "Run round 2.", "done_when": []string{"Pipeline complete"},
					"readonly": true, "todo_id": todoID,
					"role_pipeline": map[string]any{"enabled": true, "stages": pureStages},
				}}})
				if !strings.Contains(res.Content[0].Text, "db down during cancel") {
					t.Fatalf("continues with failing pipeline write = %+v, want store error", res)
				}
				rstore.setPipelineErr(nil)
				setSessionIdle(fx.hub, "box", s1)
				if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", s1, "/code/app", "claude"); code != http.StatusOK {
					t.Fatalf("relink s1 after failed replace status=%d body=%s", code, body)
				}
				assertRound2FailClosedThenClose(t, fx, store, todoID, s1, wantStateFor(closeMode), false)
			})
		}
	})

	t.Run("park_then_same_round_hotswap_not_miscancelled", func(t *testing.T) {
		fx, store, _ := newReopenRolePipelineFixture(t)
		todoID, s0 := startRolePipelineHTTP(t, fx, "Park hot-swap", pureStages)
		setSessionStopped(fx.hub, "box", s0)
		if park := fx.tool("conv1", "task_review", legacyParkArgs(todoID)); park.IsError {
			t.Fatalf("park failed: %+v", park)
		}
		if code, body := postPipelineHotSwapHTTP(t, fx.s, todoID, map[string]any{"role": "@codexreview", "reason": "Use codex reviewer"}); code != http.StatusOK {
			t.Fatalf("hot-swap status=%d body=%s", code, body)
		}
		var sSwap string
		waitWorkspaceCond(t, "hot-swap session bound and sent", func() bool {
			p := savedRolePipeline(t, store, todoID)
			if len(p.HotSwaps) == 0 || !p.HotSwaps[len(p.HotSwaps)-1].HandoffSent {
				return false
			}
			td, ok := getHTTPTodo(t, fx.s, todoID)
			if !ok {
				return false
			}
			for i := len(td.Agents) - 1; i >= 0; i-- {
				a := td.Agents[i]
				if a.ReleasedAt == nil && a.DismissedAt == nil && a.SessionID != "" && a.SessionID != s0 {
					sSwap = a.SessionID
					return true
				}
			}
			return false
		})
		runCtx, stop := context.WithCancel(t.Context())
		runDone := make(chan struct{})
		go func() {
			defer close(runDone)
			fx.s.Run(runCtx)
		}()
		waitWorkspaceCond(t, "reconcileContinuationPark clears parked", func() bool {
			td, ok := getHTTPTodo(t, fx.s, todoID)
			return ok && td.Supervision != nil && td.Supervision.State != "parked"
		})
		stop()
		<-runDone
		if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineRunning {
			t.Fatalf("reconcileContinuationPark miscancelled same-round hot-swap pipeline: state=%s", p.State)
		}
		setSessionState(fx.hub, "box", sSwap, proto.StatusWorking, false)
		if r0 := callAgentTool(t, fx.s, "box", sSwap, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"swapped stage 0","artifact_ref":"swap.md"}`)); r0.IsError || !strings.Contains(r0.Content[0].Text, "Continue with the next stage") {
			t.Fatalf("hot-swapped stage 0 receipt failed: %+v", r0)
		}
		s1 := waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, 0, sSwap)
		setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
		if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError || !strings.Contains(r1.Content[0].Text, "pending review") {
			t.Fatalf("stage 1 receipt failed: %+v", r1)
		}
		setSessionState(fx.hub, "box", sSwap, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Accepted after hot-swap.",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
		}); acc.IsError {
			t.Fatalf("accept after hot-swap failed: %+v", acc)
		}
		if p := savedRolePipeline(t, store, todoID); p.State != assistantwire.RolePipelineCompleted {
			t.Fatalf("accept pipeline state=%s, want completed", p.State)
		}
	})

	t.Run("replacement_agent_link_ends_prior_round", func(t *testing.T) {
		t.Run("open_pending_review_link", func(t *testing.T) {
			fx, store, _ := newReopenRolePipelineFixture(t)
			todoID, s0 := startRolePipelineHTTP(t, fx, "Replacement on pending", pureStages)
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0","artifact_ref":"r.md"}`)); r0.IsError {
				t.Fatalf("stage 0 failed: %+v", r0)
			}
			s1 := waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, 0, s0)
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError {
				t.Fatalf("stage 1 failed: %+v", r1)
			}
			sRep := "sess-rep-pending"
			setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
			if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
				t.Fatalf("link replacement agent status=%d body=%s", code, body)
			}
			assertRound2FailClosedThenClose(t, fx, store, todoID, sRep, assistantwire.RolePipelinePendingReview, false)
		})

		t.Run("parked_running_link", func(t *testing.T) {
			fx, store, _ := newReopenRolePipelineFixture(t)
			todoID, s0 := startRolePipelineHTTP(t, fx, "Replacement on parked", pureStages)
			setSessionStopped(fx.hub, "box", s0)
			if park := fx.tool("conv1", "task_review", legacyParkArgs(todoID)); park.IsError {
				t.Fatalf("park failed: %+v", park)
			}
			sRep := "sess-rep-parked"
			setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
			if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
				t.Fatalf("link replacement agent status=%d body=%s", code, body)
			}
			runCtx, stop := context.WithCancel(t.Context())
			runDone := make(chan struct{})
			go func() {
				defer close(runDone)
				fx.s.Run(runCtx)
			}()
			waitWorkspaceCond(t, "reconcileContinuationPark clears parked", func() bool {
				td, ok := getHTTPTodo(t, fx.s, todoID)
				return ok && td.Supervision != nil && td.Supervision.State != "parked"
			})
			stop()
			<-runDone
			assertRound2FailClosedThenClose(t, fx, store, todoID, sRep, assistantwire.RolePipelineRunning, false)
		})
	})
}

type durableRolePipelineStore struct {
	*legacyFindingsStore
	dmu          sync.Mutex
	linkErr      error
	linkCalls    int
	putSupErr    error
	listTodosErr error
}

func (s *durableRolePipelineStore) setListTodosErr(err error) {
	s.dmu.Lock()
	s.listTodosErr = err
	s.dmu.Unlock()
}

func (s *durableRolePipelineStore) ListTodos(ctx context.Context) ([]db.TodoRow, error) {
	s.dmu.Lock()
	err := s.listTodosErr
	s.dmu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.legacyFindingsStore.ListTodos(ctx)
}

func (s *durableRolePipelineStore) setLinkErr(err error) {
	s.dmu.Lock()
	s.linkErr = err
	s.dmu.Unlock()
}

func (s *durableRolePipelineStore) resetLinkCalls() int {
	s.dmu.Lock()
	n := s.linkCalls
	s.linkCalls = 0
	s.dmu.Unlock()
	return n
}

func (s *durableRolePipelineStore) setPutSupErr(err error) {
	s.dmu.Lock()
	s.putSupErr = err
	s.dmu.Unlock()
}

func cloneTimePtr(in *time.Time) *time.Time {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func cloneSupervisionRow(r db.TodoSupervisionRow) db.TodoSupervisionRow {
	r.Reviews = append(json.RawMessage(nil), r.Reviews...)
	r.AutoReview = append(json.RawMessage(nil), r.AutoReview...)
	r.InvestigationFindings = append(json.RawMessage(nil), r.InvestigationFindings...)
	r.Waits = append(json.RawMessage(nil), r.Waits...)
	r.OwnerWork = append(json.RawMessage(nil), r.OwnerWork...)
	r.PendingSince = cloneTimePtr(r.PendingSince)
	r.CardlessToldAt = cloneTimePtr(r.CardlessToldAt)
	r.FollowedUpAt = cloneTimePtr(r.FollowedUpAt)
	r.ResumedAt = cloneTimePtr(r.ResumedAt)
	r.QuietUntil = cloneTimePtr(r.QuietUntil)
	r.QuietSince = cloneTimePtr(r.QuietSince)
	return r
}

func (s *durableRolePipelineStore) ListTodoSupervision(context.Context) ([]db.TodoSupervisionRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.TodoSupervisionRow, 0, len(s.sups))
	for _, r := range s.sups {
		out = append(out, cloneSupervisionRow(r))
	}
	return out, nil
}

func (s *durableRolePipelineStore) PutTodoSupervision(_ context.Context, r db.TodoSupervisionRow) error {
	s.dmu.Lock()
	err := s.putSupErr
	s.dmu.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.sups[r.TodoID] = cloneSupervisionRow(r)
	s.mu.Unlock()
	return nil
}

func (s *durableRolePipelineStore) FailTodo(_ context.Context, id, reason string, at time.Time, _ ...*db.TodoRun) (*db.TodoRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.todos[id]
	if !ok {
		return nil, db.ErrTodoNotFound
	}
	cur.StartError = reason
	cur.DoneAt = &at
	cur.UpdatedAt = at
	s.todos[id] = cur
	cp := cur
	return &cp, nil
}

func (s *durableRolePipelineStore) EditTodo(ctx context.Context, id string, e db.TodoEdit, updatedAt time.Time) (*db.TodoRow, error) {
	s.mu.Lock()
	prev, existed := s.todos[id]
	wasDone := existed && prev.DoneAt != nil
	s.mu.Unlock()
	row, err := s.legacyFindingsStore.EditTodo(ctx, id, e, updatedAt)
	if err != nil {
		return nil, err
	}
	if e.Done != nil && !*e.Done && wasDone {
		s.mu.Lock()
		cur := s.todos[id]
		at := updatedAt
		cur.ReopenedAt = &at
		s.todos[id] = cur
		cp := cur
		s.mu.Unlock()
		return &cp, nil
	}
	return row, nil
}

func (s *durableRolePipelineStore) LinkTodoAgentWithSource(_ context.Context, todoID, machineID, sessionID, title, cwd, agent, startError, source, via string, linkedAt time.Time, _ ...*db.TodoRun) ([]string, error) {
	s.dmu.Lock()
	s.linkCalls++
	err := s.linkErr
	s.dmu.Unlock()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var released []string
	for i := range s.agents {
		a := &s.agents[i]
		if a.MachineID == machineID && a.SessionID == sessionID && a.TodoID != todoID && a.ReleasedAt == nil {
			at := linkedAt
			a.ReleasedAt = &at
			released = append(released, a.TodoID)
		}
	}
	for i := range s.agents {
		a := &s.agents[i]
		if a.TodoID == todoID && a.MachineID == machineID && a.SessionID == sessionID {
			a.LinkedAt = linkedAt
			a.ReleasedAt = nil
			a.DismissedAt = nil
			a.Source = source
			a.Via = via
			if title != "" {
				a.Title = title
			}
			if cwd != "" {
				a.Cwd = cwd
			}
			if agent != "" {
				a.Agent = agent
			}
			a.StartError = startError
			return released, nil
		}
	}
	s.agents = append(s.agents, db.TodoAgentRow{
		TodoID: todoID, MachineID: machineID, SessionID: sessionID,
		Title: title, Cwd: cwd, Agent: agent, StartError: startError,
		Source: source, Via: via, LinkedAt: linkedAt,
	})
	return released, nil
}

func (s *durableRolePipelineStore) LinkTodoAgentOfDoneTask(ctx context.Context, todoID, machineID, sessionID, title, cwd, agent, startError, source, via string, linkedAt time.Time, runs ...*db.TodoRun) ([]string, error) {
	return s.LinkTodoAgentWithSource(ctx, todoID, machineID, sessionID, title, cwd, agent, startError, source, via, linkedAt, runs...)
}

func (s *durableRolePipelineStore) UnlinkTodoAgent(_ context.Context, todoID, machineID, sessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for i := range s.agents {
		if s.agents[i].TodoID == todoID && s.agents[i].MachineID == machineID && s.agents[i].SessionID == sessionID {
			rel, dis := now, now
			s.agents[i].ReleasedAt = &rel
			s.agents[i].DismissedAt = &dis
			return nil
		}
	}
	s.agents = append(s.agents, db.TodoAgentRow{
		TodoID: todoID, MachineID: machineID, SessionID: sessionID,
		LinkedAt: now, ReleasedAt: &now, DismissedAt: &now,
	})
	return nil
}

func (s *durableRolePipelineStore) UpdateTodoAgentSnapshot(_ context.Context, machineID, sessionID, title, startError string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.agents {
		if s.agents[i].MachineID == machineID && s.agents[i].SessionID == sessionID && s.agents[i].ReleasedAt == nil {
			if title != "" {
				s.agents[i].Title = title
			}
			s.agents[i].StartError = startError
		}
	}
	return nil
}

func newDurableRolePipelineFixture(t *testing.T) (*dispositionFixture, *durableRolePipelineStore, *reopenFailStartHub) {
	t.Helper()
	base := &legacyFindingsStore{dispositionTestStore: newDispositionTestStore()}
	store := &durableRolePipelineStore{legacyFindingsStore: base}
	fx := newDispositionFixture(t)
	hub := &reopenFailStartHub{readonlyFollowupHub: fx.hub}
	fx.hub = hub.readonlyFollowupHub
	ctx := t.Context()
	if err := base.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":          "server",
		"main":                "conv1",
		"tasks_kernel":        true,
		"collaboration_roles": true,
	}); err != nil {
		t.Fatal(err)
	}
	profiles := models.ModelProfiles{
		Revision: 1,
		Profiles: []assistantwire.ModelProfile{{
			ID:   "test",
			Name: "Test",
			Tiers: map[string]assistantwire.ModelTier{
				"codeinsight": {Launcher: "claude", DisplayName: "Code Insight", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindInvestigate},
				"review":      {Launcher: "claude", DisplayName: "Reviewer", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindReview},
				"codexreview": {Launcher: "codex", Runtime: "codex", DisplayName: "Codex Reviewer", Readonly: true, PipelineKind: assistantwire.RolePipelineStageKindReview},
				"dev":         {Launcher: "claude", DisplayName: "Developer", PipelineKind: assistantwire.RolePipelineStageKindImplement, PipelineWorktree: assistantwire.OptionalBoolPtr(false)},
			},
		}},
	}
	if err := base.PutSetting(ctx, models.ModelProfilesKey, profiles); err != nil {
		t.Fatal(err)
	}
	if err := base.PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "test"}); err != nil {
		t.Fatal(err)
	}
	fx.s = assistant.New(assistant.Options{
		Hub:     hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: hub.readonlyFollowupHub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	t.Cleanup(func() { fx.s.Close() })
	return fx, store, hub
}

func restartDurableRolePipelineService(t *testing.T, fx *dispositionFixture, store *durableRolePipelineStore, hub *reopenFailStartHub) {
	t.Helper()
	fx.s.Close()
	fx.s = assistant.New(assistant.Options{
		Hub:     hub,
		Devices: &legacyFindingsDevices{Devices: devices.New(devices.Options{}), hub: hub.readonlyFollowupHub},
		Store:   func() assistant.Store { return store },
		Logf:    func(string, ...any) {},
	})
	t.Cleanup(func() { fx.s.Close() })
}

func deleteTodoAgentHTTP(t *testing.T, s *assistant.Service, todoID, machine, sid string) (int, string) {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/todos/"+todoID+"/agents/"+machine+"/"+sid, nil)
	req.Header.Set(assistant.RoleHeader, "full")
	req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestLegacyZeroInvestigationFindingsRolePipelineMonotonicAndLinkFailure(t *testing.T) {
	head := strings.Repeat("a", 40)
	pureStages := []map[string]any{
		{"role": "@codeinsight", "prompt": "Inspect the repo."},
		{"role": "@review", "prompt": "Review the result."},
	}

	driveToPendingReview := func(t *testing.T, fx *dispositionFixture, store *legacyFindingsStore, title string) (todoID, s0, s1 string) {
		t.Helper()
		todoID, s0 = startRolePipelineHTTP(t, fx, title, pureStages)
		setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
		if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0 done","artifact_ref":"report.md"}`)); r0.IsError {
			t.Fatalf("stage 0 done failed: %+v", r0)
		}
		s1 = waitHTTPPipelineStageSession(t, fx.s, store, todoID, 1, 0, s0)
		setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
		if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError {
			t.Fatalf("stage 1 done failed: %+v", r1)
		}
		return todoID, s0, s1
	}

	assertCloseoutsRejected := func(t *testing.T, fx *dispositionFixture, todoID string, label string) {
		t.Helper()
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Attempt close without findings.",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "none"}},
		}); !acc.IsError || !strings.Contains(acc.Content[0].Text, "findings_required") && !strings.Contains(acc.Content[0].Text, "Review the current investigation") {
			t.Fatalf("%s accepted unexpectedly succeeded or gave wrong error: %+v", label, acc)
		}
		if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); !comp.IsError || !strings.Contains(comp.Content[0].Text, "Review the current investigation") {
			t.Fatalf("%s todo_complete = %+v, want Review the current investigation", label, comp)
		}
		if code, body := patchTodoDone(t, fx.s, todoID); code != http.StatusConflict {
			t.Fatalf("%s PATCH done=true status=%d want=409 body=%s", label, code, body)
		}
	}

	t.Run("final_passed_bind_then_unbind_dismissed_and_restart", func(t *testing.T) {
		fx, store, hub := newDurableRolePipelineFixture(t)
		todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Bind then dismiss")
		sRep := "sess-rep-dismiss"
		setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
		if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
			t.Fatalf("bind replacement status=%d body=%s", code, body)
		}
		if code, body := deleteTodoAgentHTTP(t, fx.s, todoID, "box", sRep); code != http.StatusOK {
			t.Fatalf("unbind replacement status=%d body=%s", code, body)
		}
		store.mu.Lock()
		foundDismissed := false
		for _, a := range store.agents {
			if a.TodoID == todoID && a.SessionID == sRep && a.DismissedAt != nil && a.ReleasedAt != nil {
				foundDismissed = true
			}
		}
		store.mu.Unlock()
		if !foundDismissed {
			t.Fatalf("expected persisted dismissed+released row for %s", sRep)
		}
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		assertCloseoutsRejected(t, fx, todoID, "before_restart")
		restartDurableRolePipelineService(t, fx, store, hub)
		assertCloseoutsRejected(t, fx, todoID, "after_restart")
	})

	t.Run("final_passed_bind_then_released_and_restart", func(t *testing.T) {
		fx, store, hub := newDurableRolePipelineFixture(t)
		otherID := "todo_other_holder"
		seedLegacyInvestigationTodo(t, fx, store.legacyFindingsStore, otherID, 0, "")
		todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Bind then released")
		sRep := "sess-rep-release"
		setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
		if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
			t.Fatalf("bind replacement status=%d body=%s", code, body)
		}
		if code, body := postTodoLinkAgentHTTP(t, fx.s, otherID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
			t.Fatalf("rebind replacement onto other todo status=%d body=%s", code, body)
		}
		store.mu.Lock()
		foundReleasedOnly := false
		for _, a := range store.agents {
			if a.TodoID == todoID && a.SessionID == sRep && a.ReleasedAt != nil && a.DismissedAt == nil {
				foundReleasedOnly = true
			}
		}
		store.mu.Unlock()
		if !foundReleasedOnly {
			t.Fatalf("expected persisted released-only row for %s on %s", sRep, todoID)
		}
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		assertCloseoutsRejected(t, fx, todoID, "before_restart")
		restartDurableRolePipelineService(t, fx, store, hub)
		assertCloseoutsRejected(t, fx, todoID, "after_restart")
	})

	t.Run("active_pipeline_dismissed_replacement_and_restart", func(t *testing.T) {
		fx, store, hub := newDurableRolePipelineFixture(t)
		todoID, s0 := startRolePipelineHTTP(t, fx, "Active dismissed replacement", pureStages)
		sRep := "sess-rep-active"
		setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
		if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
			t.Fatalf("bind replacement status=%d body=%s", code, body)
		}
		if code, body := deleteTodoAgentHTTP(t, fx.s, todoID, "box", sRep); code != http.StatusOK {
			t.Fatalf("unbind replacement status=%d body=%s", code, body)
		}
		restartDurableRolePipelineService(t, fx, store, hub)
		setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
		if rep := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"no findings","artifact_ref":"report.md"}`)); !rep.IsError || !strings.Contains(rep.Content[0].Text, "findings_required") {
			t.Fatalf("active pipeline done after dismissed replacement = %+v, want findings_required", rep)
		}
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		assertCloseoutsRejected(t, fx, todoID, "after_restart")
	})

	t.Run("final_passed_start_error_replacement_and_restart", func(t *testing.T) {
		fx, store, hub := newDurableRolePipelineFixture(t)
		todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "StartError replacement")
		sRep := "sess-rep-starterr"
		setSessionState(fx.hub, "box", sRep, proto.StatusWorking, false)
		if code, body := postTodoLinkAgentHTTP(t, fx.s, todoID, "box", sRep, "/code/app", "claude"); code != http.StatusOK {
			t.Fatalf("bind replacement status=%d body=%s", code, body)
		}
		if err := store.UpdateTodoAgentSnapshot(t.Context(), "box", sRep, "Replacement", "launch failed"); err != nil {
			t.Fatalf("UpdateTodoAgentSnapshot: %v", err)
		}
		// Restart reloads StartError from store; verify both before and after reload.
		setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		assertCloseoutsRejected(t, fx, todoID, "before_restart")
		restartDurableRolePipelineService(t, fx, store, hub)
		store.mu.Lock()
		hasErr := false
		for _, a := range store.agents {
			if a.TodoID == todoID && a.SessionID == sRep && a.StartError == "launch failed" {
				hasErr = true
			}
		}
		store.mu.Unlock()
		if !hasErr {
			t.Fatalf("expected persisted StartError on %s", sRep)
		}
		assertCloseoutsRejected(t, fx, todoID, "after_restart")
	})

	t.Run("successor_link_failure_persists_boundary_and_restart", func(t *testing.T) {
		t.Run("link_fails_boundary_persists", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Successor link fail")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			store.resetLinkCalls()
			store.setLinkErr(errors.New("agent link write failed"))
			if code, body := postConversationRouteHTTP(t, fx.s, todoID, "Check one more detail."); code != http.StatusOK {
				t.Fatalf("POST route status=%d body=%s, want 200 after persisted boundary", code, body)
			}
			if calls := store.resetLinkCalls(); calls < 1 {
				t.Fatalf("expected successor to attempt linking replacement agent, calls=%d", calls)
			}
			store.setLinkErr(nil)
			store.mu.Lock()
			for _, a := range store.agents {
				if a.TodoID == todoID && a.SessionID != s0 && a.SessionID != s1 {
					store.mu.Unlock()
					t.Fatalf("forged agent link persisted on failure: %+v", a)
				}
			}
			sup := store.sups[todoID]
			store.mu.Unlock()
			inv := string(sup.InvestigationFindings)
			if sup.FollowedUpAt == nil || !strings.Contains(inv, `"version":0`) || !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
				t.Fatalf("expected persisted boundary and required zero investigation, followed=%v inv=%s", sup.FollowedUpAt, inv)
			}
			assertCloseoutsRejected(t, fx, todoID, "before_restart")
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("write_ahead_blocks_node_start_when_boundary_fails", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Successor write-ahead fail")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			hub.resetCounts()
			store.setLinkErr(errors.New("agent link write failed"))
			store.setPutSupErr(errors.New("supervision write failed"))
			code, body := postConversationRouteHTTP(t, fx.s, todoID, "Check one more detail.")
			if code == http.StatusOK {
				t.Fatalf("POST route unexpectedly returned 200 when boundary write failed: %s", body)
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("node start/send called despite failed boundary write: starts=%d sends=%d", starts, sends)
			}
			store.setLinkErr(nil)
			store.setPutSupErr(nil)
		})

		t.Run("boundary_persisted_then_start_uncertain_and_restart", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Successor uncertain start")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			hub.failStart = context.DeadlineExceeded
			hub.resetCounts()
			code, body := postConversationRouteHTTP(t, fx.s, todoID, "Check one more detail.")
			if code == http.StatusOK {
				t.Fatalf("POST route unexpectedly returned 200 on uncertain start: %s", body)
			}
			if starts, _ := hub.counts(); starts != 1 {
				t.Fatalf("expected 1 start attempt after persisted boundary, got %d", starts)
			}
			hub.failStart = nil
			assertCloseoutsRejected(t, fx, todoID, "before_restart")
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("boundary_persisted_then_link_and_post_sup_both_fail_and_restart", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Successor both fail after boundary")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			store.setLinkErr(errors.New("agent link write failed"))
			hub.mu.Lock()
			hub.onStart = func() { store.setPutSupErr(errors.New("supervision write failed")) }
			hub.mu.Unlock()
			hub.resetCounts()
			code, body := postConversationRouteHTTP(t, fx.s, todoID, "Check one more detail.")
			hub.mu.Lock()
			hub.onStart = nil
			hub.mu.Unlock()
			if code != http.StatusOK {
				t.Fatalf("POST route status=%d body=%s, want 200 after write-ahead boundary", code, body)
			}
			if starts, _ := hub.counts(); starts != 1 {
				t.Fatalf("expected 1 start attempt after persisted boundary, got %d", starts)
			}
			store.setLinkErr(nil)
			store.setPutSupErr(nil)
			assertCloseoutsRejected(t, fx, todoID, "before_restart")
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})
	})

	t.Run("owner_handoff_link_failure_persists_boundary_and_restart", func(t *testing.T) {
		t.Run("open_pending_review_twice_link_fails_boundary_persists", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Handoff link fail")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			store.resetLinkCalls()
			store.setLinkErr(errors.New("agent link write failed"))
			code, body := postTodoHandoffHTTP(t, fx.s, todoID, map[string]any{
				"machine": "box", "launcher": "claude", "permission": "plan", "prompt": "Continue readonly.",
			})
			if code != http.StatusServiceUnavailable || !strings.Contains(body, "link_failed") {
				t.Fatalf("handoff link failure status=%d body=%s, want 503 link_failed", code, body)
			}
			if calls := store.resetLinkCalls(); calls < 2 {
				t.Fatalf("expected two link attempts, got %d", calls)
			}
			store.setLinkErr(nil)
			store.mu.Lock()
			for _, a := range store.agents {
				if a.TodoID == todoID && a.SessionID != s0 && a.SessionID != s1 {
					store.mu.Unlock()
					t.Fatalf("forged agent link persisted on handoff failure: %+v", a)
				}
			}
			sup := store.sups[todoID]
			store.mu.Unlock()
			inv := string(sup.InvestigationFindings)
			if sup.FollowedUpAt == nil || !strings.Contains(inv, `"version":0`) || !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
				t.Fatalf("expected persisted boundary and required zero investigation, followed=%v inv=%s", sup.FollowedUpAt, inv)
			}
			assertCloseoutsRejected(t, fx, todoID, "before_restart")
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("write_ahead_blocks_node_start_when_boundary_fails", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Handoff write-ahead fail")
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			hub.resetCounts()
			store.setLinkErr(errors.New("agent link write failed"))
			store.setPutSupErr(errors.New("supervision write failed"))
			code, body := postTodoHandoffHTTP(t, fx.s, todoID, map[string]any{
				"machine": "box", "launcher": "claude", "permission": "plan", "prompt": "Continue readonly.",
			})
			if code != http.StatusServiceUnavailable || !strings.Contains(body, "supervision_failed") {
				t.Fatalf("handoff boundary failure status=%d body=%s, want 503 supervision_failed", code, body)
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("node start/send called despite failed boundary write: starts=%d sends=%d", starts, sends)
			}
			var stages map[string]struct {
				Readonly bool `json:"readonly"`
			}
			if found, err := store.Setting(t.Context(), db.TodoStagesKey, &stages); err != nil || !found || !stages[todoID].Readonly {
				t.Fatalf("boundary failure lost readonly stage: found=%t err=%v stage=%+v", found, err, stages[todoID])
			}
			store.setLinkErr(nil)
			store.setPutSupErr(nil)
		})

		t.Run("closed_accepted_delivery_unknown_does_not_reopen_to_writable", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Handoff unknown closed")
			setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if acc := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Round 1 accepted.",
				"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
			}); acc.IsError {
				t.Fatalf("round 1 accept failed: %+v", acc)
			}
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			hub.failStart = context.DeadlineExceeded
			code, body := postTodoHandoffHTTP(t, fx.s, todoID, map[string]any{
				"machine": "box", "launcher": "claude", "permission": "plan", "prompt": "Continue readonly.",
			})
			if code != http.StatusAccepted || !strings.Contains(body, "delivery_unknown") {
				t.Fatalf("handoff unknown status=%d body=%s, want 202 delivery_unknown", code, body)
			}
			td, ok := getHTTPTodo(t, fx.s, todoID)
			if !ok || td.DoneAt == nil {
				t.Fatalf("unknown handoff reopened closed todo: %+v", td)
			}
			var stages map[string]struct {
				Readonly bool `json:"readonly"`
			}
			if found, err := store.Setting(t.Context(), db.TodoStagesKey, &stages); err != nil || !found || !stages[todoID].Readonly {
				t.Fatalf("unknown handoff lost readonly stage: found=%t err=%v stage=%+v", found, err, stages[todoID])
			}
			store.mu.Lock()
			sup := store.sups[todoID]
			store.mu.Unlock()
			inv := string(sup.InvestigationFindings)
			if sup.FollowedUpAt == nil || !strings.Contains(inv, `"version":0`) || !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
				t.Fatalf("unknown handoff missing boundary/required investigation: followed=%v inv=%s", sup.FollowedUpAt, inv)
			}
			hub.failStart = nil
			open := false
			if _, err := store.EditTodo(t.Context(), todoID, db.TodoEdit{Done: &open}, time.Now().UTC()); err != nil {
				t.Fatalf("store reopen: %v", err)
			}
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_reopen_and_restart")
		})
	})

	t.Run("write_ahead_task_plan_reuse_resume_agent_send_and_reopen_dual_fail", func(t *testing.T) {
		t.Run("task_plan_todo_id_and_continues_boundary_fail_blocks_start", func(t *testing.T) {
			for _, field := range []string{"todo_id", "continues"} {
				t.Run(field, func(t *testing.T) {
					fx, store, hub := newDurableRolePipelineFixture(t)
					todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Plan reuse "+field)
					setSessionStopped(fx.hub, "box", s1)
					if field == "continues" {
						if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
							t.Fatalf("close before continues: %+v", comp)
						}
					}
					hub.resetCounts()
					store.setPutSupErr(errors.New("supervision write failed"))
					task := map[string]any{
						"title": "Reuse round 2", "goal": "Second readonly round", "role": "worker",
						"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
						"prompt": "Audit again.", "done_when": []string{"Pipeline complete"},
						"readonly": true, field: todoID,
					}
					if field == "continues" {
						task["continues_why"] = "Follow-up readonly audit."
					}
					res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{task}})
					out := res.Content[0].Text
					if !res.IsError && strings.Contains(out, "needs the user's Start") {
						planID := cleanupPlanID.FindString(out)
						if planID == "" {
							t.Fatalf("open plan output missing plan id: %s", out)
						}
						out = string(requireCleanupHTTP(t, fx.s, http.MethodPost, "/api/v1/task-plans/"+planID+"/start", map[string]any{}))
					}
					if !strings.Contains(out, "new-work boundary") {
						t.Fatalf("task_plan %s did not fail on new-work boundary: isErr=%t out=%s", field, res.IsError, out)
					}
					if starts, sends := hub.counts(); starts != 0 || sends != 0 {
						t.Fatalf("task_plan %s started node despite failed boundary: starts=%d sends=%d out=%s", field, starts, sends, out)
					}
					store.setPutSupErr(nil)
				})
			}
		})

		t.Run("task_plan_reuse_link_failure_after_boundary_persists_across_restart", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Plan reuse link fail")
			setSessionStopped(fx.hub, "box", s1)
			hub.resetCounts()
			store.resetLinkCalls()
			store.setLinkErr(errors.New("agent link write failed"))
			res := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
				"title": "Reuse link fail", "goal": "Second readonly round", "role": "worker",
				"machine": "box", "cwd": "/code/app", "workspace": "none", "why": "box has the repo",
				"prompt": "Audit again.", "done_when": []string{"Pipeline complete"},
				"readonly": true, "todo_id": todoID,
			}}})
			if res.IsError {
				t.Fatalf("task_plan failed before start: %+v", res)
			}
			startPlanIfOpen(t, fx.s, res.Content[0].Text)
			waitWorkspaceCond(t, "plan reuse failed start settled", func() bool {
				starts, _ := hub.counts()
				td, ok := getHTTPTodo(t, fx.s, todoID)
				return starts >= 1 && ok && td.DoneAt != nil
			})
			if calls := store.resetLinkCalls(); calls < 1 {
				t.Fatalf("expected link attempt on reuse start, got %d", calls)
			}
			store.mu.Lock()
			for _, a := range store.agents {
				if a.TodoID == todoID && a.SessionID != s0 && a.SessionID != s1 {
					store.mu.Unlock()
					t.Fatalf("forged agent link persisted on reuse failure: %+v", a)
				}
			}
			sup := store.sups[todoID]
			store.mu.Unlock()
			inv := string(sup.InvestigationFindings)
			if sup.FollowedUpAt == nil || !strings.Contains(inv, `"version":0`) || !strings.Contains(inv, `"required":true`) || !strings.Contains(inv, `"items":[]`) {
				t.Fatalf("expected persisted boundary and required zero investigation, followed=%v inv=%s", sup.FollowedUpAt, inv)
			}
			store.setLinkErr(nil)
			open := false
			if _, err := store.EditTodo(t.Context(), todoID, db.TodoEdit{Done: &open}, time.Now().UTC()); err != nil {
				t.Fatalf("reopen failed todo: %v", err)
			}
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("reopened_dual_write_failure_and_restart_stays_fail_closed", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Reopened dual fail")
			setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if acc := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Round 1 accepted.",
				"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
			}); acc.IsError {
				t.Fatalf("round 1 accept failed: %+v", acc)
			}
			open := false
			if _, err := store.EditTodo(t.Context(), todoID, db.TodoEdit{Done: &open}, time.Now().UTC()); err != nil {
				t.Fatalf("reopen via store: %v", err)
			}
			restartDurableRolePipelineService(t, fx, store, hub)
			setSessionStopped(fx.hub, "box", s0)
			setSessionStopped(fx.hub, "box", s1)
			hub.resetCounts()
			store.setLinkErr(errors.New("agent link write failed"))
			store.setPutSupErr(errors.New("supervision write failed"))
			if code, _ := postConversationRouteHTTP(t, fx.s, todoID, "Try route."); code == http.StatusOK {
				t.Fatalf("route succeeded on dual write failure")
			}
			if code, _ := postTodoHandoffHTTP(t, fx.s, todoID, map[string]any{
				"machine": "box", "launcher": "claude", "permission": "plan", "prompt": "Try handoff.",
			}); code != http.StatusServiceUnavailable {
				t.Fatalf("handoff status=%d, want 503", code)
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("node called on dual failure: starts=%d sends=%d", starts, sends)
			}
			store.setLinkErr(nil)
			store.setPutSupErr(nil)
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("direct_resume_and_agent_send_write_ahead_and_uncertain", func(t *testing.T) {
			t.Run("todo_reopen_resume_boundary_fail_blocks_start_and_rolls_back", func(t *testing.T) {
				fx, store, hub := newDurableRolePipelineFixture(t)
				todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Reopen resume boundary fail")
				if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
					t.Fatalf("todo_complete: %+v", comp)
				}
				setSessionStopped(fx.hub, "box", s1)
				hub.resetCounts()
				store.setPutSupErr(errors.New("supervision write failed"))
				res := runToolAutoApprove(t, fx, "conv1", "todo_reopen", map[string]any{
					"id": todoID, "resume": true, "resume_why": "Check again.", "text": "Continue.",
				})
				if !res.IsError {
					t.Fatalf("todo_reopen resume succeeded despite boundary failure: %+v", res)
				}
				if starts, sends := hub.counts(); starts != 0 || sends != 0 {
					t.Fatalf("node called despite failed boundary: starts=%d sends=%d", starts, sends)
				}
				if td, _ := getHTTPTodo(t, fx.s, todoID); td.DoneAt == nil {
					t.Fatalf("todo_reopen resume did not roll back reopen after boundary failure: %+v", td)
				}
				store.setPutSupErr(nil)
			})

			t.Run("agent_send_idle_boundary_fail_blocks_send_then_uncertain_persists", func(t *testing.T) {
				fx, store, hub := newDurableRolePipelineFixture(t)
				todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Agent send boundary")
				setSessionIdle(fx.hub, "box", s1)
				hub.resetCounts()
				store.setPutSupErr(errors.New("supervision write failed"))
				res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
					"machine": "box", "session_id": s1, "text": "Check one more detail.",
				})
				if !res.IsError {
					t.Fatalf("agent_send succeeded despite boundary failure: %+v", res)
				}
				if starts, sends := hub.counts(); starts != 0 || sends != 0 {
					t.Fatalf("node called despite failed boundary: starts=%d sends=%d", starts, sends)
				}
				store.setPutSupErr(nil)
				hub.setFailSend(context.DeadlineExceeded)
				res2 := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
					"machine": "box", "session_id": s1, "text": "Check one more detail.",
				})
				if !res2.IsError {
					t.Fatalf("agent_send unexpectedly succeeded on DeadlineExceeded: %+v", res2)
				}
				hub.setFailSend(nil)
				if _, sends := hub.counts(); sends != 1 {
					t.Fatalf("expected 1 send attempt after persisted boundary, got %d", sends)
				}
				assertCloseoutsRejected(t, fx, todoID, "before_restart")
				restartDurableRolePipelineService(t, fx, store, hub)
				assertCloseoutsRejected(t, fx, todoID, "after_restart")
			})

			t.Run("agent_send_resume_boundary_fail_blocks_start", func(t *testing.T) {
				fx, store, hub := newDurableRolePipelineFixture(t)
				todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Agent send resume fail")
				setSessionStopped(fx.hub, "box", s1)
				hub.resetCounts()
				store.setPutSupErr(errors.New("supervision write failed"))
				res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
					"machine": "box", "session_id": s1, "todo_id": todoID, "resume": true,
					"resume_why": "Check again.", "text": "Re-check.",
				})
				if !res.IsError {
					t.Fatalf("agent_send resume succeeded despite boundary failure: %+v", res)
				}
				if starts, sends := hub.counts(); starts != 0 || sends != 0 {
					t.Fatalf("node called despite failed boundary: starts=%d sends=%d", starts, sends)
				}
				store.setPutSupErr(nil)
			})
		})

		t.Run("owned_active_stage_steering_send_does_not_invalidate_pipeline", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0 := startRolePipelineHTTP(t, fx, "Owned stage steering", pureStages)
			setSessionIdle(fx.hub, "box", s0)
			if res := runToolAutoApprove(t, fx, "conv1", "agent_send", map[string]any{
				"machine": "box", "session_id": s0, "text": "Focus on auth files too.",
			}); res.IsError {
				t.Fatalf("steering send to owned active stage 0 failed: %+v", res)
			}
			setSessionState(fx.hub, "box", s0, proto.StatusWorking, false)
			if r0 := callAgentTool(t, fx.s, "box", s0, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"stage 0 done","artifact_ref":"report.md"}`)); r0.IsError {
				t.Fatalf("stage 0 done after steering send failed: %+v", r0)
			}
			s1 := waitHTTPPipelineStageSession(t, fx.s, store.legacyFindingsStore, todoID, 1, 0, s0)
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError {
				t.Fatalf("stage 1 done failed: %+v", r1)
			}
			setSessionState(fx.hub, "box", s0, proto.StatusDone, true)
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			restartDurableRolePipelineService(t, fx, store, hub)
			if acc := fx.tool("conv1", "task_review", map[string]any{
				"todo_id": todoID, "verdict": "accepted", "note": "Accepted after mid-stage steering.",
				"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
			}); acc.IsError {
				t.Fatalf("accept after mid-stage steering failed: %+v", acc)
			}
		})
	})

	t.Run("task_spawn_and_agent_start_reuse_write_ahead_and_invalidation", func(t *testing.T) {
		spawnArgs := json.RawMessage(`{"title":"Bounded child check","prompt":"Inspect one isolated helper file only; do not edit code."}`)

		t.Run("task_spawn_boundary_failure_starts_nothing", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			_, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Spawn boundary fail")
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			hub.resetCounts()
			store.setPutSupErr(errors.New("supervision write failed"))
			res := callAgentTool(t, fx.s, "box", s1, "task_spawn", spawnArgs)
			if !res.IsError || !strings.Contains(res.Content[0].Text, "new-work boundary") {
				t.Fatalf("task_spawn boundary failure = %+v, want new-work boundary error", res)
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("task_spawn started node despite failed boundary: starts=%d sends=%d", starts, sends)
			}
			store.setPutSupErr(nil)
		})

		t.Run("task_spawn_link_failure_writes_boundary_before_start_and_restart_rejects", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Spawn link fail")
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			hub.resetCounts()
			sawBoundary := false
			hub.onStart = func() {
				store.mu.Lock()
				sup, ok := store.sups[todoID]
				store.mu.Unlock()
				if ok && sup.FollowedUpAt != nil {
					inv := string(sup.InvestigationFindings)
					if strings.Contains(inv, `"version":0`) && strings.Contains(inv, `"required":true`) && strings.Contains(inv, `"items":[]`) {
						sawBoundary = true
					}
				}
			}
			store.setLinkErr(errors.New("child link write failed"))
			res := callAgentTool(t, fx.s, "box", s1, "task_spawn", spawnArgs)
			hub.onStart = nil
			store.setLinkErr(nil)
			if !res.IsError {
				t.Fatalf("task_spawn unexpectedly succeeded when link failed: %+v", res)
			}
			if !sawBoundary {
				t.Fatal("task_spawn did not persist boundary and required zero investigation before node start")
			}
			store.mu.Lock()
			for _, a := range store.agents {
				if a.TodoID == todoID && a.SessionID != s0 && a.SessionID != s1 {
					store.mu.Unlock()
					t.Fatalf("unexpected linked child on link failure: %+v", a)
				}
			}
			store.mu.Unlock()
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("task_spawn_pre_link_crash_restart_stays_fail_closed", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, s0, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Spawn pre-link crash")
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			sawBoundary := false
			hub.onStart = func() {
				store.mu.Lock()
				sup, ok := store.sups[todoID]
				store.mu.Unlock()
				if ok && sup.FollowedUpAt != nil && strings.Contains(string(sup.InvestigationFindings), `"required":true`) {
					sawBoundary = true
				}
			}
			hub.failStart = context.DeadlineExceeded
			res := callAgentTool(t, fx.s, "box", s1, "task_spawn", spawnArgs)
			hub.onStart = nil
			hub.failStart = nil
			if !res.IsError {
				t.Fatalf("task_spawn unexpectedly succeeded on uncertain start: %+v", res)
			}
			if !sawBoundary {
				t.Fatal("task_spawn did not persist boundary before uncertain start")
			}
			store.mu.Lock()
			for _, a := range store.agents {
				if a.TodoID == todoID && a.SessionID != s0 && a.SessionID != s1 {
					store.mu.Unlock()
					t.Fatalf("unexpected child linked after uncertain start: %+v", a)
				}
			}
			store.mu.Unlock()
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})

		t.Run("task_spawn_linked_child_invalidates_final_passed_across_release_and_restart", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Spawn linked child")
			setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
			res := callAgentTool(t, fx.s, "box", s1, "task_spawn", spawnArgs)
			if res.IsError {
				t.Fatalf("task_spawn failed: %+v", res)
			}
			var receipt struct {
				SessionID string `json:"session_id"`
			}
			if err := json.Unmarshal([]byte(res.Content[0].Text), &receipt); err != nil || receipt.SessionID == "" {
				t.Fatalf("decode task_spawn receipt %q: %v", res.Content[0].Text, err)
			}
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			setSessionState(fx.hub, "box", receipt.SessionID, proto.StatusDone, true)
			assertCloseoutsRejected(t, fx, todoID, "with_linked_child")
			if err := store.ReleaseTodoAgent(t.Context(), todoID, "box", receipt.SessionID, time.Now().UTC()); err != nil {
				t.Fatalf("release spawned child: %v", err)
			}
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_release_and_restart")
			if rep := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Verified clean","findings":[]}`)); rep.IsError {
				t.Fatalf("empty findings report after spawned child failed: %+v", rep)
			}
			if rev := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "findings", "findings_review": map[string]any{"version": 1}}); rev.IsError {
				t.Fatalf("confirm findings review failed: %+v", rev)
			}
			if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
				t.Fatalf("todo_complete after confirmed empty findings failed: %+v", comp)
			}
		})

		t.Run("agent_start_reuse_boundary_failure_and_link_failure_stay_fail_closed", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Agent start reuse")
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			hub.resetCounts()
			store.setPutSupErr(errors.New("supervision write failed"))
			res := fx.tool("conv1", "agent_start", map[string]any{
				"machine": "box", "cwd": "/code/app", "prompt": "Run one more readonly audit.",
				"todo_id": todoID, "permission_mode": "plan",
			})
			if !res.IsError || !strings.Contains(res.Content[0].Text, "new-work boundary") {
				t.Fatalf("agent_start boundary failure = %+v, want new-work boundary error", res)
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("agent_start called node despite failed boundary: starts=%d sends=%d", starts, sends)
			}
			store.setPutSupErr(nil)
			sawBoundary := false
			hub.onStart = func() {
				store.mu.Lock()
				sup, ok := store.sups[todoID]
				store.mu.Unlock()
				if ok && sup.FollowedUpAt != nil && strings.Contains(string(sup.InvestigationFindings), `"required":true`) {
					sawBoundary = true
				}
			}
			store.setLinkErr(errors.New("agent link write failed"))
			res2 := fx.tool("conv1", "agent_start", map[string]any{
				"machine": "box", "cwd": "/code/app", "prompt": "Run one more readonly audit.",
				"todo_id": todoID, "permission_mode": "plan",
			})
			hub.onStart = nil
			store.setLinkErr(nil)
			if !sawBoundary {
				t.Fatalf("agent_start did not persist boundary before node start: %+v", res2)
			}
			restartDurableRolePipelineService(t, fx, store, hub)
			assertCloseoutsRejected(t, fx, todoID, "after_restart")
		})
	})

	t.Run("own_stage_links_and_hotswap_survive_restart", func(t *testing.T) {
		fx, store, hub := newDurableRolePipelineFixture(t)
		todoID, s0 := startRolePipelineHTTP(t, fx, "Own links hot-swap restart", pureStages)
		setSessionStopped(fx.hub, "box", s0)
		if code, body := postPipelineHotSwapHTTP(t, fx.s, todoID, map[string]any{"role": "@codexreview", "reason": "Use codex reviewer"}); code != http.StatusOK {
			t.Fatalf("hot-swap status=%d body=%s", code, body)
		}
		var sSwap string
		waitWorkspaceCond(t, "hot-swap session bound", func() bool {
			p := savedRolePipeline(t, store.legacyFindingsStore, todoID)
			if len(p.HotSwaps) == 0 || !p.HotSwaps[len(p.HotSwaps)-1].HandoffSent {
				return false
			}
			td, ok := getHTTPTodo(t, fx.s, todoID)
			if !ok {
				return false
			}
			for i := len(td.Agents) - 1; i >= 0; i-- {
				a := td.Agents[i]
				if a.ReleasedAt == nil && a.DismissedAt == nil && a.SessionID != "" && a.SessionID != s0 {
					sSwap = a.SessionID
					return true
				}
			}
			return false
		})
		setSessionState(fx.hub, "box", sSwap, proto.StatusWorking, false)
		if r0 := callAgentTool(t, fx.s, "box", sSwap, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"swapped stage 0","artifact_ref":"swap.md"}`)); r0.IsError {
			t.Fatalf("swapped stage 0 failed: %+v", r0)
		}
		s1 := waitHTTPPipelineStageSession(t, fx.s, store.legacyFindingsStore, todoID, 1, 0, sSwap)
		setSessionState(fx.hub, "box", s1, proto.StatusWorking, false)
		if r1 := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"review pass","head":"`+head+`","verdict":"pass"}`)); r1.IsError {
			t.Fatalf("stage 1 failed: %+v", r1)
		}
		setSessionState(fx.hub, "box", sSwap, proto.StatusDone, true)
		setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
		restartDurableRolePipelineService(t, fx, store, hub)
		if acc := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": todoID, "verdict": "accepted", "note": "Accepted after hot-swap restart.",
			"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
		}); acc.IsError {
			t.Fatalf("accept after own-stage hot-swap restart failed: %+v", acc)
		}
		if p := savedRolePipeline(t, store.legacyFindingsStore, todoID); p.State != assistantwire.RolePipelineCompleted {
			t.Fatalf("accept pipeline state=%s, want completed", p.State)
		}
	})

	t.Run("agent_interrupt_and_shared_load_fail_closed", func(t *testing.T) {
		markInterruptTarget := func(hub *readonlyFollowupHub, sid, status string) {
			t.Helper()
			hub.mu.Lock()
			defer hub.mu.Unlock()
			state := proto.StateIdle
			if status == proto.StatusWorking {
				state = proto.StateWorking
			}
			for i := range hub.sessions["box"] {
				if hub.sessions["box"][i].SessionID == sid {
					hub.sessions["box"][i].Status = status
					hub.sessions["box"][i].State = state
					hub.sessions["box"][i].Archived = false
					hub.sessions["box"][i].StartedByPersona = true
					hub.sessions["box"][i].Capabilities = &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true}
					return
				}
			}
			t.Fatalf("session %s not found on box", sid)
		}

		t.Run("load_failure_blocks_stop_and_send_without_poisoning_final_passed", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Interrupt load fail")
			markInterruptTarget(fx.hub, s1, proto.StatusWorking)
			restartDurableRolePipelineService(t, fx, store, hub)
			store.setListTodosErr(errors.New("todos read failed"))
			hub.resetCounts()
			res := runToolAutoApprove(t, fx, "conv1", "agent_interrupt", map[string]any{
				"machine": "box", "session_id": s1, "then": "inspect one more file",
			})
			if !res.IsError || !strings.Contains(res.Content[0].Text, "todos read failed") {
				t.Fatalf("agent_interrupt during load failure = %+v, want todos read failed error", res)
			}
			if starts, sends := hub.counts(); hub.interruptCount() != 0 || starts != 0 || sends != 0 {
				t.Fatalf("agent_interrupt acted despite load failure: interrupts=%d starts=%d sends=%d", hub.interruptCount(), starts, sends)
			}
			store.setListTodosErr(nil)
			store.mu.Lock()
			sup := store.sups[todoID]
			store.mu.Unlock()
			if sup.FollowedUpAt != nil {
				t.Fatalf("blocked agent_interrupt falsely persisted boundary: %+v", sup.FollowedUpAt)
			}
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
				t.Fatalf("todo_complete after blocked interrupt failed: %+v", comp)
			}
		})

		for _, accepted := range []bool{false, true} {
			name := "load_failure_then_retry_persists_boundary_before_send_pending_review"
			title := "Interrupt retry pending"
			if accepted {
				name = "load_failure_then_retry_persists_boundary_before_send_accepted_completed"
				title = "Interrupt retry accepted"
			}
			t.Run(name, func(t *testing.T) {
				fx, store, hub := newDurableRolePipelineFixture(t)
				todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, title)
				if accepted {
					if acc := fx.tool("conv1", "task_review", map[string]any{
						"todo_id": todoID, "verdict": "accepted", "note": "Initial acceptance.",
						"checks": []map[string]any{{"criterion": "Pipeline complete", "met": true, "evidence": "Stage 1 passed."}},
					}); acc.IsError {
						t.Fatalf("initial accept failed: %+v", acc)
					}
					if p := savedRolePipeline(t, store.legacyFindingsStore, todoID); p.State != assistantwire.RolePipelineCompleted {
						t.Fatalf("pipeline state after accept=%s, want completed", p.State)
					}
				}
				markInterruptTarget(fx.hub, s1, proto.StatusWorking)
				restartDurableRolePipelineService(t, fx, store, hub)
				store.setListTodosErr(errors.New("todos read failed"))
				hub.resetCounts()
				res := runToolAutoApprove(t, fx, "conv1", "agent_interrupt", map[string]any{
					"machine": "box", "session_id": s1, "then": "inspect one more file",
				})
				if !res.IsError || !strings.Contains(res.Content[0].Text, "todos read failed") {
					t.Fatalf("agent_interrupt during load failure = %+v, want todos read failed error", res)
				}
				if starts, sends := hub.counts(); hub.interruptCount() != 0 || starts != 0 || sends != 0 {
					t.Fatalf("agent_interrupt acted despite load failure: interrupts=%d starts=%d sends=%d", hub.interruptCount(), starts, sends)
				}
				store.setListTodosErr(nil)
				sawBoundaryBeforeSend := false
				hub.onSend = func() {
					store.mu.Lock()
					sup, ok := store.sups[todoID]
					store.mu.Unlock()
					inv := string(sup.InvestigationFindings)
					if ok && sup.FollowedUpAt != nil && strings.Contains(inv, `"version":0`) && strings.Contains(inv, `"required":true`) && strings.Contains(inv, `"items":[]`) {
						sawBoundaryBeforeSend = true
					}
				}
				retry := runToolAutoApprove(t, fx, "conv1", "agent_interrupt", map[string]any{
					"machine": "box", "session_id": s1, "then": "inspect one more file",
				})
				hub.onSend = nil
				if retry.IsError {
					t.Fatalf("agent_interrupt retry failed: %+v", retry)
				}
				if _, sends := hub.counts(); hub.interruptCount() != 1 || sends != 1 {
					t.Fatalf("agent_interrupt retry counts: interrupts=%d sends=%d, want 1/1", hub.interruptCount(), sends)
				}
				if !sawBoundaryBeforeSend {
					t.Fatal("agent_interrupt retry did not persist new-work boundary and required zero investigation before send")
				}
				if accepted {
					open := false
					if _, err := store.EditTodo(t.Context(), todoID, db.TodoEdit{Done: &open}, time.Now().UTC()); err != nil {
						t.Fatalf("reopen accepted todo after interrupt retry: %v", err)
					}
				}
				setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
				restartDurableRolePipelineService(t, fx, store, hub)
				assertCloseoutsRejected(t, fx, todoID, "after_interrupt_retry_restart")
				if rep := callAgentTool(t, fx.s, "box", s1, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Verified clean","findings":[]}`)); rep.IsError {
					t.Fatalf("empty findings report after interrupt retry failed: %+v", rep)
				}
				if rev := fx.tool("conv1", "task_review", map[string]any{"todo_id": todoID, "verdict": "findings", "findings_review": map[string]any{"version": 1}}); rev.IsError {
					t.Fatalf("confirm findings review failed: %+v", rev)
				}
				if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
					t.Fatalf("todo_complete after confirmed empty findings failed: %+v", comp)
				}
			})
		}

		t.Run("boundary_write_failure_blocks_send_without_poisoning", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, _, s1 := driveToPendingReview(t, fx, store.legacyFindingsStore, "Interrupt boundary write fail")
			markInterruptTarget(fx.hub, s1, proto.StatusIdle)
			store.setPutSupErr(errors.New("supervision write failed"))
			hub.resetCounts()
			res := runToolAutoApprove(t, fx, "conv1", "agent_interrupt", map[string]any{
				"machine": "box", "session_id": s1, "then": "inspect one more file",
			})
			if !res.IsError || !strings.Contains(res.Content[0].Text, "supervision write failed") {
				t.Fatalf("agent_interrupt during boundary write failure = %+v, want supervision write failed error", res)
			}
			if _, sends := hub.counts(); hub.interruptCount() != 0 || sends != 0 {
				t.Fatalf("agent_interrupt called node despite boundary write failure: interrupts=%d sends=%d", hub.interruptCount(), sends)
			}
			store.setPutSupErr(nil)
			store.mu.Lock()
			sup := store.sups[todoID]
			store.mu.Unlock()
			if sup.FollowedUpAt != nil {
				t.Fatalf("failed boundary write falsely persisted FollowedUpAt: %+v", sup.FollowedUpAt)
			}
			setSessionState(fx.hub, "box", s1, proto.StatusDone, true)
			if comp := fx.tool("conv1", "todo_complete", map[string]any{"id": todoID}); comp.IsError {
				t.Fatalf("todo_complete after blocked send failed: %+v", comp)
			}
		})

		t.Run("explicit_missing_task_and_delete_load_failure_fail_closed", func(t *testing.T) {
			fx, store, hub := newDurableRolePipelineFixture(t)
			todoID, _, _ := driveToPendingReview(t, fx, store.legacyFindingsStore, "Delete load fail")
			restartDurableRolePipelineService(t, fx, store, hub)
			store.setListTodosErr(errors.New("todos read failed"))
			req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/v1/todos/"+todoID, nil)
			req.Header.Set(assistant.RoleHeader, "full")
			req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
			w := httptest.NewRecorder()
			fx.s.ServeHTTP(w, req)
			if w.Code == http.StatusOK || w.Code == http.StatusNoContent {
				t.Fatalf("DELETE succeeded during todos load failure: status=%d body=%s", w.Code, w.Body.String())
			}
			store.mu.Lock()
			_, stillThere := store.todos[todoID]
			store.mu.Unlock()
			if !stillThere {
				t.Fatalf("todo %s was deleted during todos load failure", todoID)
			}
			store.setListTodosErr(nil)
			hub.resetCounts()
			mreq := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/todos/todo_nonexistent_r10/message", strings.NewReader(`{"text":"hello"}`))
			mreq.Header.Set(assistant.RoleHeader, "full")
			mreq.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
			mw := httptest.NewRecorder()
			fx.s.ServeHTTP(mw, mreq)
			if mw.Code < 400 {
				t.Fatalf("message to nonexistent todo succeeded: status=%d body=%s", mw.Code, mw.Body.String())
			}
			if starts, sends := hub.counts(); starts != 0 || sends != 0 {
				t.Fatalf("message to nonexistent todo hit node: starts=%d sends=%d", starts, sends)
			}
		})
	})
}
