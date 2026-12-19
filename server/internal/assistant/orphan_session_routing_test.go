package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// newOrphanPlanFleetMem backs fleetMem with an in-memory task_plans table so route
// tests that persist plans run cleanly under both core-only and full builds.
func newOrphanPlanFleetMem() *fleetOver {
	var pmu sync.Mutex
	plans := map[string]db.TaskPlanRow{}
	return &fleetOver{fleetMem: newFleetMem(), createTaskPlan: func(_ context.Context, p db.TaskPlanRow) error {
		pmu.Lock()
		defer pmu.Unlock()
		plans[p.ID] = p
		return nil
	}, taskPlan: func(_ context.Context, id string) (*db.TaskPlanRow, error) {
		pmu.Lock()
		defer pmu.Unlock()
		p, ok := plans[id]
		if !ok {
			return nil, db.ErrTaskPlanNotFound
		}
		return &p, nil
	}, taskPlans: func(_ context.Context, conversation string) ([]db.TaskPlanRow, error) {
		pmu.Lock()
		defer pmu.Unlock()
		var out []db.TaskPlanRow
		for _, p := range plans {
			if p.Conversation == conversation {
				out = append(out, p)
			}
		}
		return out, nil
	}, taskPlansByID: func(_ context.Context, ids []string) ([]db.TaskPlanRow, error) {
		pmu.Lock()
		defer pmu.Unlock()
		var out []db.TaskPlanRow
		for _, id := range ids {
			if p, ok := plans[id]; ok {
				out = append(out, p)
			}
		}
		return out, nil
	}, updateTaskPlan: func(_ context.Context, id, from, to string, tasks json.RawMessage, at time.Time) (bool, error) {
		pmu.Lock()
		defer pmu.Unlock()
		p, ok := plans[id]
		if !ok || p.State != from {
			return false, nil
		}
		p.State, p.Tasks, p.UpdatedAt = to, tasks, at
		plans[id] = p
		return true, nil
	}}
}

// cardpolicy covers the prefixes and owner cases; this checks the service wiring for a background Agent question.
func TestPermissionTurnInputServiceWiring(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	withTurn(t, e, proto.Item{Role: "user", Kind: proto.KindText, Text: "Review the task",
		ClientMsgID: "model-retry:sess:1:1", Source: &proto.MessageSource{Kind: proto.SourceSupervision}})
	ix := ownerTurnAsk("ix_hub", "standalone-hub", "toolu_hub", "Which option?")
	if in := e.s.permissionTurnInput(context.Background(), ix); in.err != nil || in.owner {
		t.Fatalf("permissionTurnInput = %+v, want background", in)
	}
	if e.s.ownerTurnQuestion(context.Background(), ix) {
		t.Fatal("a background supervision question belongs to the owner")
	}
}

