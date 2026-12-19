//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

type readonlyDecisionStore struct {
	*planMemStore
	rows []db.TodoDecisionRow
}

func newReadonlyDecisionStore() *readonlyDecisionStore {
	return &readonlyDecisionStore{planMemStore: &planMemStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}}
}

func (st *readonlyDecisionStore) UpdateTaskPlan(_ context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
	st.pmu.Lock()
	defer st.pmu.Unlock()
	row, ok := st.plans[id]
	if !ok || row.State != from {
		return false, nil
	}
	row.State, row.Tasks, row.UpdatedAt = to, tasks, at
	st.plans[id] = row
	return true, nil
}

func (st *readonlyDecisionStore) ListTodoDecisions(_ context.Context, todoID string, _ bool) ([]db.TodoDecisionRow, error) {
	var rows []db.TodoDecisionRow
	for _, row := range st.rows {
		if row.TodoID == todoID && row.SupersededBy == "" {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func TestReadonlyOwnerApprovedContinuation(t *testing.T) {
	ctx := context.Background()
	dispatchedAt := time.Now().UTC().Add(-time.Minute)
	for _, tc := range []struct {
		name, source, question, choice, reason string
		createdAt                              time.Time
		want                                   bool
	}{
		{name: "owner chooses writable agent", source: db.DecisionManual, question: "Continue?", choice: "Approve and use a writable Agent", createdAt: dispatchedAt.Add(time.Minute), want: true},
		{name: "owner says implement directly", source: db.DecisionCard, question: "Investigation is done", choice: "Do it directly", reason: "直接修复并提交", createdAt: dispatchedAt.Add(time.Minute), want: true},
		{name: "agent note is not owner approval", source: db.DecisionAgent, question: "Scope", choice: "Writable", reason: "The owner probably agrees", createdAt: dispatchedAt.Add(time.Minute)},
		{name: "any current owner decision after readonly start", source: db.DecisionManual, question: "Which target?", choice: "Production", createdAt: dispatchedAt.Add(time.Minute), want: true},
		{name: "decision predates readonly start", source: db.DecisionManual, question: "Continue?", choice: "Approve and use a writable Agent", createdAt: dispatchedAt.Add(-time.Second)},
		{name: "outcome is not owner approval", source: db.DecisionOutcome, question: "Result", choice: "Approve writable implementation", createdAt: dispatchedAt.Add(time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newReadonlyDecisionStore()
			e := newThreadEnv(t, st)
			todo, err := e.s.createTaskTodo(ctx, "Inspect the failure", "Find the cause", "m1", "", "")
			if err != nil {
				t.Fatal(err)
			}
			if err := e.s.linkTodoAgent(ctx, todo.ID, "box", "agent01", todo.Title, "/code/app", "claude"); err != nil {
				t.Fatal(err)
			}
			e.s.restage(ctx, todo.ID, func(stage *todoStage) {
				stage.Readonly, stage.ReadonlyAt = true, dispatchedAt
			})
			st.rows = []db.TodoDecisionRow{{ID: "dec_1", TodoID: todo.ID, Question: tc.question, Choice: tc.choice,
				Reason: tc.reason, Source: tc.source, CreatedAt: tc.createdAt}}
			mode := "bypassPermissions"
			task := PlanTask{Continues: todo.ID, ContinuesWhy: "Implement the diagnosed fix", Permission: mode, CallerPermission: &mode}
			err = e.s.takeOver(ctx, "m1", &task, false)
			if tc.want {
				if err != nil || task.ReadonlyScopeChange || !task.ReadonlyOwnerApproved {
					t.Fatalf("approved takeover: err=%v gate=%v approved=%v", err, task.ReadonlyScopeChange, task.ReadonlyOwnerApproved)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "read-only") && !strings.Contains(err.Error(), "只读") {
				t.Fatalf("unapproved takeover error = %v", err)
			}
			if !strings.Contains(err.Error(), "needs_user") || !strings.Contains(err.Error(), "task_decided") {
				t.Fatalf("refusal does not explain recovery: %v", err)
			}
		})
	}
}

func TestUnstartedWritablePlanDoesNotClearReadonlyGate(t *testing.T) {
	ctx := context.Background()
	e := newThreadEnv(t, nil)
	todo, err := e.s.createTaskTodo(ctx, "Inspect once", "Find the cause", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	dispatchedAt := time.Now().UTC().Add(-time.Minute)
	e.s.restage(ctx, todo.ID, func(stage *todoStage) { stage.Readonly, stage.ReadonlyAt = true, dispatchedAt })
	mode := "bypassPermissions"
	first := PlanTask{Continues: todo.ID, ContinuesWhy: "implement the fix", Permission: mode, CallerPermission: &mode}
	if err := e.s.takeOver(ctx, "m1", &first, true); err != nil || !first.ReadonlyScopeChange {
		t.Fatalf("first writable plan: err=%v gate=%v", err, first.ReadonlyScopeChange)
	}
	if stage := e.s.todoStages(ctx)[todo.ID]; !stage.Readonly || stage.ReadonlyAt.IsZero() {
		t.Fatalf("planning changed the predecessor stage: %+v", stage)
	}
	first.Title, first.Prompt, first.Machine, first.Cwd = "Implement", "Try the fix", "box", "/code/app"
	plan := &TaskPlan{ID: "plan_unstarted_writable", Conversation: "m1", State: planOpen, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		Tasks: []PlanTask{first}}
	if err := e.s.savePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	e.f.failStart = errors.New("synthetic start failure before any Agent runs")
	if _, err := e.s.startPlan(ownerStart(ctx), plan.ID, nil, false); err != nil {
		t.Fatalf("owner-started plan admission: %v", err)
	}
	waitFor(t, "failed launch to finish", func() bool { return e.s.taskStarting.Load() == 0 })
	if stage := e.s.todoStages(ctx)[todo.ID]; !stage.Readonly || stage.ReadonlyAt.IsZero() {
		t.Fatalf("failed or unstarted launch cleared readonly scope: %+v", stage)
	}
	second := PlanTask{Continues: todo.ID, ContinuesWhy: "implement it again", Permission: mode, CallerPermission: &mode}
	if err := e.s.takeOver(ctx, "m1", &second, false); err == nil || !strings.Contains(err.Error(), "needs_user") {
		t.Fatalf("second writable plan escaped the owner gate: %v", err)
	}
}

func TestReadonlyHistoryWithoutStartPermissionStillGates(t *testing.T) {
	ctx := context.Background()
	st := newReadonlyDecisionStore()
	e := newThreadEnv(t, st)
	todo, err := e.s.createTaskTodo(ctx, "Inspect once", "Find the cause", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	// Old rows can lose the stage marker while their started plan still carries readonly=true and no
	// start_permission. The history fallback must not depend on the latter.
	st.plans["plan_old_readonly"] = db.TaskPlanRow{ID: "plan_old_readonly", Conversation: "m1", State: planStarted,
		UpdatedAt: time.Now().UTC().Add(-time.Minute), Tasks: json.RawMessage(`[{"todo_id":"` + todo.ID + `","readonly":true}]`)}
	mode := "bypassPermissions"
	task := PlanTask{Continues: todo.ID, ContinuesWhy: "implement the fix", Permission: mode, CallerPermission: &mode}
	if err := e.s.takeOver(ctx, "m1", &task, true); err != nil || !task.ReadonlyScopeChange {
		t.Fatalf("readonly history was forgotten: err=%v gate=%v", err, task.ReadonlyScopeChange)
	}
}

func TestReadonlyOwnerApprovedPlanStartsOnSameTodo(t *testing.T) {
	ctx := context.Background()
	st := newReadonlyDecisionStore()
	e := newThreadEnv(t, st)
	e.s.mainPlansWait = false
	todo, err := e.s.createTaskTodo(ctx, "Inspect the failure", "Find the cause", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.linkTodoAgent(ctx, todo.ID, "box", "agent01", todo.Title, "/code/app", "claude"); err != nil {
		t.Fatal(err)
	}
	dispatchedAt := time.Now().UTC().Add(-time.Minute)
	e.s.restage(ctx, todo.ID, func(stage *todoStage) { stage.Readonly, stage.ReadonlyAt = true, dispatchedAt })
	st.rows = []db.TodoDecisionRow{{ID: "dec_owner", TodoID: todo.ID, Question: "Continue?",
		Choice: "Approve and use a writable Agent", Source: db.DecisionManual, CreatedAt: dispatchedAt.Add(time.Second)}}
	mode := "bypassPermissions"
	plan := &TaskPlan{ID: "plan_readonly_approved", Conversation: "m1", State: planOpen, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
		Tasks: []PlanTask{{Title: "Implement the fix", Prompt: "Implement and test the diagnosed fix", Role: "worker",
			Machine: "box", Cwd: "/code/app", Launcher: "claude", Permission: mode, CallerPermission: &mode,
			Continues: todo.ID, ContinuesWhy: "Implement the diagnosed fix after owner approval", ReuseTodo: todo.ID}}}
	if err := e.s.savePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	started, err := e.s.startPlan(ctx, plan.ID, nil, false)
	if err != nil {
		t.Fatalf("start approved plan: %v", err)
	}
	if started.State != planStarted || len(started.Tasks) != 1 || started.Tasks[0].TodoID != todo.ID || started.Tasks[0].Readonly {
		t.Fatalf("plan did not start writable on original todo: state=%s tasks=%+v", started.State, started.Tasks)
	}
	waitFor(t, "writable replacement Agent start", func() bool { return len(e.f.started()) == 1 && e.s.taskStarting.Load() == 0 })
	starts := e.f.started()
	if starts[0]["permission_mode"] != mode {
		t.Fatalf("replacement start = %v, want permission_mode=%s", starts[0], mode)
	}
}

func TestReadonlyOverlapExplainsScopeInsteadOfDuplicateDispatch(t *testing.T) {
	e := newThreadEnv(t, nil)
	todo, err := e.s.createTaskTodo(context.Background(), "Inspect the failure", "Find the cause", "m1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	e.s.restage(context.Background(), todo.ID, func(stage *todoStage) { stage.Readonly = true })
	match := e.s.makeOverlapMatch(t.Context(), 0, assistantwire.PlanOverlapCertaintyConfirmed, false, todo)
	err = e.s.overlapErrorForMatch(t.Context(), "m1", PlanTask{}, match)
	if err == nil || !strings.Contains(err.Error(), "needs_user") || !strings.Contains(err.Error(), "continues=") {
		t.Fatalf("readonly overlap error = %v", err)
	}
	if strings.Contains(err.Error(), "high overlap") {
		t.Fatalf("readonly refusal was reported as overlap: %v", err)
	}
}

// A read-only continuation keeps the predecessor's permission ceiling. A predecessor already using
// bypassPermissions may keep it on another allow-all provider when no explicit permission is named;
// a plan predecessor never gains a broader mode, even in prompt mode when an explicit permission is
// normalized away. The target's ordinary read-only policy still applies when it cannot run bypassPermissions.
func TestReadonlyContinuationPermissionCeiling(t *testing.T) {
	for _, tc := range []struct {
		name               string
		source             string
		sourceAgent        string
		sourcePermission   string
		target             string
		readonlyMode       string
		permission         string
		explicitPermission bool
		wantPermission     string
	}{
		{name: "claude_to_agy_preserves_bypass", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "agy", wantPermission: "bypassPermissions"},
		{name: "agy_to_claude_preserves_bypass", source: "agy", sourceAgent: "agy", sourcePermission: "bypassPermissions", target: "claude", wantPermission: "bypassPermissions"},
		{name: "plan_predecessor_does_not_escalate", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", wantPermission: "plan"},
		{name: "bypass_predecessor_on_codex_keeps_plan", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "codex", wantPermission: "plan"},
		{name: "bypass_predecessor_on_agy_prompt_mode", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "agy", readonlyMode: readonlyPrompt, wantPermission: "bypassPermissions"},
		{name: "plan_predecessor_on_agy_prompt_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", readonlyMode: readonlyPrompt, wantPermission: "plan"},
		{name: "plan_predecessor_with_explicit_plan_in_prompt_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", readonlyMode: readonlyPrompt, permission: "plan", explicitPermission: true, wantPermission: "plan"},
		{name: "plan_predecessor_with_explicit_default_in_prompt_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", readonlyMode: readonlyPrompt, permission: "default", explicitPermission: true, wantPermission: "plan"},
		{name: "plan_predecessor_with_explicit_bypass_in_prompt_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", readonlyMode: readonlyPrompt, permission: "bypassPermissions", explicitPermission: true, wantPermission: "plan"},
		{name: "plan_predecessor_claude_to_codex_with_explicit_default_in_prompt_mode", source: "claude", sourceAgent: "claude", sourcePermission: "plan", target: "codex", readonlyMode: readonlyPrompt, permission: "default", explicitPermission: true, wantPermission: "plan"},
		{name: "default_predecessor_does_not_escalate", source: "claude", sourceAgent: "claude", sourcePermission: "default", target: "agy", wantPermission: "plan"},
		{name: "default_predecessor_prompt_mode_does_not_escalate", source: "claude", sourceAgent: "claude", sourcePermission: "default", target: "agy", readonlyMode: readonlyPrompt, wantPermission: "default"},
		{name: "accept_edits_predecessor_does_not_escalate", source: "claude", sourceAgent: "claude", sourcePermission: "acceptEdits", target: "agy", wantPermission: "plan"},
		{name: "accept_edits_predecessor_prompt_mode_does_not_escalate", source: "claude", sourceAgent: "claude", sourcePermission: "acceptEdits", target: "agy", readonlyMode: readonlyPrompt, wantPermission: "default"},
		{name: "explicit_plan_is_not_replaced", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "agy", permission: "plan", explicitPermission: true, wantPermission: "plan"},
		{name: "explicit_default_in_prompt_mode_is_not_replaced", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "agy", readonlyMode: readonlyPrompt, permission: "default", explicitPermission: true, wantPermission: "default"},
		{name: "bypass_predecessor_on_codex_prompt_mode", source: "claude", sourceAgent: "claude", sourcePermission: "bypassPermissions", target: "codex", readonlyMode: readonlyPrompt, wantPermission: "default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, todo, _ := setupHandoffFixture(t, nil, tc.source, tc.sourceAgent, tc.sourcePermission, proto.Session{
				SessionID: "agent01", Status: proto.StatusIdle, State: proto.StateIdle,
			})
			e.s.mainPlansWait = false
			e.f.launcherList = append(e.f.launcherList, proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy})
			if tc.readonlyMode != "" {
				setSettings(t, e.s, func(v *Settings) { v.ReadonlyMode = tc.readonlyMode })
			}
			continued := map[string]any{
				"title": "Continue read-only inspection", "prompt": "Inspect the remaining paths without editing.",
				"machine": "box", "cwd": "/code/app", "launcher": tc.target,
				"continues": todo.ID, "continues_why": "Switch provider while retaining read-only scope",
				"user_requested": true, "role": "worker", "readonly": true,
			}
			if tc.explicitPermission {
				continued["permission"] = tc.permission
			}
			raw, err := json.Marshal(map[string]any{"tasks": []map[string]any{continued}})
			if err != nil {
				t.Fatal(err)
			}
			res, err := e.s.toolTaskPlan(context.Background(), "m1", raw)
			if tc.target == "agy" {
				assertReadonlyUnsupported(t, err)
				if starts := e.f.started(); len(starts) != 0 {
					t.Fatalf("read-only-refused agy continuation started %d agent(s)", len(starts))
				}
				return
			}
			if err != nil {
				t.Fatalf("toolTaskPlan: %v", err)
			}
			planID := planIDRe.FindString(res)
			if planID == "" {
				t.Fatalf("no plan id in response: %s", res)
			}
			waitFor(t, "read-only replacement linked", func() bool {
				return len(todoNow(e.s, todo.ID).Agents) == 2 && e.s.taskStarting.Load() == 0
			})
			plan, err := e.s.loadPlan(context.Background(), planID)
			if err != nil {
				t.Fatal(err)
			}
			if got := plan.Tasks[0]; !got.Readonly || got.Permission != tc.wantPermission || got.Error != "" || got.HandoffID == "" {
				t.Fatalf("continued task: readonly=%v permission=%q error=%q handoff=%q; want readonly permission %q with a handoff",
					got.Readonly, got.Permission, got.Error, got.HandoffID, tc.wantPermission)
			}
			e.f.mu.Lock()
			starts := append([]map[string]any(nil), e.f.starts...)
			e.f.mu.Unlock()
			if len(starts) != 1 || starts[0]["launcher"] != tc.target || starts[0]["permission_mode"] != tc.wantPermission {
				t.Fatalf("continued start = %v, want launcher=%q permission_mode=%q", starts, tc.target, tc.wantPermission)
			}
			sentPrompt, _ := starts[0]["prompt"].(string)
			roConstraint := prompts.RenderReadonlyTaskConstraint(answerLanguage(e.s.hello(context.Background()).Locale))
			if !strings.Contains(sentPrompt, roConstraint) {
				t.Fatalf("continued start missing read-only prompt constraint:\n%s", sentPrompt)
			}
		})
	}

	t.Run("writable_explicit_escalation_above_predecessor_is_refused", func(t *testing.T) {
		for _, tc := range []struct {
			name             string
			source           string
			sourceAgent      string
			sourcePermission string
			target           string
			readonlyMode     string
			permission       string
		}{
			{name: "plan_to_default_in_prompt_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", readonlyMode: readonlyPrompt, permission: "default"},
			{name: "plan_to_bypass_in_sandbox_mode", source: "codex", sourceAgent: "codex", sourcePermission: "plan", target: "agy", permission: "bypassPermissions"},
			{name: "default_to_bypass_in_prompt_mode", source: "claude", sourceAgent: "claude", sourcePermission: "default", target: "agy", readonlyMode: readonlyPrompt, permission: "bypassPermissions"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e, todo, _ := setupHandoffFixture(t, nil, tc.source, tc.sourceAgent, tc.sourcePermission, proto.Session{
					SessionID: "agent01", Status: proto.StatusIdle, State: proto.StateIdle,
				})
				e.s.mainPlansWait = false
				e.f.launcherList = append(e.f.launcherList, proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy})
				if tc.readonlyMode != "" {
					setSettings(t, e.s, func(v *Settings) { v.ReadonlyMode = tc.readonlyMode })
				}
				raw, err := json.Marshal(map[string]any{
					"tasks": []map[string]any{{
						"title": "Attempt permission escalation", "prompt": "Continue with broader permissions.",
						"machine": "box", "cwd": "/code/app", "launcher": tc.target,
						"continues": todo.ID, "continues_why": "Switch provider with explicit escalation",
						"user_requested": true, "role": "worker", "permission": tc.permission,
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := e.s.toolTaskPlan(context.Background(), "m1", raw); err == nil || !strings.Contains(err.Error(), "cannot raise permissions") {
					t.Fatalf("expected permission escalation refusal, got: %v", err)
				}
				e.f.mu.Lock()
				starts := len(e.f.starts)
				e.f.mu.Unlock()
				if starts != 0 {
					t.Fatalf("refused escalation started %d agent(s)", starts)
				}
			})
		}
	})
}
