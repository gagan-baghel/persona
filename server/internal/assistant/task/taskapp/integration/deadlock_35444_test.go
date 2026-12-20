package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

type decisionOnlyStore struct {
	*platformtest.MemStore
	inner *larkGrantStore
}

func newDecisionOnlyStore() *decisionOnlyStore {
	g := newLarkGrantStore()
	return &decisionOnlyStore{MemStore: g.MemStore, inner: g}
}

func (s *decisionOnlyStore) addDecision(d db.TodoDecisionRow) {
	s.inner.mu.Lock()
	s.inner.decisions = append(s.inner.decisions, d)
	s.inner.mu.Unlock()
}

func (s *decisionOnlyStore) ListTodoDecisions(ctx context.Context, todoID string, all bool) ([]db.TodoDecisionRow, error) {
	return s.inner.ListTodoDecisions(ctx, todoID, all)
}
func (s *decisionOnlyStore) CreateTaskPlan(ctx context.Context, p db.TaskPlanRow) error {
	return s.inner.CreateTaskPlan(ctx, p)
}
func (s *decisionOnlyStore) TaskPlan(ctx context.Context, id string) (*db.TaskPlanRow, error) {
	return s.inner.TaskPlan(ctx, id)
}
func (s *decisionOnlyStore) TaskPlansByID(ctx context.Context, ids []string) ([]db.TaskPlanRow, error) {
	return s.inner.TaskPlansByID(ctx, ids)
}
func (s *decisionOnlyStore) TaskPlans(ctx context.Context, conversation string) ([]db.TaskPlanRow, error) {
	return s.inner.TaskPlans(ctx, conversation)
}
func (s *decisionOnlyStore) TaskPlansMadeSince(ctx context.Context, since time.Time) ([]db.TaskPlanRow, error) {
	return s.inner.TaskPlansMadeSince(ctx, since)
}
func (s *decisionOnlyStore) UpdateTaskPlan(ctx context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
	return s.inner.UpdateTaskPlan(ctx, id, from, to, tasks, at)
}
func (s *decisionOnlyStore) AppendFeed(ctx context.Context, r db.FeedRow) error {
	return s.inner.AppendFeed(ctx, r)
}
func (s *decisionOnlyStore) CreateTodoContextHandoff(ctx context.Context, r db.TodoContextHandoffRow) (*db.TodoContextHandoffRow, bool, error) {
	return s.inner.CreateTodoContextHandoff(ctx, r)
}
func (s *decisionOnlyStore) UpdateTodoContextHandoffDelivery(ctx context.Context, id, targetMachine, targetSession, targetAgent, status, deliveryError string, at time.Time) (*db.TodoContextHandoffRow, error) {
	return s.inner.UpdateTodoContextHandoffDelivery(ctx, id, targetMachine, targetSession, targetAgent, status, deliveryError, at)
}
func (s *decisionOnlyStore) GetTodoContextHandoff(ctx context.Context, id string) (*db.TodoContextHandoffRow, error) {
	return s.inner.GetTodoContextHandoff(ctx, id)
}
func (s *decisionOnlyStore) GetTodoContextHandoffByOperation(ctx context.Context, todoID, operationID string) (*db.TodoContextHandoffRow, error) {
	return s.inner.GetTodoContextHandoffByOperation(ctx, todoID, operationID)
}
func (s *decisionOnlyStore) ListTodoContextHandoffs(ctx context.Context, todoID string) ([]db.TodoContextHandoffRow, error) {
	return s.inner.ListTodoContextHandoffs(ctx, todoID)
}

type multiLauncherFollowupHub struct {
	*readonlyFollowupHub
}