// An unlinked orphan runtime session inside a Persona-allocated dedicated task
// workspace must never be stamped as cardOwnerTurnQuestion ("owner is in this
// turn"), even if its turn carries a client_msg_id. Its question card routes to
// the task's supervisor, who can answer it cleanly via interaction_answer.
func TestOrphanSessionInDedicatedTaskWorkspaceRoutesToSupervisorAndIsAnswerable(t *testing.T) {
	e := newRouteEnv(t, newOrphanPlanFleetMem(), true)
	withTurn(t, e, ownerInput())

	const wsCwd = "/worktrees/task-todo_orphan_route"
	now := time.Now().UTC()
	plan := &TaskPlan{
		ID:           "plan_orphan_route",
		Conversation: "lead1",
		State:        planStarted,
		CreatedAt:    now,
		Tasks: []PlanTask{{
			Title:     "dedicated worktree task",
			Machine:   "mac",
			Cwd:       wsCwd,
			Launcher:  "agy",
			TodoID:    "todo_orphan_route",
			Workspace: &TaskWorkspace{Mode: workspaceNew},
		}},
	}
	if err := e.s.savePlan(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	putTodo(e.s, Todo{
		ID:        "todo_orphan_route",
		Title:     "dedicated worktree task",
		Origin:    "lead1",
		PlanID:    plan.ID,
		CreatedAt: now,
		UpdatedAt: now,
		Supervision: &Supervision{
			Supervisor:       "lead1",
			SupervisorSource: "plan",
		},
	})

	const orphanSID = "agy-orphan-unlinked"
	list := append([]proto.Session{}, e.agents...)
	list = append(list, proto.Session{
		SessionID:        orphanSID,
		MachineID:        "mac",
		Title:            "Orphan Session",
		Cwd:              wsCwd,
		Launcher:         "agy",
		Agent:            "agy",
		SourceKind:       proto.SourceRuntime,
		StartedByPersona: false,
		Status:           proto.StatusDone,
		UpdatedAt:        now,
	})
	e.sessions("mac", list...)
	e.f.setSessions("mac", list...)

	q := ownerTurnAsk("ix_orphan_q", orphanSID, "toolu_orphan", "Which session should keep working in this worktree?")
	q.Cwd = wsCwd
	done := e.raise(q)

	notice := e.noticeWith("lead1", "interaction_id="+q.ID)
	if !strings.Contains(notice, "signal=ask") {
		t.Fatalf("orphan dedicated-workspace question was not routed to task supervisor:\n%s", notice)
	}
	if !e.lastShown(q.ID).Delegating {
		t.Fatal("orphan dedicated-workspace question was not held as delegating")
	}
	if n := e.pushesOf(q.ID); n != 0 {
		t.Fatalf("orphan dedicated-workspace question pushed %d times to owner, want 0", n)
	}
	if c := cardsToday(t, e.s)[cardOwnerTurnQuestion]; c.N != 0 {
		t.Fatalf("orphan dedicated-workspace question counted as owner_turn_question: %+v", c)
	}

	// Verify workCardTool triage cards on the same orphan session also bypass ownerTurnQuestion
	// and route to the task's supervisor rather than being stamped as owner-only.
	wq := ownerTurnAsk("work_orphan_q", orphanSID, "", "Which session should keep working in this worktree?")
	wq.ToolName = workCardTool
	wq.Cwd = wsCwd
	if e.s.ownerTurnQuestion(context.Background(), wq) {
		t.Fatal("workCardTool question on orphan dedicated-workspace session must not match ownerTurnQuestion")
	}
	if ladder, todoID, _, ok := e.s.askLadder(context.Background(), wq); !ok || todoID != "todo_orphan_route" || len(ladder) == 0 || ladder[0] != "lead1" {
		t.Fatalf("askLadder(workCardTool orphan) = (ladder=%v, todo=%q, ok=%v), want lead1 / todo_orphan_route", ladder, todoID, ok)
	}

	if _, err := runJSON(t, e.s, "lead1", "interaction_answer", map[string]any{
		"machine":        "mac",
		"session_id":     orphanSID,
		"interaction_id": q.ID,
		"answers":        map[string]string{q.Questions[0].Question: "Yes"},
		"reason":         "supervisor resolves duplicate orphan card",
	}); err != nil {
		t.Fatalf("supervisor interaction_answer on orphan card failed: %v", err)
	}
	if got := answerOf(t, done); got.AnsweredBy != proto.AnsweredByAssistant {
		t.Fatalf("resolution = %+v, want AnsweredByAssistant", got)
	}
}

// Once a dedicated-workspace to-do already has another active linked agent or
// has closed, unlinked orphan sessions left in that dedicated workspace are
// superseded: triage must not open new Needs-You cards for them, and workGuard
// must retire any persisted card as "task done" instead of resurrecting it.
func TestSupersededWorkspaceOrphanSuppressesTriageCardAndAllowsPostCloseControl(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{}
	s.taskRetry = time.Millisecond
	setSettings(t, s, func(v *Settings) {
		v.Main = "main-conv"
		v.Leaders = []string{"conv1"}
	})

	f.setFailStart(context.DeadlineExceeded)

	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "superseded orphan guard"})
	p, idx, err := s.currentPlanAssignment(context.Background(), todo)
	if err != nil {
		t.Fatal(err)
	}
	wsCwd := p.Tasks[idx].Cwd

	now := time.Now().UTC()
	primary := proto.Session{
		SessionID:        "claude-primary-1",
		MachineID:        "box",
		Cwd:              wsCwd,
		Launcher:         "claude",
		Agent:            "claude",
		StartedByPersona: true,
		Status:           proto.StatusWorking,
		UpdatedAt:        now,
	}
	orphan := proto.Session{
		SessionID:        "agy-orphan-superseded",
		MachineID:        "box",
		Cwd:              wsCwd,
		Launcher:         "agy",
		Agent:            "agy",
		SourceKind:       proto.SourceRuntime,
		StartedByPersona: false,
		Status:           proto.StatusDone,
		Capabilities:     &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true},
		UpdatedAt:        now,
	}
	unrelated := proto.Session{
		SessionID:        "agy-unrelated-ext",
		MachineID:        "box",
		Cwd:              "/code/other-repo",
		Launcher:         "agy",
		Agent:            "agy",
		SourceKind:       proto.SourceRuntime,
		StartedByPersona: false,
		Status:           proto.StatusDone,
		Capabilities:     &proto.SessionCapabilities{Read: true, Send: true, Interrupt: true},
		UpdatedAt:        now,
	}
	f.setSessions("box", primary, orphan, unrelated)

	// While the todo is still in failed_start with no active agent, the orphan is NOT superseded yet.
	if s.isSupersededWorkspaceOrphan(context.Background(), "box", orphan) {
		t.Fatal("failed-start todo with no linked agent should not mark sole orphan as superseded")
	}

	// Mark the todo as completed/closed with primary as its linked agent (mirrors Case 1 after PR merge).
	closedAt := now
	closedTodo, ok := s.todoNow(todo.ID)
	if !ok {
		t.Fatalf("todo %s missing from todoBook", todo.ID)
	}
	closedTodo.StartError = ""
	closedTodo.DoneAt = &closedAt
	closedTodo.DoneBy = "review"
	closedTodo.Agents = []TodoAgent{{MachineID: "box", SessionID: primary.SessionID, Cwd: wsCwd, Agent: "claude"}}
	putTodo(s, closedTodo)

	if !s.isSupersededWorkspaceOrphan(context.Background(), "box", orphan) {
		t.Fatal("expected unlinked orphan in closed dedicated task workspace to be marked superseded")
	}
	if s.isSupersededWorkspaceOrphan(context.Background(), "box", primary) {
		t.Fatal("linked primary agent must not be marked superseded orphan")
	}
	if s.isSupersededWorkspaceOrphan(context.Background(), "box", unrelated) {
		t.Fatal("external session outside dedicated task workspace must not be marked superseded orphan")
	}

	// workGuard must retire a persisted work card on the superseded orphan as "task done".
	v := s.newWorkView(context.Background())
	entry := db.SessionWork{
		MachineID:     "box",
		SessionID:     orphan.SessionID,
		TurnAt:        now,
		InteractionID: "work_stale_orphan",
		Work: proto.WorkState{
			Phase:         proto.WorkBlocked,
			On:            proto.WaitUser,
			Line:          "Waiting for session choice",
			InteractionID: "work_stale_orphan",
			TurnAt:        now,
			Questions: []proto.Question{{
				Question: "Which session should continue?",
				Header:   "Choose session",
				Options:  []proto.QuestionOption{{Label: "Keep primary"}, {Label: "Use this"}},
			}},
		},
	}
	if _, why := s.workGuard(v, entry, true); why != "task done" {
		t.Fatalf("workGuard(superseded orphan) why = %q, want %q", why, "task done")
	}
	if ix, keep := s.cardBack(v, entry, now.Add(time.Minute)); ix != nil || keep {
		t.Fatalf("cardBack(superseded orphan) = (%+v, keep=%v), want (nil, false)", ix, keep)
	}

	// Both the todo's supervisor (conv1) and the main conversation (main-conv) can still
	// control/clean up the orphan in the closed dedicated task workspace, while an external
	// runtime session outside dedicated workspaces remains strictly refused.
	am := Device{ID: "box", Name: "Box"}
	if err := s.externalSessionRefusal(context.Background(), "conv1", am, orphan); err != nil {
		t.Fatalf("supervisor refusal on closed dedicated-workspace orphan = %v, want nil", err)
	}
	if err := s.externalSessionRefusal(context.Background(), "main-conv", am, orphan); err != nil {
		t.Fatalf("main conversation refusal on closed dedicated-workspace orphan = %v, want nil", err)
	}
	if err := s.externalSessionRefusal(context.Background(), "main-conv", am, unrelated); err == nil {
		t.Fatal("main conversation must still be refused on external runtime session outside dedicated task workspace")
	}
}

