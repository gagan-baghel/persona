//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTodoAfterReadinessWithLabsOff(t *testing.T) {
	st := &memStore{}
	s, _ := newTodoReadyService(t, st)
	setTodosV2Enabled(t, s, false)
	ctx := context.Background()

	root := createRequestAndPiece(t, s, "conv1", "Rollout", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "API contract", "[stage:contract_ready]\n[contract:api_contract]", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "Web client", "unlock_stage: contract_ready\nunlock_contracts: api_contract", root.ID, []string{pre.ID})

	// Even with open PR + contract_ready markers, the legacy view still waits for completion.
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].Stage = "review"
	s.todos.todos[pre.ID].PRURL = "https://github.com/example/repo/pull/10"
	s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{
		URL:   "https://github.com/example/repo/pull/10",
		State: "open",
	}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("todos_v2=false checkTodoAfterReady = (%v, %v), want (false, nil)", ready, err)
	}

	// Completing the prerequisite unlocks under legacy rules.
	now := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].DoneAt = &now
	s.todos.mu.Unlock()

	prereqs, ready, err := s.checkTodoAfterReady(ctx, dep)
	if err != nil || !ready || len(prereqs) != 1 || prereqs[0].Reason != "done" {
		t.Fatalf("todos_v2=false after done = (%+v, %v, %v), want ready/done", prereqs, ready, err)
	}
}

func TestTodoAfterReadinessUsesObservedMerge(t *testing.T) {
	st := newMemBlockerQueueStore()
	s, f := newTodoReadyService(t, st)
	ctx := context.Background()
	setTodosV2Enabled(t, s, true)

	f.setSessions("server",
		proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
	)

	root := createRequestAndPiece(t, s, "conv1", "Feature", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "Backend PR", "", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "E2E verification", "", root.ID, []string{pre.ID})

	// While upstream is only in develop (linked agent, no PR), dep waits.
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].Stage = "develop"
	s.todos.todos[pre.ID].Agents = []TodoAgent{{MachineID: "server", SessionID: "s1"}}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("dep while upstream in develop = (%v, %v), want (false, nil)", ready, err)
	}

	// An unmerged closed PR must NOT satisfy pr_open.
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].PRURL = "https://github.com/example/repo/pull/11"
	s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{
		URL:   "https://github.com/example/repo/pull/11",
		State: "closed",
	}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("dep with closed unmerged PR = (%v, %v), want (false, nil)", ready, err)
	}

	// An open PR and the recorded stage are context. Completion comes from the forge observation.
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].Stage = "verify"
	s.todos.todos[pre.ID].PRStatus.State = "open"
	s.todos.mu.Unlock()
	if _, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("dep with open PR = (%v, %v), want waiting", ready, err)
	}
	if g, _, err := s.todoReadySignal(ctx, dep); err != nil || g.Kind != "" {
		t.Fatalf("open PR readiness wake = %+v, %v", g, err)
	}

	s.todos.mu.Lock()
	s.todos.todos[pre.ID].PRStatus.State = "merged"
	s.todos.mu.Unlock()
	s.evaluateTodoAfterDependents(ctx, pre.ID)
	prereqs, ready, err := s.checkTodoAfterReady(ctx, dep)
	if err != nil || !ready || len(prereqs) != 1 || prereqs[0].Reason != "pr_merged" {
		t.Fatalf("dep with merged PR = (%+v, %v, %v), want ready with PR evidence", prereqs, ready, err)
	}
	s.evaluateTodoAfterDependents(ctx, pre.ID)
	waitFor(t, "todo_ready wake on merge", func() bool { return len(sendsToConversation(f, "conv1")) == 1 })
}

func TestTodoAfterReadinessIgnoresNotesAndBriefDeclarations(t *testing.T) {
	s, _ := newTodoReadyService(t, &memStore{})
	ctx := t.Context()
	setTodosV2Enabled(t, s, true)

	const tags = "stage: merged\n[contracts: api_contract]"
	root := createRequestAndPiece(t, s, "conv1", "Schema release", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "Schema spec", tags, root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "Client", "unlock_stage: merged\nunlock_contracts: api_contract", root.ID, []string{pre.ID})
	dep.Brief = &TaskBrief{briefRecord: briefRecord{Goal: "[unlock_stage: plan]"}}
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].Brief = &TaskBrief{briefRecord: briefRecord{Goal: "[stage: merged] [contract: api_contract]"}}
	s.todos.mu.Unlock()

	for _, task := range []PlanTask{{}, {UnlockStage: "merged"}, {UnlockContracts: []string{"api_contract"}}} {
		got, err := s.taskTodoReadiness(ctx, dep, task)
		if err != nil || got.ready() {
			t.Fatalf("text alone unlocked prerequisite for %+v: %+v, %v", task, got, err)
		}
	}

	// Old text on the dependent cannot add a condition to its structured after edge.
	now := time.Now()
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].DoneAt = &now
	s.todos.mu.Unlock()
	for _, task := range []PlanTask{{}, {UnlockContracts: []string{"api_contract"}}} {
		if got, err := s.taskTodoReadiness(ctx, dep, task); err != nil || !got.ready() {
			t.Fatalf("completed prerequisite blocked for %+v: %+v, %v", task, got, err)
		}
	}
}