func (h *multiLauncherFollowupHub) DeviceCall(ctx context.Context, p assistant.DeviceCall) (json.RawMessage, error) {
	switch p.Method {
	case assistantwire.DeviceLaunchersList:
		return json.Marshal(map[string]any{
			"launchers": []proto.Launcher{
				{Name: "claude", Agent: "claude"},
				{Name: "codex", Agent: "codex"},
			},
		})
	case assistantwire.DeviceLaunchersProbe:
		var args map[string]any
		_ = json.Unmarshal(p.Params, &args)
		name, _ := args["name"].(string)
		return json.Marshal(map[string]any{"detail": proto.LauncherDetail{Agent: name}})
	case assistantwire.DeviceSessionStart, devicewire.MethodStartBackendSession:
		raw, err := h.readonlyFollowupHub.DeviceCall(ctx, p)
		if err != nil {
			return raw, err
		}
		var req map[string]any
		_ = json.Unmarshal(p.Params, &req)
		perm, _ := req["permission_mode"].(string)
		launcher, _ := req["launcher"].(string)
		var resp struct {
			Session proto.Session `json:"session"`
		}
		if json.Unmarshal(raw, &resp) == nil && resp.Session.SessionID != "" {
			if perm != "" {
				resp.Session.PermissionMode = perm
			}
			if launcher != "" {
				resp.Session.Launcher = launcher
				resp.Session.Agent = launcher
			}
			h.resumeFakeHub.mu.Lock()
			for i := range h.resumeFakeHub.sessions[p.Device] {
				if h.resumeFakeHub.sessions[p.Device][i].SessionID == resp.Session.SessionID {
					h.resumeFakeHub.sessions[p.Device][i] = resp.Session
				}
			}
			h.resumeFakeHub.mu.Unlock()
			return json.Marshal(resp)
		}
		return raw, nil
	}
	return h.readonlyFollowupHub.DeviceCall(ctx, p)
}

type deadlockTestStore struct {
	*dispositionTestStore
}

func newDeadlockTestStore() *deadlockTestStore {
	return &deadlockTestStore{dispositionTestStore: newDispositionTestStore()}
}

func (s *deadlockTestStore) EditTodo(ctx context.Context, id string, e db.TodoEdit, updatedAt time.Time) (*db.TodoRow, error) {
	row, err := s.dispositionTestStore.EditTodo(ctx, id, e, updatedAt)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.todos[id]
	if e.Done != nil {
		if *e.Done {
			at := updatedAt
			cur.DoneAt = &at
		} else {
			cur.DoneAt = nil
		}
	}
	if e.PartOf != nil {
		cur.PartOf = *e.PartOf
	}
	cur.UpdatedAt = updatedAt
	s.todos[id] = cur
	cp := cur
	_ = row
	return &cp, nil
}

