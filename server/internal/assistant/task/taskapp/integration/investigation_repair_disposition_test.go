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
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// dispositionTestStore extends larkGrantStore with in-memory ReviewTodo support so
// accepted/cancelled task_review writes and todo_decisions run deterministically without Postgres.
type dispositionTestStore struct {
	*larkGrantStore
}

func newDispositionTestStore() *dispositionTestStore {
	return &dispositionTestStore{larkGrantStore: newLarkGrantStore()}
}

func (s *dispositionTestStore) ReviewTodo(
	_ context.Context,
	id, reason string,
	accepted bool,
	at time.Time,
	review *db.TodoSupervisionRow,
	notice *db.FeedRow,
	_ db.TodoReviewGuard,
	guard func() error,
) (*db.TodoRow, bool, error) {
	if guard != nil {
		if err := guard(); err != nil {
			return nil, false, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.todos[id]
	if !ok {
		return nil, false, db.ErrTodoNotFound
	}
	doneBy := db.DoneByReview
	if !accepted {
		doneBy = db.DoneByCancelled
	}
	row.DoneAt = &at
	row.DoneBy = doneBy
	row.DoneReason = reason
	row.UpdatedAt = at
	s.todos[id] = row
	if review != nil {
		s.sups[id] = *review
	}
	if notice != nil {
		s.feed = append(s.feed, *notice)
	}
	cp := row
	return &cp, true, nil
}

type dispositionFixture struct {
	t     *testing.T
	s     *assistant.Service
	store *dispositionTestStore
	hub   *readonlyFollowupHub
}

func newDispositionFixture(t *testing.T) *dispositionFixture {
	t.Helper()
	store := newDispositionTestStore()
	hub := &readonlyFollowupHub{
		cleanupTestHub: &cleanupTestHub{workspaceStartHub: newWorkspaceStartHub("/example/home", "/code/app")},
		items:          map[string][]proto.Item{},
	}
	hub.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
		proto.Session{SessionID: "conv_other", MachineID: "server", Assistant: true, Status: proto.StatusIdle, Cwd: "/home/server/.persona/assistant"},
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
	return &dispositionFixture{t: t, s: s, store: store, hub: hub}
}

func (f *dispositionFixture) seedInvestigation(id, title, origin, supervisor string, doneWhen []string, multiIssue bool) {
	f.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	row := db.TodoRow{
		ID:        id,
		Title:     title,
		Origin:    origin,
		ItemType:  db.ItemTypeTask,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := f.store.CreateTodo(f.t.Context(), row); err != nil {
		f.t.Fatal(err)
	}
	sup := db.TodoSupervisionRow{
		TodoID:     id,
		Supervisor: supervisor,
		State:      "pending_review",
		DoneWhen:   doneWhen,
		Reviews:    json.RawMessage(`[]`),
		UpdatedAt:  now,
	}
	if multiIssue {
		sup.InvestigationFindings = json.RawMessage(`{"version":1,"confirmed":0,"round":0,"stale":true,"items":[{"id":"f1","summary":"Web model label mismatch","next":"Fix model label rendering","source":"web/model.ts:12"}]}`)
	}
	if err := f.store.PutTodoSupervision(f.t.Context(), sup); err != nil {
		f.t.Fatal(err)
	}
}

func (f *dispositionFixture) seedTodo(row db.TodoRow, sup *db.TodoSupervisionRow) {
	f.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	if row.CreatedAt.IsZero() {
		row.CreatedAt = now
	}
	if row.UpdatedAt.IsZero() {
		row.UpdatedAt = now
	}
	if row.ItemType == "" {
		row.ItemType = db.ItemTypeTask
	}
	if err := f.store.CreateTodo(f.t.Context(), row); err != nil {
		f.t.Fatal(err)
	}
	if sup != nil {
		if sup.UpdatedAt.IsZero() {
			sup.UpdatedAt = now
		}
		if len(sup.Reviews) == 0 {
			sup.Reviews = json.RawMessage(`[]`)
		}
		if err := f.store.PutTodoSupervision(f.t.Context(), *sup); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *dispositionFixture) tool(conv, name string, args map[string]any) proto.ToolResult {
	f.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.s.Tool(f.t.Context(), assistant.ToolCall{
		Name:      name,
		MachineID: "server",
		SessionID: conv,
		Arguments: raw,
	})
}

func (f *dispositionFixture) httpJSON(method, path string, body any) (int, []byte) {
	f.t.Helper()
	var reader *strings.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = strings.NewReader(string(b))
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequestWithContext(f.t.Context(), method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.s.ServeHTTP(w, req)
	return w.Code, w.Body.Bytes()
}

func (f *dispositionFixture) repairDecisionArgs(todoID string) map[string]any {
	return map[string]any{
		"todo_id":         todoID,
		"verdict":         "needs_user",
		"prior_decision":  "none",
		"new_context":     "Investigation confirmed the Web model label displays stale names.",
		"why_owner":       "priority",
		"headline":        "Fix the Web model-label display bug?",
		"recommend":       "Fix",
		"cost_of_waiting": "Users keep seeing stale model names in the UI.",
		"options": []map[string]string{
			{"label": "Fix", "leads_to": "Approve opening a repair task and PR"},
			{"label": "Don't fix now", "leads_to": "Record the decision and close the follow-up"},
			{"label": "Already handled", "leads_to": "Close as already addressed elsewhere"},
		},
	}
}

func (f *dispositionFixture) readAsk(todoID string) (askedAt, how string, open bool) {
	f.t.Helper()
	var asks map[string]struct {
		AskedAt    string `json:"asked_at"`
		AcceptedAt string `json:"accepted_at"`
		How        string `json:"how"`
	}
	raw, ok := f.store.Raw("assistant.acceptance")
	if !ok || len(raw) == 0 {
		return "", "", false
	}
	if err := json.Unmarshal(raw, &asks); err != nil {
		f.t.Fatal(err)
	}
	a, ok := asks[todoID]
	if !ok || a.AskedAt == "" {
		return "", "", false
	}
	return a.AskedAt, a.How, a.AcceptedAt == ""
}

func TestInvestigationRepairDisposition(t *testing.T) {
	const criterion = "Confirm root cause of Web model-label display bug"
	const deferred = "Owner to decide whether to fix the Web model-label display bug"
	metCheck := []map[string]any{{
		"criterion": criterion,
		"met":       true,
		"evidence":  "Confirmed label formatting reads stale cached field in web model view.",
	}}

	t.Run("rejects_inert_follow_up_on_accepted_and_user_check", func(t *testing.T) {
		for _, userCheck := range []bool{false, true} {
			name := "direct_accept"
			if userCheck {
				name = "user_check"
			}
			t.Run(name, func(t *testing.T) {
				fx := newDispositionFixture(t)
				fx.seedInvestigation("todo_inv", "Investigate Web model label bug", "conv1", "conv1", []string{criterion}, false)
				fx.seedTodo(db.TodoRow{
					ID:     "todo_inert",
					Title:  "Repair Web model-label display bug",
					Notes:  "Ask the owner before opening an Issue + PR.",
					Origin: "conv1",
					PartOf: "todo_inv",
				}, nil)

				for _, mode := range []string{
					taskapp.FollowUpModeDecide,
					taskapp.FollowUpModeFixNow,
					taskapp.FollowUpModeScheduled,
					taskapp.FollowUpModeDone,
					taskapp.FollowUpModeDropped,
				} {
					res := fx.tool("conv1", "task_review", map[string]any{
						"todo_id":           "todo_inv",
						"verdict":           "accepted",
						"user_check":        userCheck,
						"checks":            metCheck,
						"note":              "Investigation complete.",
						"deferred_scope":    deferred,
						"follow_up_todo_id": "todo_inert",
						"follow_up_mode":    mode,
					})
					if !res.IsError {
						t.Fatalf("mode=%s user_check=%v accepted inert follow-up: %+v", mode, userCheck, res)
					}
				}

				row, err := fx.store.GetTodo(t.Context(), "todo_inv")
				if err != nil || row.DoneAt != nil {
					t.Fatalf("refused acceptance mutated parent todo: %+v, %v", row, err)
				}
				if _, _, open := fx.readAsk("todo_inv"); open {
					t.Fatal("refused acceptance created an acceptance ask")
				}
			})
		}
	})

	t.Run("ordinary_investigation_user_check_pass_keeps_repair_decision_open_and_fix_starts_plan", func(t *testing.T) {
		fx := newDispositionFixture(t)
		fx.seedInvestigation("todo_inv", "Investigate Web model label bug", "conv1", "conv1", []string{criterion}, false)
		fx.seedTodo(db.TodoRow{
			ID:     "todo_repair",
			Title:  "Fix Web model-label display bug",
			Origin: "conv1",
			PartOf: "todo_inv",
		}, nil)

		// Step 1: Ordinary investigation opens needs_user directly on its unsupervised linked follow-up child.
		decRes := fx.tool("conv1", "task_review", fx.repairDecisionArgs("todo_repair"))
		if decRes.IsError {
			t.Fatalf("needs_user on linked follow-up child failed: %+v", decRes)
		}
		repairAskedAt, _, repairOpen := fx.readAsk("todo_repair")
		if !repairOpen || repairAskedAt == "" {
			t.Fatalf("expected open repair decision ask on todo_repair; asked=%q open=%v", repairAskedAt, repairOpen)
		}

		// Step 2: Accept parent investigation with user_check=true + follow_up_mode="decide".
		accRes := fx.tool("conv1", "task_review", map[string]any{
			"todo_id":           "todo_inv",
			"verdict":           "accepted",
			"user_check":        true,
			"checks":            metCheck,
			"note":              "Root cause verified.",
			"deferred_scope":    deferred,
			"follow_up_todo_id": "todo_repair",
			"follow_up_mode":    taskapp.FollowUpModeDecide,
		})
		if accRes.IsError {
			t.Fatalf("accepted with decision-backed follow-up failed: %+v", accRes)
		}
		if len(accRes.Content) == 0 || !strings.Contains(accRes.Content[0].Text, "Separate repair decision remains open on todo_repair") {
			t.Fatalf("acceptance response did not distinguish separate repair decision: %+v", accRes)
		}

		// Verify persisted TaskReview records follow_up_mode="decide" and ask distinguishes report vs repair.
		invAskedAt, invHow, invOpen := fx.readAsk("todo_inv")
		if !invOpen || invAskedAt == "" {
			t.Fatalf("expected open report verification ask on todo_inv; asked=%q open=%v", invAskedAt, invOpen)
		}
		if !strings.Contains(strings.ToLower(invHow), "separate repair decision") && !strings.Contains(invHow, "独立的修复决策") {
			t.Fatalf("report verification How text did not distinguish report vs repair decision: %q", invHow)
		}
		sups, err := fx.store.ListTodoSupervision(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		var savedReviews []assistant.TaskReview
		for _, sup := range sups {
			if sup.TodoID == "todo_inv" {
				if err := json.Unmarshal(sup.Reviews, &savedReviews); err != nil {
					t.Fatal(err)
				}
			}
		}
		if len(savedReviews) == 0 || savedReviews[len(savedReviews)-1].FollowUpMode != taskapp.FollowUpModeDecide {
			t.Fatalf("follow_up_mode not persisted in parent supervision: %+v", savedReviews)
		}

		// Step 3: Owner taps Pass on the investigation report. Parent closes; repair decision remains open.
		code, body := fx.httpJSON(http.MethodPost, "/api/v1/todos/todo_inv/accept", map[string]any{"asked_at": invAskedAt})
		if code != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
			t.Fatalf("owner Pass on report failed: %d %s", code, body)
		}
		invRow, err := fx.store.GetTodo(t.Context(), "todo_inv")
		if err != nil || invRow.DoneAt == nil {
			t.Fatalf("owner Pass did not close investigation report: %+v, %v", invRow, err)
		}
		repairRow, err := fx.store.GetTodo(t.Context(), "todo_repair")
		if err != nil || repairRow.DoneAt != nil {
			t.Fatalf("owner Pass on report unexpectedly closed repair follow-up: %+v, %v", repairRow, err)
		}
		if _, _, stillOpen := fx.readAsk("todo_repair"); !stillOpen {
			t.Fatal("owner Pass on report unexpectedly closed the separate repair decision")
		}

		// Step 4: Owner chooses "Fix" on the separate repair decision.
		code, body = fx.httpJSON(http.MethodPost, "/api/v1/todos/todo_repair/accept", map[string]any{
			"asked_at": repairAskedAt,
			"option":   "Fix",
		})
		if code != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
			t.Fatalf("owner Fix choice failed: %d %s", code, body)
		}
		decisions, err := fx.store.ListTodoDecisions(t.Context(), "todo_repair", false)
		if err != nil || len(decisions) == 0 || decisions[len(decisions)-1].Choice != "Fix" {
			t.Fatalf("owner Fix decision not recorded: %+v, %v", decisions, err)
		}
		if _, _, stillOpen := fx.readAsk("todo_repair"); stillOpen {
			t.Fatal("repair decision ask remained open after owner chose Fix")
		}

		// Step 5: Supervisor enters the normal task_plan flow after Fix approval.
		planRes := fx.tool("conv1", "task_plan", map[string]any{"tasks": []map[string]any{{
			"title":     "Implement Web model-label fix",
			"goal":      "Fix Web model-label rendering per approved repair decision",
			"role":      "worker",
			"machine":   "box",
			"cwd":       "/code/app",
			"workspace": "none",
			"readonly":  true,
			"why":       "box has the repository",
			"prompt":    "Apply the approved fix for the Web model-label bug.",
			"done_when": []string{"Model label renders current name"},
			"part_of":   "todo_inv",
		}}})
		if planRes.IsError {
			t.Fatalf("task_plan after Fix approval failed: %+v", planRes)
		}
	})

	t.Run("dont_fix_now_records_decision_and_closes_follow_up_quietly", func(t *testing.T) {
		fx := newDispositionFixture(t)
		fx.seedInvestigation("todo_inv", "Investigate Web model label bug", "conv1", "conv1", []string{criterion}, false)
		fx.seedTodo(db.TodoRow{
			ID:     "todo_repair",
			Title:  "Fix Web model-label display bug",
			Origin: "conv1",
			After:  []string{"todo_inv"},
		}, nil)

		if res := fx.tool("conv1", "task_review", fx.repairDecisionArgs("todo_repair")); res.IsError {
			t.Fatalf("needs_user on after-linked follow-up failed: %+v", res)
		}
		repairAskedAt, _, repairOpen := fx.readAsk("todo_repair")
		if !repairOpen {
			t.Fatal("expected open repair decision ask")
		}

		// Direct supervisor acceptance (user_check=false) closes report while keeping repair decision open.
		if res := fx.tool("conv1", "task_review", map[string]any{
			"todo_id":           "todo_inv",
			"verdict":           "accepted",
			"checks":            metCheck,
			"note":              "Root cause verified.",
			"deferred_scope":    deferred,
			"follow_up_todo_id": "todo_repair",
			"follow_up_mode":    taskapp.FollowUpModeDecide,
		}); res.IsError {
			t.Fatalf("direct acceptance with decide follow-up failed: %+v", res)
		}

		// Owner chooses "Don't fix now".
		code, body := fx.httpJSON(http.MethodPost, "/api/v1/todos/todo_repair/accept", map[string]any{
			"asked_at": repairAskedAt,
			"option":   "Don't fix now",
		})
		if code != http.StatusOK || !strings.Contains(string(body), `"ok":true`) {
			t.Fatalf("owner Don't fix now choice failed: %d %s", code, body)
		}
		decisions, err := fx.store.ListTodoDecisions(t.Context(), "todo_repair", false)
		if err != nil || len(decisions) == 0 || decisions[len(decisions)-1].Choice != "Don't fix now" {
			t.Fatalf("exact Don't fix now decision not recorded: %+v, %v", decisions, err)
		}

		// Supervisor shelves/closes the follow-up cleanly via cancelled.
		cancelRes := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": "todo_repair",
			"verdict": "cancelled",
			"note":    "Owner chose Don't fix now.",
		})
		if cancelRes.IsError {
			t.Fatalf("cancelling declined follow-up failed: %+v", cancelRes)
		}
		repairRow, err := fx.store.GetTodo(t.Context(), "todo_repair")
		if err != nil || repairRow.DoneAt == nil || repairRow.DoneBy != db.DoneByCancelled {
			t.Fatalf("declined follow-up was not closed as cancelled: %+v, %v", repairRow, err)
		}
		if _, _, stillOpen := fx.readAsk("todo_repair"); stillOpen {
			t.Fatal("declined follow-up still has an open decision ask")
		}
	})

	t.Run("legitimate_handoffs_pass_fix_now_scheduled_done_dropped", func(t *testing.T) {
		now := time.Now().UTC().Truncate(time.Second)
		remind := now.Add(24 * time.Hour)
		doneAt := now.Add(-time.Minute)

		cases := []struct {
			name   string
			mode   string
			child  db.TodoRow
			sup    *db.TodoSupervisionRow
			noTodo bool
			note   string
		}{
			{
				name: "fix_now_with_plan_and_supervision",
				mode: taskapp.FollowUpModeFixNow,
				child: db.TodoRow{
					ID: "todo_child", Title: "Repair model label", Origin: "conv1", PartOf: "todo_inv", PlanID: "plan_1",
				},
				sup: &db.TodoSupervisionRow{TodoID: "todo_child", Supervisor: "conv1", State: "working"},
			},
			{
				name: "fix_now_with_completed_repair",
				mode: taskapp.FollowUpModeFixNow,
				child: db.TodoRow{
					ID: "todo_child", Title: "Repair model label", Origin: "conv1", PartOf: "todo_inv", DoneAt: &doneAt, DoneBy: db.DoneByReview,
				},
				sup: &db.TodoSupervisionRow{TodoID: "todo_child", Supervisor: "conv1", State: "accepted"},
			},
			{
				name: "scheduled_with_reminder",
				mode: taskapp.FollowUpModeScheduled,
				child: db.TodoRow{
					ID: "todo_child", Title: "Review model label after release", Origin: "conv1", PartOf: "todo_inv", RemindAt: &remind,
				},
			},
			{
				name: "done_with_completed_follow_up",
				mode: taskapp.FollowUpModeDone,
				child: db.TodoRow{
					ID: "todo_child", Title: "Repair model label", Origin: "conv1", PartOf: "todo_inv", DoneAt: &doneAt, DoneBy: db.DoneByReview,
				},
			},
			{
				name: "dropped_with_cancelled_follow_up",
				mode: taskapp.FollowUpModeDropped,
				child: db.TodoRow{
					ID: "todo_child", Title: "Optional cleanup", Origin: "conv1", PartOf: "todo_inv", DoneAt: &doneAt, DoneBy: db.DoneByCancelled,
				},
			},
			{
				name:   "dropped_in_place_with_rationale",
				mode:   taskapp.FollowUpModeDropped,
				noTodo: true,
				note:   "No follow-up: cosmetic legacy view is scheduled for removal.",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fx := newDispositionFixture(t)
				fx.seedInvestigation("todo_inv", "Investigate Web model label bug", "conv1", "conv1", []string{criterion}, false)
				args := map[string]any{
					"todo_id":        "todo_inv",
					"verdict":        "accepted",
					"checks":         metCheck,
					"note":           tc.note,
					"deferred_scope": deferred,
					"follow_up_mode": tc.mode,
				}
				if !tc.noTodo {
					fx.seedTodo(tc.child, tc.sup)
					args["follow_up_todo_id"] = tc.child.ID
					if args["note"] == "" {
						args["note"] = "Investigation complete."
					}
				}
				res := fx.tool("conv1", "task_review", args)
				if res.IsError {
					t.Fatalf("legitimate handoff %s refused: %+v", tc.name, res)
				}
				row, err := fx.store.GetTodo(t.Context(), "todo_inv")
				if err != nil || row.DoneAt == nil {
					t.Fatalf("legitimate handoff %s did not close parent: %+v, %v", tc.name, row, err)
				}
			})
		}
	})

	t.Run("cross_conversation_review_refused", func(t *testing.T) {
		fx := newDispositionFixture(t)
		fx.seedInvestigation("todo_inv", "Investigate Web model label bug", "conv1", "conv1", []string{criterion}, false)
		fx.seedTodo(db.TodoRow{
			ID:     "todo_repair",
			Title:  "Fix Web model-label display bug",
			Origin: "conv_other",
			PartOf: "todo_inv",
		}, nil)

		// conv_other does not supervise todo_inv and must not mint a child decision piece for it.
		if res := fx.tool("conv_other", "task_review", fx.repairDecisionArgs("todo_repair")); !res.IsError {
			t.Fatalf("unauthorized conversation opened child decision piece: %+v", res)
		}
		// conv_other also cannot review conv1's investigation.
		if res := fx.tool("conv_other", "task_review", map[string]any{
			"todo_id": "todo_inv",
			"verdict": "accepted",
			"checks":  metCheck,
		}); !res.IsError {
			t.Fatalf("unauthorized conversation accepted parent investigation: %+v", res)
		}
	})

	t.Run("stale_multi_issue_findings_still_block_acceptance_and_allow_cancel", func(t *testing.T) {
		fx := newDispositionFixture(t)
		fx.seedInvestigation("todo_multi", "Multi-issue audit", "conv1", "conv1", []string{criterion}, true)
		fx.seedTodo(db.TodoRow{
			ID:     "todo_repair",
			Title:  "Fix model label rendering",
			Origin: "conv1",
			PartOf: "todo_multi",
		}, nil)

		// Even with follow_up_mode=dropped, stale unconfirmed multi-issue findings must still refuse acceptance.
		accRes := fx.tool("conv1", "task_review", map[string]any{
			"todo_id":        "todo_multi",
			"verdict":        "accepted",
			"checks":         metCheck,
			"note":           "No follow-up: trying to bypass stale findings.",
			"deferred_scope": "Fix model label rendering",
			"follow_up_mode": taskapp.FollowUpModeDropped,
		})
		if !accRes.IsError {
			t.Fatalf("stale multi-issue investigation bypassed findings gate: %+v", accRes)
		}

		// Multi-issue investigation still blocks unsupervised child decision piece unless question matches f.Next.
		mismatchArgs := fx.repairDecisionArgs("todo_repair")
		if res := fx.tool("conv1", "task_review", mismatchArgs); !res.IsError {
			t.Fatalf("multi-issue child decision bypassed exact next-action check: %+v", res)
		}

		// Cancelling a stale multi-issue investigation still works cleanly.
		cancelRes := fx.tool("conv1", "task_review", map[string]any{
			"todo_id": "todo_multi",
			"verdict": "cancelled",
			"note":    "Superseded by fresh audit.",
		})
		if cancelRes.IsError {
			t.Fatalf("cancelling stale multi-issue investigation failed: %+v", cancelRes)
		}
	})

	t.Run("legacy_tasks_and_no_keyword_only_inference", func(t *testing.T) {
		fx := newDispositionFixture(t)
		fx.seedInvestigation("todo_legacy", "Legacy report mentioning bug", "conv1", "conv1", []string{criterion}, false)
		fx.seedTodo(db.TodoRow{
			ID:     "todo_legacy_child",
			Title:  "Check whether to fix legacy label",
			Notes:  "需要用户决定 whether to fix",
			Origin: "conv1",
			PartOf: "todo_legacy",
		}, nil)

		// Without follow_up_mode, legacy open linked handoffs still pass regardless of prose keywords.
		res := fx.tool("conv1", "task_review", map[string]any{
			"todo_id":           "todo_legacy",
			"verdict":           "accepted",
			"checks":            metCheck,
			"note":              "Report confirms a minor UI bug; 需要用户决定 whether to fix.",
			"deferred_scope":    "需要用户决定 whether to fix the legacy label",
			"follow_up_todo_id": "todo_legacy_child",
		})
		if res.IsError {
			t.Fatalf("legacy handoff without follow_up_mode was refused by keyword inference: %+v", res)
		}

		// Ordinary report mentioning a bug without deferred_scope or follow_up_mode accepts cleanly.
		fxProse := newDispositionFixture(t)
		fxProse.seedInvestigation("todo_prose", "Read-only research mentioning bug", "conv1", "conv1", []string{criterion}, false)
		proseRes := fxProse.tool("conv1", "task_review", map[string]any{
			"todo_id": "todo_prose",
			"verdict": "accepted",
			"checks":  metCheck,
			"note":    "Observed a bug in historical logs; documented as requested.",
		})
		if proseRes.IsError {
			t.Fatalf("ordinary report mentioning bug was falsely refused: %+v", proseRes)
		}
	})
}