// Switching launcher on manual retry rotates StartOpID so the new launcher does
// not collide with the failed start's op_id, while a late live session matching
// CreationID in a shared (non-dedicated) workspace is reconciled instead of
// spawning a duplicate concurrent session.
func TestManualRetryLauncherSwitchAndSharedWorkspaceCreationIDReconcile(t *testing.T) {
	shortenStartAdoptForTest(t)
	s, f, _ := failedStartReviewService(t, false)
	s.startAutoRetry = []time.Duration{}
	s.taskRetry = time.Millisecond

	var ops []string
	f.mu.Lock()
	f.failStart = context.DeadlineExceeded
	f.onStart = func(f *fakeHub, a map[string]any) {
		if op, _ := a["op_id"].(string); op != "" {
			ops = append(ops, op)
		}
	}
	f.mu.Unlock()

	todo := planDedicatedWorkspaceTask(t, s, map[string]any{"title": "rotate op id on launcher switch"})
	if len(ops) != 1 {
		t.Fatalf("initial start recorded %d op_id(s), want 1", len(ops))
	}
	firstOp := ops[0]

	// Switch launcher from agy -> claude on manual retry; must generate a fresh op_id.
	f.setFailStart(nil)
	if _, err := s.retryTaskWith(context.Background(), todo.ID, retryWith{launcher: "claude", by: "conv1"}); err != nil {
		t.Fatalf("retryTaskWith(claude): %v", err)
	}
	waitFor(t, "switched launcher retry to link session", func() bool {
		cur, ok := s.todoNow(todo.ID)
		return ok && cur.DoneAt == nil && len(cur.Agents) == 1
	})
	if len(ops) != 2 || ops[1] == "" || ops[1] == firstOp {
		t.Fatalf("op_ids = %v, want a distinct fresh op_id after launcher switch from %q", ops, firstOp)
	}

	// Shared (non-dedicated) workspace: a late unlinked session carrying CreationID == cur.ID
	// must be adopted on same-launcher retry instead of launching a second session.
	now := time.Now().UTC()
	doneAt := now
	sharedPlan := &TaskPlan{
		ID:           "plan_shared_reconcile",
		Conversation: "conv1",
		State:        planStarted,
		CreatedAt:    now,
		Tasks: []PlanTask{{
			Title:    "shared workspace task",
			Machine:  "box",
			Cwd:      "/code/shared-repo",
			Launcher: "agy",
			TodoID:   "todo_shared_reconcile",
			Error:    "context deadline exceeded",
		}},
	}
	if err := s.savePlan(context.Background(), sharedPlan); err != nil {
		t.Fatal(err)
	}
	putTodo(s, Todo{
		ID:         "todo_shared_reconcile",
		Title:      "shared workspace task",
		Origin:     "conv1",
		PlanID:     sharedPlan.ID,
		StartError: "context deadline exceeded",
		DoneAt:     &doneAt,
		CreatedAt:  now,
		UpdatedAt:  now,
	})

	lateShared := proto.Session{
		SessionID:  "agy-shared-late",
		MachineID:  "box",
		Cwd:        "/code/shared-repo",
		Launcher:   "agy",
		Agent:      "agy",
		SourceKind: proto.SourceRuntime,
		Status:     proto.StatusWorking,
		UpdatedAt:  now,
	}
	lateShared.SetCreationID("todo_shared_reconcile")
	f.setSessions("box", lateShared)

	beforeStarts := startCount(f)
	if _, err := s.retryTask(context.Background(), "todo_shared_reconcile"); err != nil {
		t.Fatalf("retryTask(shared): %v", err)
	}
	waitFor(t, "shared workspace late session adopted by creation_id", func() bool {
		cur, ok := s.todoNow("todo_shared_reconcile")
		return ok && cur.DoneAt == nil && len(cur.Agents) == 1 && cur.Agents[0].SessionID == "agy-shared-late"
	})
	if afterStarts := startCount(f); afterStarts != beforeStarts {
		t.Fatalf("shared workspace manual retry dispatched %d extra session.start call(s); want 0", afterStarts-beforeStarts)
	}
}