func seedClosedParentInvestigationWithFollowUp(t *testing.T, followUpDoneWhen []string) (*dispositionFixture, string, string, uint64) {
	t.Helper()
	store := newDeadlockTestStore()
	hub := &readonlyFollowupHub{
		cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
		items:          map[string][]proto.Item{},
	}
	hub.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
	)
	if err := store.PutSetting(t.Context(), "assistant", map[string]any{
		"machine_id":   "server",
		"main":         "conv1",
		"tasks_kernel": true,
	}); err != nil {
		t.Fatal(err)
	}
	s := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return store },
		Logf:  func(string, ...any) {},
	})
	fx := &dispositionFixture{t: t, s: s, store: store.dispositionTestStore, hub: hub}
	now := time.Now().UTC()
	parentID := "todo_parent_inv"
	followID := "todo_child_fu"
	findingNext := "Fix retry backoff ceiling in worker loop"

	fx.store.todos[parentID] = db.TodoRow{
		ID:        parentID,
		Title:     "Investigate worker retries",
		Origin:    "conv1",
		ItemType:  db.ItemTypeTask,
		CreatedAt: now.Add(-10 * time.Minute),
		UpdatedAt: now.Add(-10 * time.Minute),
	}
	fx.store.agents = append(fx.store.agents, db.TodoAgentRow{
		TodoID:    parentID,
		MachineID: "box",
		SessionID: "worker_inv",
		Cwd:       "/code/app",
		Agent:     "claude",
		LinkedAt:  now.Add(-9 * time.Minute),
	})
	fx.hub.setSessions("box", proto.Session{
		SessionID: "worker_inv",
		MachineID: "box",
		Agent:     "claude",
		Status:    proto.StatusDone,
		State:     proto.StateIdle,
		Cwd:       "/code/app",
	})
	invRaw, _ := json.Marshal(map[string]any{
		"version":     1,
		"confirmed":   0,
		"round":       1,
		"reported_at": now.Add(-8 * time.Minute),
		"worker":      map[string]any{"machine_id": "box", "session_id": "worker_inv"},
		"items": []map[string]any{{
			"id":          "f_retry",
			"summary":     "Unbounded retry backoff",
			"next":        findingNext,
			"source":      "server/worker.go:42",
			"reported_at": now.Add(-8 * time.Minute),
		}},
	})
	fx.store.sups[parentID] = db.TodoSupervisionRow{
		TodoID:     parentID,
		Supervisor: "conv1",
		State:      "pending_review",
		Round:      1,
		DoneWhen:   []string{"Investigation report delivered"},
		Criteria: []db.TodoCriterion{{
			Criterion: "Investigation report delivered",
			State:     "met",
			Evidence:  "Report verified",
			By:        "supervisor:conv1",
		}},
		Reviews:               json.RawMessage(`[]`),
		InvestigationFindings: invRaw,
		UpdatedAt:             now.Add(-8 * time.Minute),
	}

	fx.store.todos[followID] = db.TodoRow{
		ID:        followID,
		Title:     "Implement worker retry backoff fix",
		Notes:     "Finding: " + findingNext,
		Origin:    "conv1",
		ItemType:  db.ItemTypeTask,
		PartOf:    parentID,
		CreatedAt: now.Add(-7 * time.Minute),
		UpdatedAt: now.Add(-7 * time.Minute),
	}
	fuCrit := make([]db.TodoCriterion, 0, len(followUpDoneWhen))
	for _, c := range followUpDoneWhen {
		fuCrit = append(fuCrit, db.TodoCriterion{Criterion: c, State: "open"})
	}
	fx.store.sups[followID] = db.TodoSupervisionRow{
		TodoID:     followID,
		Supervisor: "conv1",
		Round:      1,
		DoneWhen:   append([]string(nil), followUpDoneWhen...),
		Criteria:   fuCrit,
		Reviews:    json.RawMessage(`[]`),
		UpdatedAt:  now.Add(-7 * time.Minute),
	}

	// Bind finding to the open supervised follow-up and close the parent via accepted review.
	if _, err := runToolJSON(t, fx.s, "conv1", "task_review", map[string]any{
		"todo_id": parentID,
		"verdict": "findings",
		"findings_review": map[string]any{
			"version": 1,
			"dispositions": []map[string]any{{
				"id":                "f_retry",
				"follow_up_todo_id": followID,
			}},
		},
	}); err != nil {
		t.Fatalf("bind finding to follow-up: %v", err)
	}
	if _, err := runToolJSON(t, fx.s, "conv1", "task_review", map[string]any{
		"todo_id": parentID,
		"verdict": "accepted",
		"note":    "Investigation completed and finding handed off.",
		"checks": []map[string]any{{
			"criterion": "Investigation report delivered",
			"met":       true,
			"evidence":  "Report reviewed and finding tracked",
		}},
	}); err != nil {
		t.Fatalf("accept parent investigation: %v", err)
	}
	return fx, parentID, followID, 1
}