func TestTodoAfterReadinessHonorsRequiredAcceptance(t *testing.T) {
	st := &memStore{}
	s, _ := newTodoReadyService(t, st)
	ctx := context.Background()
	setTodosV2Enabled(t, s, true)

	// 1. Plain after without RequireAcceptedAfter: does NOT unlock on open PR or contract_ready.
	root := createRequestAndPiece(t, s, "conv1", "Plain batch", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "Step 1", "[contract:ready]", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "Step 2", "No unlock_stage rule here", root.ID, []string{pre.ID})

	s.todos.mu.Lock()
	s.todos.todos[pre.ID].PRURL = "https://github.com/example/repo/pull/20"
	s.todos.todos[pre.ID].PRStatus = &TodoPRStatus{
		URL:   "https://github.com/example/repo/pull/20",
		State: "open",
	}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("plain after with open PR = (%v, %v), want (false, nil)", ready, err)
	}

	// Merging the delivery PR unlocks plain after (preserving legacy pr_merged behavior).
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].PRStatus.State = "merged"
	s.todos.mu.Unlock()

	prereqs, ready, err := s.checkTodoAfterReady(ctx, dep)
	if err != nil || !ready || len(prereqs) != 1 || prereqs[0].Reason != "pr_merged" {
		t.Fatalf("plain after with merged PR = (%+v, %v, %v), want ready/pr_merged", prereqs, ready, err)
	}

	// 2. Plain after under RequireAcceptedAfter root: must wait for reviewAccepted.
	gatedRoot := createRequestAndPiece(t, s, "conv1", "Gated batch", "", "", nil)
	s.todos.mu.Lock()
	s.todos.todos[gatedRoot.ID].RequireAcceptedAfter = true
	s.todos.mu.Unlock()

	gPre := createRequestAndPiece(t, s, "conv1", "Gated Step 1", "", gatedRoot.ID, nil)
	gDep := createRequestAndPiece(t, s, "conv1", "Gated Step 2", "", gatedRoot.ID, []string{gPre.ID})

	now := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[gPre.ID].DoneAt = &now
	s.todos.todos[gPre.ID].DoneBy = db.DoneByAuto
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, gDep); err != nil || ready {
		t.Fatalf("gated plain after with DoneByAuto = (%v, %v), want (false, nil)", ready, err)
	}

	s.todos.mu.Lock()
	s.todos.todos[gPre.ID].DoneBy = db.DoneByReview
	s.todos.todos[gPre.ID].Supervision = &Supervision{
		State:   reviewAccepted,
		Reviews: []TaskReview{{Verdict: reviewAccepted, At: now}},
	}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, gDep); err != nil || !ready {
		t.Fatalf("gated plain after with reviewAccepted = (%v, %v), want (true, nil)", ready, err)
	}
}

