//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

func TestMemoryWorkspaceReplacesCrossMachineHeadAfterRelease(t *testing.T) {
	ctx := t.Context()
	store := newContainerWorkspaceMemStore()
	const todo, manager = "todo_example", "assistant"
	const oldOp, newOp, use = "operation_old", "operation_new", "launch_old"
	if err := store.CreateTodo(ctx, db.TodoRow{ID: todo, Title: "Example"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := repository.Snapshot(manager, todo, 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := workspacenaming.Source{Manager: manager, TodoID: todo, Title: "Example", PlannedAt: time.Now().UTC(), Timezone: "UTC",
		Rules: workspacenaming.Defaults(), Layout: repository.LayoutContainer, Repositories: snapshot}
	savePlan := func(op, machine string) *workspacenaming.Plan {
		source.MachineID = machine
		preview := workspacenaming.Resolve(source, workspacenaming.NodeContext{Home: "/home/example"})
		if preview.Plan == nil {
			t.Fatal(preview)
		}
		plan, err := store.SaveWorkspaceNamingPlan(ctx, todo, op, 0, *preview.Plan)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	oldPlan := savePlan(oldOp, "first-computer")
	newPlan := savePlan(newOp, "second-computer")
	if oldPlan.RootPath != newPlan.RootPath {
		t.Fatalf("old and new paths differ: %q and %q", oldPlan.RootPath, newPlan.RootPath)
	}
	old, err := store.BeginTaskWorkspace(ctx, todo, oldOp, manager)
	if err != nil {
		t.Fatal(err)
	}
	ready := *old
	ready.State = "ready"
	old, err = store.SaveTaskWorkspaceResult(ctx, todo, oldOp, old.Revision, ready)
	if err != nil {
		t.Fatal(err)
	}
	held, err := store.MutateTaskWorkspace(ctx, todo, oldOp, old.Revision, "acquire", use)
	if err != nil {
		t.Fatal(err)
	}
	var problem *taskworkspace.Problem
	if _, err := store.BeginTaskWorkspace(ctx, todo, newOp, manager, held); !errors.As(err, &problem) || problem.Code != "operation_conflict" {
		t.Fatalf("replacing an in-use head returned %v", err)
	}
	released, err := store.MutateTaskWorkspace(ctx, todo, oldOp, held.Revision, "release", use)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.BeginTaskWorkspace(ctx, todo, newOp, manager, old); !errors.As(err, &problem) || problem.Code != "operation_conflict" {
		t.Fatalf("replacing with a stale revision returned %v", err)
	}
	next, err := store.BeginTaskWorkspace(ctx, todo, newOp, manager, released)
	if err != nil || next == nil || next.WorkspaceID == old.WorkspaceID || next.Plan.Digest != newPlan.Digest || next.PreviousOperationID != "" {
		t.Fatalf("replacement did not get an independent workspace: %+v, %v", next, err)
	}
	head, err := store.TaskWorkspace(ctx, todo, "")
	if err != nil || head == nil || head.OperationID != newOp {
		t.Fatalf("head = %+v, %v; want %q", head, err, newOp)
	}
	retired, err := store.TaskWorkspace(ctx, todo, oldOp)
	if err != nil || retired == nil || retired.State != "cancelled" || retired.Revision != released.Revision+1 ||
		retired.WorkspaceID != old.WorkspaceID || retired.Plan.Digest != oldPlan.Digest || retired.Cleanup != nil {
		t.Fatalf("retired workspace lost its receipt: %+v, %v", retired, err)
	}
}

func newContainerTestHarness(t *testing.T) *containerTestHarness {
	t.Helper()
	return newWorkspaceTestHarness(t, newContainerWorkspaceMemStore())
}

func TestTaskPlanContainerMultiRepoPrepareLaunchAndRetry(t *testing.T) {
	h := newContainerTestHarness(t)
	ctx := context.Background()

	args := `{"tasks":[{"title":"Cross-repo auth","prompt":"Update auth across web and api","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"Needs both repos","done_when":["Both repos pass tests"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_api"],"host":"herdr"}}}]}`
	out, err := h.s.toolTaskPlan(ctx, "container-chat", json.RawMessage(args))
	if err != nil {
		t.Fatalf("task_plan: %v", err)
	}
	if !strings.Contains(out, "waiting") && !strings.Contains(out, "card") {
		t.Fatalf("unexpected task_plan reply: %s", out)
	}
	// Plan creation must be metadata-only: previewed paths, zero disk prepare, zero launch.
	if h.resolveCalls != 1 || h.prepareCalls != 0 || h.startCalls != 0 {
		t.Fatalf("plan preview mutated backend state: resolve=%d prepare=%d start=%d", h.resolveCalls, h.prepareCalls, h.startCalls)
	}
	p := readonlyFeedPlan(t, h.s, "container-chat")
	task := p.Tasks[0]
	if task.MachinePolicy != machineFixed || task.Workspace == nil || task.Workspace.Mode != workspaceContainer {
		t.Fatalf("unexpected task policy: %+v", task)
	}
	wantRoot := "/home/example/workspace/task-" + task.ReservedTodoID
	if task.Cwd != wantRoot || task.WorkspaceResolved == nil || task.WorkspaceResolved.Path != wantRoot || len(task.WorkspaceResolved.Repositories) != 2 {
		t.Fatalf("bad preview resolved workspace: cwd=%q resolved=%+v", task.Cwd, task.WorkspaceResolved)
	}

	// Start the plan: binds repos atomically, saves container naming plan, prepares and launches.
	started, err := h.s.startPlan(ctx, p.ID, nil, false)
	if err != nil {
		t.Fatalf("startPlan: %v", err)
	}
	waitFor(t, "container agent link", func() bool {
		todo, ok := h.s.todoNow(task.ReservedTodoID)
		return ok && len(todo.Agents) == 1
	})

	saved, err := h.s.loadPlan(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	stTask := saved.Tasks[0]
	if stTask.Error != "" || stTask.TodoID != task.ReservedTodoID {
		t.Fatalf("container launch failed: task=%+v", stTask)
	}
	if h.prepareCalls != 1 || h.startCalls != 1 {
		t.Fatalf("expected 1 prepare and 1 start, got prepare=%d start=%d", h.prepareCalls, h.startCalls)
	}
	if h.lastPrepare.Plan.Source.Layout != repository.LayoutContainer || len(h.lastPrepare.Plan.Repositories) != 2 {
		t.Fatalf("prepare did not use container layout with 2 repos: %+v", h.lastPrepare.Plan)
	}
	if h.lastStart.cwd != wantRoot || h.lastStart.host != "herdr" {
		t.Fatalf("wrong start target: cwd=%q host=%q wantRoot=%q", h.lastStart.cwd, h.lastStart.host, wantRoot)
	}
	if !strings.Contains(h.lastStart.prompt, wantRoot+"/web") || !strings.Contains(h.lastStart.prompt, wantRoot+"/api") || !strings.Contains(h.lastStart.prompt, "resolved_commit") {
		t.Fatalf("start prompt missing container repo details: %s", h.lastStart.prompt)
	}
	if stTask.WorkspaceResolved.BackendWorkspaceID == "" || stTask.WorkspaceResolved.OperationID == "" || len(stTask.WorkspaceResolved.Repositories) != 2 {
		t.Fatalf("resolved metadata incomplete: %+v", stTask.WorkspaceResolved)
	}
	for _, repo := range stTask.WorkspaceResolved.Repositories {
		if repo.ResolvedCommit == "" || repo.AbsolutePath == "" {
			t.Fatalf("missing resolved commit/path on %+v", repo)
		}
	}
	// Verify todo repository bindings were persisted in the existing store.
	repoSet, err := h.st.TodoRepositories(ctx, stTask.TodoID)
	if err != nil || len(repoSet.Repositories) != 2 {
		t.Fatalf("todo repositories not persisted: %+v err=%v", repoSet, err)
	}
	// Verify agent is linked to the todo.
	todo, ok := h.s.todoNow(stTask.TodoID)
	if !ok || len(todo.Agents) != 1 || todo.Agents[0].Cwd != wantRoot {
		t.Fatalf("todo agent not linked at container root: ok=%v todo=%+v", ok, todo)
	}

	// Verify retry after a failed start reuses the exact same operation_id and ready workspace without re-preparing.
	h.mu.Lock()
	h.failNext = errors.New("temporary engine failure")
	h.mu.Unlock()
	args2 := `{"tasks":[{"title":"Retry container","prompt":"Verify retry reuses ready container","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"Retry test","done_when":["Passes"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_api"]}}}]}`
	if _, err := h.s.toolTaskPlan(ctx, "retry-chat", json.RawMessage(args2)); err != nil {
		t.Fatalf("task_plan retry: %v", err)
	}
	p2 := readonlyFeedPlan(t, h.s, "retry-chat")
	if _, err := h.s.startPlan(ctx, p2.ID, nil, false); err != nil {
		t.Fatalf("startPlan retry: %v", err)
	}
	waitFor(t, "container start failure recorded", func() bool {
		fp, err := h.s.loadPlan(ctx, p2.ID)
		return err == nil && len(fp.Tasks) == 1 && fp.Tasks[0].Error != ""
	})
	failedPlan, _ := h.s.loadPlan(ctx, p2.ID)
	if failedPlan.Tasks[0].WorkspaceError == nil || failedPlan.Tasks[0].WorkspaceResolved.OperationID == "" {
		t.Fatalf("expected recorded start failure with workspace_error: %+v", failedPlan.Tasks[0])
	}
	firstOp := failedPlan.Tasks[0].WorkspaceResolved.OperationID
	h.mu.Lock()
	prepBeforeRetry := h.prepareCalls
	h.mu.Unlock()
	if _, err := h.s.retryTask(ctx, failedPlan.Tasks[0].TodoID); err != nil {
		t.Fatalf("retryTask: %v", err)
	}
	waitFor(t, "container retry agent link", func() bool {
		todo, ok := h.s.todoNow(failedPlan.Tasks[0].TodoID)
		return ok && len(todo.Agents) == 1
	})
	retriedPlan, _ := h.s.loadPlan(ctx, p2.ID)
	if retriedPlan.Tasks[0].Error != "" || retriedPlan.Tasks[0].WorkspaceResolved.OperationID != firstOp {
		t.Fatalf("retry did not succeed on same op: %+v", retriedPlan.Tasks[0])
	}
	h.mu.Lock()
	prepAfterRetry := h.prepareCalls
	h.mu.Unlock()
	if prepAfterRetry != prepBeforeRetry {
		t.Fatalf("retry re-prepared an already-ready container workspace: before=%d after=%d", prepBeforeRetry, prepAfterRetry)
	}
	_ = started
}

func TestTaskPlanContainerExistingPreparedAndExistingTodoMerge(t *testing.T) {
	t.Run("reuse existing prepared container workspace by operation_id", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		todo, err := h.s.createTaskTodoWithRepositories(ctx, "todo_prepared1", "Prepared work", "notes", "chat-a", "", "", "", []string{"repo_web", "repo_api"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.s.managedWorkspace().EnsurePlan(ctx, todo.ID, namingRequest{
			OperationID:     "op_prepared_container",
			MachineID:       "box",
			Layout:          repository.LayoutContainer,
			SelectedRepoIDs: []string{"repo_web", "repo_api"},
		}.intent()); err != nil {
			t.Fatal(err)
		}
		rec, err := h.s.managedWorkspace().Prepare(ctx, todo.ID, "op_prepared_container")
		if err != nil || rec.State != "ready" {
			t.Fatalf("pre-prepare failed: rec=%+v err=%v", rec, err)
		}
		prepCount := h.prepareCalls

		args := fmt.Sprintf(`{"tasks":[{"todo_id":%q,"title":"Launch prepared","prompt":"Use prepared container","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"Reuse container","done_when":["Done"],"workspace":{"container":{"operation_id":"op_prepared_container","host":"orca"}}}]}`, todo.ID)
		if _, err := h.s.toolTaskPlan(ctx, "chat-a", json.RawMessage(args)); err != nil {
			t.Fatalf("task_plan: %v", err)
		}
		p := readonlyFeedPlan(t, h.s, "chat-a")
		if _, err := h.s.startPlan(ctx, p.ID, nil, false); err != nil {
			t.Fatalf("startPlan: %v", err)
		}
		waitFor(t, "prepared container agent link", func() bool {
			cur, ok := h.s.todoNow(todo.ID)
			return ok && len(cur.Agents) == 1
		})

		h.mu.Lock()
		gotPrep, gotStart, gotLast := h.prepareCalls, h.startCalls, h.lastStart
		h.mu.Unlock()
		if gotPrep != prepCount {
			t.Fatalf("re-prepared an already-ready container: before=%d after=%d", prepCount, gotPrep)
		}
		if gotStart != 1 || gotLast.host != "orca" || gotLast.workspace.OperationID != "op_prepared_container" {
			t.Fatalf("wrong start for prepared container: calls=%d start=%+v", gotStart, gotLast)
		}
	})

	t.Run("merge catalog repo into existing todo preserving alias and links", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		todo, err := h.s.createTodo(ctx, "Existing feature", "notes", "chat-b", "")
		if err != nil {
			t.Fatal(err)
		}
		zero, one := int64(0), int64(1)
		if _, err := h.s.setTodoRepositories(ctx, todo.ID, repository.SetInput{
			ExpectedRevision:        &zero,
			ExpectedCatalogRevision: &one,
			Repositories: []repository.TaskInput{{
				RepoID:         "repo_web",
				DirectoryAlias: "frontend",
				RequestedRef:   repository.RequestedRef{Kind: "branch", Value: "main"},
				Links:          []repository.LinkInput{{URL: "https://github.com/example/web/issues/42", Title: "Issue 42"}},
			}},
		}); err != nil {
			t.Fatal(err)
		}

		args := fmt.Sprintf(`{"tasks":[{"todo_id":%q,"title":"Existing feature","prompt":"Edit web and api together","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"Cross-repo","done_when":["Done"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_api"]}}}]}`, todo.ID)
		if _, err := h.s.toolTaskPlan(ctx, "chat-b", json.RawMessage(args)); err != nil {
			t.Fatalf("task_plan: %v", err)
		}
		p := readonlyFeedPlan(t, h.s, "chat-b")
		// Preview must keep custom alias "frontend" for repo_web and default "api" for repo_api, without writing DB yet.
		setBeforeStart, _ := h.st.TodoRepositories(ctx, todo.ID)
		if len(setBeforeStart.Repositories) != 1 {
			t.Fatalf("preview mutated todo repositories: %+v", setBeforeStart)
		}
		var relPaths []string
		for _, repo := range p.Tasks[0].WorkspaceResolved.Repositories {
			relPaths = append(relPaths, repo.RelativePath)
		}
		slices.Sort(relPaths)
		if !slices.Equal(relPaths, []string{"api", "frontend"}) {
			t.Fatalf("preview relative paths = %v, want [api frontend]", relPaths)
		}

		if _, err := h.s.startPlan(ctx, p.ID, nil, false); err != nil {
			t.Fatalf("startPlan: %v", err)
		}
		waitFor(t, "merged container agent link", func() bool {
			cur, ok := h.s.todoNow(todo.ID)
			return ok && len(cur.Agents) == 1
		})

		saved, _ := h.s.loadPlan(ctx, p.ID)
		h.mu.Lock()
		starts := h.startCalls
		h.mu.Unlock()
		if saved.Tasks[0].Error != "" || starts != 1 {
			t.Fatalf("merged container launch failed: task=%+v starts=%d", saved.Tasks[0], starts)
		}
		setAfterStart, _ := h.st.TodoRepositories(ctx, todo.ID)
		if len(setAfterStart.Repositories) != 2 {
			t.Fatalf("expected 2 merged repositories, got %+v", setAfterStart)
		}
		var webRow *repository.TaskRepository
		for i := range setAfterStart.Repositories {
			if setAfterStart.Repositories[i].RepoID == "repo_web" {
				webRow = &setAfterStart.Repositories[i]
			}
		}
		if webRow == nil || webRow.DirectoryAlias != "frontend" || len(webRow.Links) != 1 || webRow.Links[0].Number != "42" {
			t.Fatalf("existing repo alias or links were lost during merge: %+v", webRow)
		}
	})
}

func TestTaskPlanContainerValidationAndErrors(t *testing.T) {
	t.Run("unknown repo id rejected", func(t *testing.T) {
		h := newContainerTestHarness(t)
		args := `{"tasks":[{"title":"Bad repo","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_missing"]}}}]}`
		_, err := h.s.toolTaskPlan(context.Background(), "chat-err", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "not_found") {
			t.Fatalf("expected not_found error, got %v", err)
		}
		if h.prepareCalls != 0 || h.startCalls != 0 {
			t.Fatalf("unexpected side effects: prepare=%d start=%d", h.prepareCalls, h.startCalls)
		}
	})

	t.Run("duplicate directory alias collision rejected", func(t *testing.T) {
		h := newContainerTestHarness(t)
		args := `{"tasks":[{"title":"Dup alias","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"selected_repo_ids":["repo_dup_a","repo_dup_b"]}}}]}`
		_, err := h.s.toolTaskPlan(context.Background(), "chat-err", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "alias_duplicate") {
			t.Fatalf("expected alias_duplicate error, got %v", err)
		}
	})

	t.Run("operation_id only without todo_id rejected", func(t *testing.T) {
		h := newContainerTestHarness(t)
		args := `{"tasks":[{"title":"Missing todo","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"operation_id":"op_existing"}}}]}`
		_, err := h.s.toolTaskPlan(context.Background(), "chat-err", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "todo_id") {
			t.Fatalf("expected todo_id error, got %v", err)
		}
	})

	t.Run("non-container root layout plan rejected by workspace.container", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		todo, err := h.s.createTaskTodoWithRepositories(ctx, "todo_root1", "Root work", "notes", "chat-root", "", "", "", []string{"repo_web"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.s.managedWorkspace().EnsurePlan(ctx, todo.ID, namingRequest{
			OperationID:     "op_root_only",
			MachineID:       "box",
			Layout:          repository.LayoutRoot,
			SelectedRepoIDs: []string{"repo_web"},
		}.intent()); err != nil {
			t.Fatal(err)
		}
		args := fmt.Sprintf(`{"tasks":[{"todo_id":%q,"title":"Wrong layout","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"operation_id":"op_root_only"}}}]}`, todo.ID)
		_, err = h.s.toolTaskPlan(ctx, "chat-root", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "container layout") {
			t.Fatalf("expected container layout error, got %v", err)
		}
	})

	t.Run("operation_id owned by another todo conflicts", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		other, err := h.s.createTaskTodoWithRepositories(ctx, "todo_other", "Other", "notes", "chat-other", "", "", "", []string{"repo_web"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.s.managedWorkspace().EnsurePlan(ctx, other.ID, namingRequest{
			OperationID:     "op_taken",
			MachineID:       "box",
			Layout:          repository.LayoutContainer,
			SelectedRepoIDs: []string{"repo_web"},
		}.intent()); err != nil {
			t.Fatal(err)
		}
		args := `{"tasks":[{"title":"Conflict","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"selected_repo_ids":["repo_web"],"operation_id":"op_taken"}}}]}`
		_, err = h.s.toolTaskPlan(ctx, "chat-err", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "conflict") {
			t.Fatalf("expected conflict error, got %v", err)
		}
	})

	t.Run("machine mismatch on saved container plan rejected", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		h.f.sessions["other-box"] = nil
		h.f.devices = append(h.f.devices, Device{ID: "other-box", Name: "other-box", Home: "/home/other", Reachable: true, ClaudeVersion: "2.1.0"})
		todo, err := h.s.createTaskTodoWithRepositories(ctx, "todo_mach", "Mach", "notes", "chat-mach", "", "", "", []string{"repo_web"})
		if err != nil {
			t.Fatal(err)
		}
		if err := h.s.managedWorkspace().EnsurePlan(ctx, todo.ID, namingRequest{
			OperationID:     "op_on_box",
			MachineID:       "box",
			Layout:          repository.LayoutContainer,
			SelectedRepoIDs: []string{"repo_web"},
		}.intent()); err != nil {
			t.Fatal(err)
		}
		args := fmt.Sprintf(`{"tasks":[{"todo_id":%q,"title":"Wrong machine","prompt":"Do work","role":"worker","machine":"other-box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"operation_id":"op_on_box"}}}]}`, todo.ID)
		_, err = h.s.toolTaskPlan(ctx, "chat-mach", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "identity_mismatch") {
			t.Fatalf("expected identity_mismatch error, got %v", err)
		}
	})

	t.Run("unavailable machine rejected cleanly", func(t *testing.T) {
		h := newContainerTestHarness(t)
		h.f.nodes["workspace.naming.resolve"] = func(string, json.RawMessage) (any, error) {
			return nil, errors.New("machine offline")
		}
		args := `{"tasks":[{"title":"Offline box","prompt":"Do work","role":"worker","machine":"box","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_api"]}}}]}`
		_, err := h.s.toolTaskPlan(context.Background(), "chat-err", json.RawMessage(args))
		if err == nil || !strings.Contains(err.Error(), "node_unavailable") {
			t.Fatalf("expected node_unavailable error, got %v", err)
		}
	})

	t.Run("unsupported node fails admission without saving naming plan", func(t *testing.T) {
		h := newContainerTestHarness(t)
		ctx := context.Background()
		h.f.nodes["task.workspace.capabilities"] = func(string, json.RawMessage) (any, error) {
			return map[string]any{"capability": taskworkspace.Capability, "start": false}, nil
		}
		args := `{"tasks":[{"title":"Old node","prompt":"Do work","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"test","done_when":["done"],"workspace":{"container":{"selected_repo_ids":["repo_web","repo_api"],"operation_id":"op_old_node"}}}]}`
		if _, err := h.s.toolTaskPlan(ctx, "chat-old", json.RawMessage(args)); err != nil {
			t.Fatalf("task_plan: %v", err)
		}
		p := readonlyFeedPlan(t, h.s, "chat-old")
		if _, err := h.s.startPlan(ctx, p.ID, nil, false); err != nil {
			t.Fatalf("startPlan: %v", err)
		}
		waitFor(t, "unsupported workspace error", func() bool {
			sv, err := h.s.loadPlan(ctx, p.ID)
			return err == nil && len(sv.Tasks) == 1 && sv.Tasks[0].Error != ""
		})
		saved, _ := h.s.loadPlan(ctx, p.ID)
		if saved.Tasks[0].WorkspaceError == nil || saved.Tasks[0].WorkspaceError.Code != "unsupported" {
			t.Fatalf("expected unsupported workspace_error, got %+v", saved.Tasks[0])
		}
		h.mu.Lock()
		prep, starts := h.prepareCalls, h.startCalls
		h.mu.Unlock()
		if prep != 0 || starts != 0 {
			t.Fatalf("unsupported node prepared or started: prepare=%d start=%d", prep, starts)
		}
		if plan, _ := h.st.WorkspaceNamingPlan(ctx, saved.Tasks[0].TodoID, "op_old_node"); plan != nil {
			t.Fatalf("unsupported node left orphaned naming plan: %+v", plan)
		}
	})
}

func TestTaskPlanContainerLegacyModesUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name      string
		workspace string
		wantMode  string
	}{
		{"default omitted", "", workspaceExisting},
		{"explicit new", `"new"`, workspaceNew},
		{"explicit existing", `{"existing":"/code/app"}`, workspaceExisting},
		{"explicit none", `"none"`, workspaceNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, f := workspaceTaskService(t)
				backendCalls := 0
				f.nodes["workspace.naming.resolve"] = func(string, json.RawMessage) (any, error) {
					backendCalls++
					return nil, errors.New("legacy mode must not call workspace.naming.resolve")
				}
				f.nodes["task.workspace.prepare"] = func(string, json.RawMessage) (any, error) {
					backendCalls++
					return nil, errors.New("legacy mode must not call task.workspace.prepare")
				}
				p := workspacePlan(t, s, tc.workspace)
				if p.Tasks[0].Workspace.Mode != tc.wantMode {
					t.Fatalf("mode = %q, want %q", p.Tasks[0].Workspace.Mode, tc.wantMode)
				}
				if _, err := s.startPlan(context.Background(), p.ID, nil, false); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if backendCalls != 0 || len(f.starts) != 1 {
					t.Fatalf("legacy path changed: backendCalls=%d starts=%d", backendCalls, len(f.starts))
				}
			})
		})
	}
}

func TestTaskPlanContainerWorkspaceRealPostgres(t *testing.T) {
	database := managerDB(t)

	f := newFakeHub()
	f.sessions["box"] = nil
	f.devices = []Device{{ID: "box", Name: "box", Home: "/home/example", Reachable: true, ClaudeVersion: "2.1.0"}}
	var physical *taskworkspace.Record
	f.nodes = map[string]nodeAnswer{
		"worktree.status": func(string, json.RawMessage) (any, error) {
			return proto.WorktreeStatus{}, nil
		},
		"workspace.naming.resolve": func(_ string, raw json.RawMessage) (any, error) {
			var src workspacenaming.Source
			_ = json.Unmarshal(raw, &src)
			return workspacenaming.Resolve(src, workspacenaming.NodeContext{Home: "/home/example"}), nil
		},
		"task.workspace.capabilities": func(string, json.RawMessage) (any, error) {
			return map[string]any{"capability": taskworkspace.Capability, "start": true}, nil
		},
		"task.workspace.prepare": func(_ string, raw json.RawMessage) (any, error) {
			var req taskworkspace.Request
			_ = json.Unmarshal(raw, &req)
			r := taskworkspace.Record{
				SchemaVersion: 1, WorkspaceID: req.WorkspaceID, OperationID: req.OperationID,
				NodeOperationID: req.OperationID, Plan: req.Plan, InputDigest: taskworkspace.InputKey(req.Plan),
				State: "ready", Uses: []string{},
			}
			for i, p := range req.Plan.Repositories {
				r.Repositories = append(r.Repositories, taskworkspace.Instance{
					RepoID: p.RepoID, Input: req.Plan.Source.Repositories.Repositories[i],
					RelativePath: p.RelativePath, Path: p.AbsolutePath, CommonDir: "/home/example/owned/" + p.RepoID + ".git",
					TaskBranch: p.TaskBranch, ResolvedRef: "refs/heads/main", ResolvedCommit: strings.Repeat("b", 40), State: "ready",
				})
			}
			physical = &r
			return r, nil
		},
		"task.workspace.acquire": func(string, json.RawMessage) (any, error) { return *physical, nil },
		"task.workspace.release": func(string, json.RawMessage) (any, error) { return *physical, nil },
		devicewire.MethodStartBackendSession: func(machine string, raw json.RawMessage) (any, error) {
			var in struct {
				Cwd       string                `json:"cwd"`
				Workspace taskworkspace.Request `json:"backend_workspace"`
			}
			_ = json.Unmarshal(raw, &in)
			row := proto.Session{SessionID: "pg_container_sess", MachineID: machine, Cwd: in.Cwd, Agent: "claude", Status: proto.StatusWorking}
			f.sessions[machine] = append(f.sessions[machine], row)
			return map[string]any{"session": row}, nil
		},
	}

	s, _ := repositoryService(t, database)
	s.briefsOptional = true
	setHub(s, f)
	var webRepo, apiRepo struct{ Repository RepositoryBinding }
	for _, item := range []struct {
		url string
		out *struct{ Repository RepositoryBinding }
	}{
		{"https://github.com/example/web", &webRepo},
		{"https://github.com/example/api", &apiRepo},
	} {
		w := placeDo(s, "", "POST", repoBase, fmt.Sprintf(`{"url":%q}`, item.url))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), item.out) != nil {
			t.Fatal(w.Code, w.Body)
		}
	}

	args := fmt.Sprintf(`{"tasks":[{"title":"PG container","prompt":"Work across web and api","role":"worker","machine":"box","permission":"bypassPermissions","readonly":false,"user_requested":false,"why":"Integration","done_when":["Tests pass"],"workspace":{"container":{"selected_repo_ids":[%q,%q]}}}]}`, webRepo.Repository.ID, apiRepo.Repository.ID)
	if _, err := s.toolTaskPlan(t.Context(), "pg-chat", json.RawMessage(args)); err != nil {
		t.Fatalf("task_plan: %v", err)
	}
	p := readonlyFeedPlan(t, s, "pg-chat")
	if _, err := s.startPlan(t.Context(), p.ID, nil, false); err != nil {
		t.Fatalf("startPlan: %v", err)
	}
	waitFor(t, "pg container agent link", func() bool {
		saved, err := s.loadPlan(t.Context(), p.ID)
		if err != nil || len(saved.Tasks) != 1 || saved.Tasks[0].TodoID == "" {
			return false
		}
		todo, ok := s.todoNow(saved.Tasks[0].TodoID)
		return ok && len(todo.Agents) == 1 && todo.Agents[0].SessionID == "pg_container_sess"
	})
	saved, err := s.loadPlan(t.Context(), p.ID)
	if err != nil || saved.Tasks[0].Error != "" || saved.Tasks[0].WorkspaceResolved.BackendWorkspaceID == "" || len(saved.Tasks[0].WorkspaceResolved.Repositories) != 2 {
		t.Fatalf("bad saved pg container plan: %+v err=%v", saved, err)
	}
}