func TestDeadlock1ClosedParentFindingDoneEvidenceAndFollowUpClose(t *testing.T) {
	t.Run("settling_finding_with_done_evidence_on_closed_parent_does_not_mutate_done_when_and_frees_child", func(t *testing.T) {
		fx, parentID, followID, ver := seedClosedParentInvestigationWithFollowUp(t, []string{"Retry PR merged"})

		// Sanity check: parent brief is closed, so task_scope must stay refused.
		_, scopeErr := runToolJSON(t, fx.s, "conv1", "task_scope", map[string]any{
			"todo_id":   parentID,
			"change":    "Add finding criterion",
			"why":       "Try adding finding to closed parent",
			"done_when": []string{"Investigation report delivered", "Fix retry backoff ceiling in worker loop"},
		})
		if scopeErr == nil || !strings.Contains(scopeErr.Error(), "brief is closed") {
			t.Fatalf("expected brief is closed from task_scope, got %v", scopeErr)
		}

		// Contradictory done_evidence on closed parent must still be refused without suggesting task_scope or accepted.
		_, contraErr := runToolJSON(t, fx.s, "conv1", "task_review", map[string]any{
			"todo_id": parentID,
			"verdict": "findings",
			"findings_review": map[string]any{
				"version": ver,
				"dispositions": []map[string]any{{
					"id":            "f_retry",
					"done_evidence": "Claimed fixed",
				}},
			},
			"checks": []map[string]any{{
				"criterion": "Fix retry backoff ceiling in worker loop",
				"met":       false,
				"evidence":  "Still broken",
			}},
		})
		if contraErr == nil {
			t.Fatal("contradictory done_evidence on closed parent must be refused")
		}
		if strings.Contains(contraErr.Error(), "add it with task_scope") || strings.Contains(contraErr.Error(), `verdict="accepted"`) {
			t.Fatalf("closed-parent refusal suggested illegal action: %v", contraErr)
		}

		// Settling the finding with valid done_evidence succeeds without mutating frozen done_when.
		out, err := runToolJSON(t, fx.s, "conv1", "task_review", map[string]any{
			"todo_id": parentID,
			"verdict": "findings",
			"findings_review": map[string]any{
				"version": ver,
				"dispositions": []map[string]any{{
					"id":            "f_retry",
					"done_evidence": "Verified fix landed in commit abc123 and retry test passes.",
				}},
			},
		})
		if err != nil {
			t.Fatalf("done_evidence on closed parent failed: %v", err)
		}
		if !strings.Contains(out, "remains closed") {
			t.Fatalf("unexpected closed-parent findings reply: %s", out)
		}
		// Parent done_when must remain untouched (frozen).
		fx.store.mu.Lock()
		parentSup := fx.store.sups[parentID]
		fx.store.mu.Unlock()
		if len(parentSup.DoneWhen) != 1 || parentSup.DoneWhen[0] != "Investigation report delivered" {
			t.Fatalf("closed parent done_when was mutated: %v", parentSup.DoneWhen)
		}
		if !strings.Contains(string(parentSup.InvestigationFindings), `"done_scoped":true`) {
			t.Fatalf("closed parent finding was not marked done_scoped: %s", parentSup.InvestigationFindings)
		}

		// Now the previously bound follow-up has no open received finding and can close cleanly via task_complete.
		if _, err := runToolJSON(t, fx.s, "conv1", "task_complete", map[string]any{"id": followID}); err != nil {
			t.Fatalf("task_complete on freed follow-up failed: %v", err)
		}
	})

	t.Run("bound_followup_with_supervisor_verified_criteria_closes_via_task_complete_while_unverified_stays_blocked", func(t *testing.T) {
		fx, _, followID, _ := seedClosedParentInvestigationWithFollowUp(t, []string{"Retry PR merged"})

		// Unverified follow-up MUST remain blocked from closing via task_complete.
		if _, err := runToolJSON(t, fx.s, "conv1", "task_complete", map[string]any{"id": followID}); err == nil {
			t.Fatal("unverified follow-up closed despite open received finding")
		}

		// Supervisor verifies the follow-up's own criteria (e.g., accepted with user_check=true).
		if _, err := runToolJSON(t, fx.s, "conv1", "task_review", map[string]any{
			"todo_id":    followID,
			"verdict":    "accepted",
			"user_check": true,
			"note":       "Verified retry backoff PR and unit tests.",
			"checks": []map[string]any{{
				"criterion": "Retry PR merged",
				"met":       true,
				"evidence":  "PR #404 merged and verified",
			}},
		}); err != nil {
			t.Fatalf("user_check review on follow-up failed: %v", err)
		}

		// Closing the supervisor-verified bound follow-up now succeeds without mutating parent done_when.
		if _, err := runToolJSON(t, fx.s, "conv1", "task_complete", map[string]any{"id": followID}); err != nil {
			t.Fatalf("task_complete on supervisor-verified bound follow-up failed: %v", err)
		}
	})
}