func TestTodoAfterReadinessHandlesInvalidPrerequisitesAndStoreErrors(t *testing.T) {
	repoStore := &todoReadyRepoStore{memStore: &memStore{}}
	s, _ := newTodoReadyService(t, repoStore)
	ctx := context.Background()
	setTodosV2Enabled(t, s, true)

	root := createRequestAndPiece(t, s, "conv1", "Safety", "", "", nil)

	// 1. Cancelled upstream must NEVER unlock even with stage/contracts/PR/Done set.
	cancelledPre := createRequestAndPiece(t, s, "conv1", "Cancelled upstream", "[contract:ready]\n[stage:done]", root.ID, nil)
	depCancelled := createRequestAndPiece(t, s, "conv1", "Downstream of cancelled", "unlock_stage: contract_ready", root.ID, []string{cancelledPre.ID})
	now := time.Now().UTC()
	s.todos.mu.Lock()
	s.todos.todos[cancelledPre.ID].DoneAt = &now
	s.todos.todos[cancelledPre.ID].DoneBy = db.DoneByCancelled
	s.todos.todos[cancelledPre.ID].CancelledAt = &now
	s.todos.todos[cancelledPre.ID].PRURL = "https://github.com/example/repo/pull/30"
	s.todos.todos[cancelledPre.ID].PRStatus = &TodoPRStatus{URL: "https://github.com/example/repo/pull/30", State: "merged"}
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, depCancelled); err != nil || ready {
		t.Fatalf("cancelled upstream checkTodoAfterReady = (%v, %v), want (false, nil)", ready, err)
	}

	// 2. Failed-start upstream must NEVER unlock.
	failedPre := createRequestAndPiece(t, s, "conv1", "Failed start", "[contract:ready]", root.ID, nil)
	depFailed := createRequestAndPiece(t, s, "conv1", "Downstream of failed", "unlock_stage: contract_ready", root.ID, []string{failedPre.ID})
	s.todos.mu.Lock()
	s.todos.todos[failedPre.ID].DoneAt = &now
	s.todos.todos[failedPre.ID].StartError = "agent failed to launch"
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, depFailed); err != nil || ready {
		t.Fatalf("failed-start upstream checkTodoAfterReady = (%v, %v), want (false, nil)", ready, err)
	}

	// 3. Multi-hop dependency cycle (a -> b -> c -> a) must fail closed even if nodes claim contract_ready.
	cycA := createRequestAndPiece(t, s, "conv1", "Cycle A", "[contract:ready]\nunlock_stage: contract_ready", root.ID, nil)
	cycB := createRequestAndPiece(t, s, "conv1", "Cycle B", "[contract:ready]\nunlock_stage: contract_ready", root.ID, []string{cycA.ID})
	cycC := createRequestAndPiece(t, s, "conv1", "Cycle C", "[contract:ready]\nunlock_stage: contract_ready", root.ID, []string{cycB.ID})
	s.todos.mu.Lock()
	s.todos.todos[cycA.ID].After = []string{cycC.ID}
	cycA = copyTodoLocked(s.todos.todos[cycA.ID])
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, cycA); err != nil || ready {
		t.Fatalf("cyclic dependency checkTodoAfterReady = (%v, %v), want (false, nil)", ready, err)
	}

	// 4. Self-loop must fail closed.
	selfLoop := createRequestAndPiece(t, s, "conv1", "Self loop", "[contract:ready]\nunlock_stage: contract_ready", root.ID, nil)
	s.todos.mu.Lock()
	s.todos.todos[selfLoop.ID].After = []string{selfLoop.ID}
	selfLoop = copyTodoLocked(s.todos.todos[selfLoop.ID])
	s.todos.mu.Unlock()

	if _, ready, err := s.checkTodoAfterReady(ctx, selfLoop); err != nil || ready {
		t.Fatalf("self-loop checkTodoAfterReady = (%v, %v), want (false, nil)", ready, err)
	}

	// 5. Transient repository-store read error must propagate and fail closed.
	openPre := createRequestAndPiece(t, s, "conv1", "Open upstream", "[contract:ready]", root.ID, nil)
	depStoreErr := createRequestAndPiece(t, s, "conv1", "Downstream store err", "unlock_stage: contract_ready", root.ID, []string{openPre.ID})
	repoStore.setErr(errors.New("store_unavailable"))
	if _, ready, err := s.checkTodoAfterReady(ctx, depStoreErr); err == nil || ready {
		t.Fatalf("transient store error checkTodoAfterReady = (%v, %v), want (false, non-nil err)", ready, err)
	}
}

func TestTodoAfterReadinessLegacyPlanMetadata(t *testing.T) {
	st := newMemBlockerQueueStore()
	s, _ := newTodoReadyService(t, st)
	ctx := t.Context()
	root := createRequestAndPiece(t, s, "conv1", "Rollout", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "Upstream", "", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "Downstream", "", root.ID, []string{pre.ID})
	setTodosV2Enabled(t, s, true)
	task := PlanTask{Queue: &TaskQueue{Key: blockerWaitQueueKey}}
	if err := json.Unmarshal([]byte(`{"unlock_stage":"pr_open","unlock_contracts":["api_v1"]}`), &task); err != nil {
		t.Fatal(err)
	}
	if task.UnlockStage != "pr_open" || len(task.UnlockContracts) != 1 || task.UnlockContracts[0] != "api_v1" {
		t.Fatalf("legacy plan context = %+v", task)
	}

	const pr = "https://github.com/example/app/pull/41"
	s.setTaskStage(ctx, pre.ID, "review", pr)
	for _, enabled := range []bool{true, false, true} {
		setTodosV2Enabled(t, s, enabled)
		if got, err := s.taskTodoReadiness(ctx, dep, task); err != nil || got.ready() {
			t.Fatalf("Labs %v with stage alone: %+v, %v", enabled, got, err)
		}
		rows, err := st.ListTodoBlockersByTodo(ctx, dep.ID)
		if err != nil || len(rows) != 1 || rows[0].Kind != todoBlockerKindTodoDone || !rows[0].LegacyAfter {
			t.Fatalf("Labs %v lost legacy dependency: %+v, %v", enabled, rows, err)
		}
	}
	if err := s.applyPRStatus(ctx, todoNow(s, pre.ID), TodoPRStatus{URL: pr, State: "merged", CheckedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false, true} {
		setTodosV2Enabled(t, s, enabled)
		got, err := s.taskTodoReadiness(ctx, dep, task)
		if err != nil || !got.ready() || len(got.prerequisites) != 1 || got.prerequisites[0].Reason != "pr_merged" {
			t.Fatalf("Labs %v after observed merge: %+v, %v", enabled, got, err)
		}
	}
}