func TestManualRetryLauncherSwitchFailsClosedWhenPriorStartIsUnresolved(t *testing.T) {
	s, f, _ := failedStartReviewService(t, false)
	now := time.Now().UTC()
	const todoID = "todo_unresolved_shared_start"
	pl := newPlacement("box", "enforce")
	pl.TaskID = todoID
	pl.markPending("box")
	plan := &TaskPlan{
		ID:           "plan_unresolved_shared_start",
		Conversation: "conv1",
		State:        planStarted,
		CreatedAt:    now,
		Tasks: []PlanTask{{
			Title:     "shared workspace task with unresolved start",
			Machine:   "box",
			Cwd:       "/code/shared-repo",
			Launcher:  "agy",
			TodoID:    todoID,
			StartOpID: "op-unresolved",
			Error:     context.DeadlineExceeded.Error(),
			Placement: pl,
		}},
	}
	if err := s.savePlan(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	putTodo(s, Todo{
		ID:         todoID,
		Title:      plan.Tasks[0].Title,
		Origin:     "conv1",
		PlanID:     plan.ID,
		StartError: context.DeadlineExceeded.Error(),
		DoneAt:     &now,
		CreatedAt:  now,
		UpdatedAt:  now,
	})
	f.mu.Lock()
	if f.nodes == nil {
		f.nodes = map[string]nodeAnswer{}
	}
	f.nodes[proto.MethodStartStatus] = func(machine string, raw json.RawMessage) (any, error) {
		return nil, context.DeadlineExceeded
	}
	f.sessions["box"] = nil
	f.failStart = nil
	f.mu.Unlock()

	beforeStarts := startCount(f)
	_, err := s.retryTaskWith(context.Background(), todoID, retryWith{launcher: "claude", by: "conv1"})
	if err == nil || !strings.Contains(err.Error(), "could not confirm") {
		t.Fatalf("retryTaskWith error = %v, want unresolved-prior-start refusal", err)
	}
	if afterStarts := startCount(f); afterStarts != beforeStarts {
		t.Fatalf("manual retry dispatched %d extra session.start call(s) with an unresolved prior start", afterStarts-beforeStarts)
	}
	todo, ok := s.todoNow(todoID)
	if !ok {
		t.Fatal("unresolved retry todo disappeared")
	}
	current, index, err := s.currentPlanAssignment(context.Background(), todo)
	if err != nil {
		t.Fatal(err)
	}
	if current.Tasks[index].StartOpID != "op-unresolved" {
		t.Fatalf("StartOpID = %q, want the unresolved operation retained", current.Tasks[0].StartOpID)
	}
}