func TestDeadlock2ClosedReadonlyOwnerDecisionAndProviderSwitchContinuation(t *testing.T) {
	const auditTitle = "Audit worker queue"

	t.Run("closed_readonly_with_owner_decision_allows_separate_writable_task_plan_but_blocks_agent_start_and_agent_note", func(t *testing.T) {
		store := newDeadlockTestStore()
		s, h := newReadonlyFollowupServiceStore(t, store)
		auditID, _ := startReadonlyAudit(t, s, h, auditTitle, true)

		// An Agent-authored decision note MUST NOT satisfy the closed read-only gate.
		store.mu.Lock()
		store.decisions = append(store.decisions, db.TodoDecisionRow{
			ID:        "dec_agent",
			TodoID:    auditID,
			Source:    db.DecisionAgent,
			Question:  "Proceed to implementation?",
			Choice:    "Approve writable implementation",
			CreatedAt: time.Now().UTC().Add(time.Second),
		})
		store.mu.Unlock()

		_, agentNoteErr := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":      auditTitle,
			"goal":       "Implement queue fix",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"workspace":  "none",
			"permission": "bypassPermissions",
			"readonly":   false,
			"why":        "box has the repository",
			"prompt":     "Implement the queue fix.",
			"done_when":  []string{"Queue fix implemented and tested"},
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Separate writable implementation after closed audit",
			}},
		}}})
		if agentNoteErr == nil {
			t.Fatal("agent-authored decision note bypassed closed read-only gate")
		}
		if strings.Contains(agentNoteErr.Error(), "continues=") {
			t.Fatalf("closed read-only refusal must not recommend continues=: %v", agentNoteErr)
		}

		// Record a genuine owner decision after the read-only start.
		store.mu.Lock()
		store.decisions = append(store.decisions, db.TodoDecisionRow{
			ID:        "dec_owner",
			TodoID:    auditID,
			Source:    db.DecisionManual,
			Question:  "Proceed to writable implementation?",
			Choice:    "Approve writable fix",
			CreatedAt: time.Now().UTC().Add(2 * time.Second),
		})
		store.mu.Unlock()

		// Direct agent_start MUST STILL be refused even with an owner decision.
		h.setConvItems("conv1", proto.Item{
			ID: "msg_direct_owner", TS: time.Now().UTC(), Role: "user", Kind: proto.KindText,
			Text: "Implement fixes from " + auditID,
		})
		if _, err := runToolJSON(t, s, "conv1", "agent_start", map[string]any{
			"machine": "box",
			"cwd":     "/code/app",
			"prompt":  "Apply fix directly",
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Direct agent_start attempt",
			}},
		}); err == nil {
			t.Fatal("direct agent_start bypassed closed read-only gate")
		}

		// Structured task_plan with distinct_from naming the closed read-only audit now auto-starts cleanly.
		out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":      auditTitle,
			"goal":       "Implement owner-approved queue fix",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"workspace":  "none",
			"permission": "bypassPermissions",
			"readonly":   false,
			"why":        "box has the repository",
			"prompt":     "Implement the owner-approved queue fix and verify tests.",
			"done_when":  []string{"Queue fix implemented and tests pass"},
			"distinct_from": []map[string]string{{
				"todo_id": auditID,
				"reason":  "Closed read-only audit; owner approved separate writable implementation",
			}},
		}}})
		if err != nil {
			t.Fatalf("owner-approved separate writable task_plan after closed read-only audit failed: %v (%s)", err, out)
		}
		waitWorkspaceCond(t, "owner-approved writable follow-up Agent to start", func() bool { return h.cleanupStarts() == 2 })
	})

	t.Run("same_machine_owner_approved_continues_across_providers_from_default_readonly_session_succeeds", func(t *testing.T) {
		store := newDecisionOnlyStore()
		baseHub := &readonlyFollowupHub{
			cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
			items:          map[string][]proto.Item{"conv1": {{Role: "user", Kind: proto.KindText, Text: "Proceed"}}},
		}
		baseHub.setSessions("server",
			proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
		)
		h := &multiLauncherFollowupHub{readonlyFollowupHub: baseHub}
		s := assistant.New(assistant.Options{
			Hub:     h,
			Devices: &legacyMultiLauncherDevices{Devices: devices.New(devices.Options{}), hub: h},
			Store:   func() assistant.Store { return store },
			Logf:    func(string, ...any) {},
		})
		if err := store.PutSetting(t.Context(), "assistant", map[string]any{
			"machine_id":    "server",
			"main":          "conv1",
			"readonly_mode": "prompt",
		}); err != nil {
			t.Fatal(err)
		}

		// Start a read-only audit on codex with permission="default" (prompt-only read-only mode) and close it.
		if out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":      "Inspect cache read-only",
			"goal":       "Audit cache behavior without editing files",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"workspace":  "none",
			"launcher":   "codex",
			"why":        "box has the repository",
			"prompt":     "Inspect the cache implementation read-only.",
			"done_when":  []string{"Audit summary reported"},
			"readonly":   true,
			"permission": "default",
		}}}); err != nil {
			t.Fatalf("read-only default task_plan failed: %v (%s)", err, out)
		}
		var auditID, sessID string
		waitWorkspaceCond(t, "read-only default audit linked", func() bool {
			if h.cleanupStarts() < 1 {
				return false
			}
			code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
			if code != http.StatusOK {
				return false
			}
			var resp struct {
				Todos []struct {
					ID     string `json:"id"`
					Title  string `json:"title"`
					Agents []struct {
						SessionID string `json:"session_id"`
					} `json:"agents"`
				} `json:"todos"`
			}
			if json.Unmarshal(body, &resp) != nil {
				return false
			}
			for _, td := range resp.Todos {
				if td.Title == "Inspect cache read-only" && len(td.Agents) == 1 {
					auditID, sessID = td.ID, td.Agents[0].SessionID
					return true
				}
			}
			return false
		})
		h.resumeFakeHub.mu.Lock()
		for i := range h.resumeFakeHub.sessions["box"] {
			if h.resumeFakeHub.sessions["box"][i].SessionID == sessID {
				h.resumeFakeHub.sessions["box"][i].Launcher = "codex"
				h.resumeFakeHub.sessions["box"][i].Agent = "codex"
				h.resumeFakeHub.sessions["box"][i].PermissionMode = "default"
				h.resumeFakeHub.sessions["box"][i].Status = proto.StatusDone
				h.resumeFakeHub.sessions["box"][i].State = proto.StateIdle
			}
		}
		h.resumeFakeHub.mu.Unlock()
		if rep := callAgentTool(t, s, "box", sessID, "report_to_supervisor", json.RawMessage(`{"kind":"done","text":"Cache audit clean.","findings":[]}`)); rep.IsError {
			t.Fatalf("read-only default audit clean report failed: %+v", rep)
		}
		requireCleanupHTTP(t, s, http.MethodPatch, "/api/v1/todos/"+auditID, map[string]any{"done": true})

		// Without owner decision, cross-provider writable escalation MUST still be refused with permission_escalation.
		unapprovedOut, unapprovedErr := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         "Implement cache fix",
			"prompt":        "Implement the cache fix.",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"launcher":      "claude",
			"readonly":      false,
			"permission":    "bypassPermissions",
			"continues":     auditID,
			"continues_why": "Switch to claude without owner approval",
		}}})
		if unapprovedErr == nil || !strings.Contains(unapprovedErr.Error(), "permission_escalation") {
			t.Fatalf("unapproved cross-provider escalation = (%q, %v), want permission_escalation", unapprovedOut, unapprovedErr)
		}

		// Record owner approval after the read-only start.
		store.addDecision(db.TodoDecisionRow{
			ID:        "dec_owner_write",
			TodoID:    auditID,
			Source:    db.DecisionCard,
			Question:  "Approve writable implementation?",
			Choice:    "Approve writable fix on box",
			CreatedAt: time.Now().UTC().Add(2 * time.Second),
		})

		// Attempting work_mode change on a closed to-do via continues must NOT suggest task_scope.
		_, contractErr := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         "Implement cache fix",
			"prompt":        "Implement the cache fix.",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"launcher":      "claude",
			"readonly":      false,
			"permission":    "bypassPermissions",
			"work_mode":     "execute",
			"continues":     auditID,
			"continues_why": "Switch to claude for implementation",
		}}})
		if contractErr == nil || strings.Contains(contractErr.Error(), "Use task_scope") || !strings.Contains(contractErr.Error(), "already closed") {
			t.Fatalf("closed continuation contract error = %v, want closed guidance without Use task_scope", contractErr)
		}

		// With owner approval and without mutating the closed brief's work_mode, same-machine provider switch to bypassPermissions succeeds.

		out, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         "Implement cache fix",
			"prompt":        "Implement the owner-approved cache fix.",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"launcher":      "claude",
			"readonly":      false,
			"permission":    "bypassPermissions",
			"continues":     auditID,
			"continues_why": "Owner approved writable implementation on claude",
		}}})
		if err != nil {
			t.Fatalf("owner-approved same-machine cross-provider writable continuation failed: %v (%s)", err, out)
		}
		waitWorkspaceCond(t, "claude writable continuation to start", func() bool { return h.cleanupStarts() == 2 })
		h.wsMu.Lock()
		perm, _ := h.backendStarts[1]["permission_mode"].(string)
		launcher, _ := h.backendStarts[1]["launcher"].(string)
		h.wsMu.Unlock()
		if perm != "bypassPermissions" || launcher != "claude" {
			t.Fatalf("continuation start = (launcher=%q, perm=%q), want (claude, bypassPermissions)", launcher, perm)
		}

		// Security invariant: an ordinary writable "default" predecessor switching providers to
		// bypassPermissions MUST remain refused even on the same machine.
		writableOut, writableErr := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":      "Writable default baseline",
			"goal":       "Run writable default task",
			"role":       "worker",
			"machine":    "box",
			"cwd":        "/code/app",
			"workspace":  "none",
			"launcher":   "claude",
			"readonly":   false,
			"permission": "default",
			"why":        "box has the repository",
			"prompt":     "Apply a small edit under default permissions.",
			"done_when":  []string{"Edit applied"},
		}}})
		if writableErr != nil {
			t.Fatalf("writable baseline task_plan failed: %v (%s)", writableErr, writableOut)
		}
		waitWorkspaceCond(t, "writable baseline Agent to start", func() bool { return h.cleanupStarts() == 3 })
		var writableID string
		waitWorkspaceCond(t, "writable baseline todo linked", func() bool {
			code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
			if code != http.StatusOK {
				return false
			}
			var resp struct {
				Todos []struct {
					ID     string `json:"id"`
					Title  string `json:"title"`
					Agents []struct {
						SessionID string `json:"session_id"`
					} `json:"agents"`
				} `json:"todos"`
			}
			if json.Unmarshal(body, &resp) != nil {
				return false
			}
			for _, td := range resp.Todos {
				if td.Title == "Writable default baseline" && len(td.Agents) == 1 {
					writableID = td.ID
					return true
				}
			}
			return false
		})
		if _, err := runToolJSON(t, s, "conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":         "Escalate writable default to bypass",
			"prompt":        "Attempt escalation across providers.",
			"role":          "worker",
			"machine":       "box",
			"cwd":           "/code/app",
			"workspace":     "none",
			"launcher":      "codex",
			"readonly":      false,
			"permission":    "bypassPermissions",
			"continues":     writableID,
			"continues_why": "Try raising permissions from default to bypassPermissions",
		}}}); err == nil || !strings.Contains(err.Error(), "permission_escalation") {
			t.Fatalf("non-readonly default -> bypassPermissions across providers was not refused: %v", err)
		}
	})
}
