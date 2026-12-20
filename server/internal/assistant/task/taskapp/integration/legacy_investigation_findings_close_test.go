package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// legacyFindingsStore adds Done handling to dispositionTestStore so todo_complete
// and PATCH /api/v1/todos/{id} persist closure without Postgres.
type legacyFindingsStore struct {
	*dispositionTestStore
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
