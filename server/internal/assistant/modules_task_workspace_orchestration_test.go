package assistant

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func workspaceOrchestrationPostgres(t *testing.T) (*todoEnv, *repositorystore.Store) {
	t.Helper()
	if !taskWorkspaceCompiled() {
		t.Skip("task-workspace is excluded from this build")
	}
	st := repositorystore.New(todoTestDB(t))
	enableTaskWorkspaceConfig(t, st)
	return taskWorkspaceEnv(t, st), st
}

func TestTaskWorkspaceHierarchyPostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	root := e.create("Roll out the service")
	child := e.create("Verify the deployment")
	leaf := e.create("Check the smoke tests")
	path := func(id string) string { return taskWorkspacePrefix + "/hierarchy/" + id + "?manager=assistant" }
	set := func(task, parent string) {
		t.Helper()
		e.must(http.MethodPut, path(task), fmt.Sprintf(`{"part_of":%q}`, parent))
	}
	read := func(id, parent string, children ...string) {
		t.Helper()
		out := workspaceConfigJSON[assistantwire.WorkspaceHierarchy](t, e, http.MethodGet, path(id), "")
		if out.TaskID.String() != id || out.PartOf.String() != parent || !slices.Equal(out.Children, workspaceIDs[assistantwire.TaskID](children)) {
			t.Fatalf("hierarchy for %s = %+v, want parent %q and children %v", id, out, parent, children)
		}
		row, err := st.GetTodo(t.Context(), id)
		if err != nil || row.PartOf != parent {
			t.Fatalf("durable parent for %s = %+v, %v", id, row, err)
		}
	}
	set(child.ID, root.ID)
	set(leaf.ID, child.ID)
	read(root.ID, "", child.ID)
	read(child.ID, root.ID, leaf.ID)
	if w := e.do(http.MethodPut, path(root.ID), fmt.Sprintf(`{"part_of":%q}`, leaf.ID)); w.Code != http.StatusBadRequest {
		t.Fatalf("hierarchy cycle = %d %s, want 400", w.Code, w.Body)
	}
	read(root.ID, "", child.ID)
	if w := e.do(http.MethodPut, path(child.ID), `{"part_of":""}`); w.Code != http.StatusBadRequest {
		t.Fatalf("empty parent on PUT = %d %s, want 400", w.Code, w.Body)
	}
	read(child.ID, root.ID, leaf.ID)
	e.must(http.MethodDelete, path(child.ID), "")
	e = taskWorkspaceEnv(t, st)
	read(root.ID, "")
	read(child.ID, "", leaf.ID)
	read(leaf.ID, child.ID)
}

func TestTaskWorkspaceHierarchySummariesPostgres(t *testing.T) {
	if !taskWorkspaceCompiled() {
		t.Skip("task-workspace is excluded from this build")
	}
	st := &todoReadScopeStore{Store: repositorystore.New(todoTestDB(t))}
	enableTaskWorkspaceConfig(t, overrideRepos(st.Store, st))
	e := taskWorkspaceEnv(t, overrideRepos(st.Store, st))
	ctx := t.Context()
	piece := func(title, parentID string) Todo {
		t.Helper()
		row := e.create(title)
		e.must(http.MethodPut, taskWorkspacePrefix+"/hierarchy/"+row.ID+"?manager=assistant", fmt.Sprintf(`{"part_of":%q}`, parentID))
		return row
	}
	parent := e.create("Prepare the release")
	target := piece("Publish the package", parent.ID)
	sibling := piece("Prepare the release notes", parent.ID)
	idleChild := piece("Assemble the archive", target.ID)
	grandchild := piece("Verify the archive checksum", idleChild.ID)
	review := piece("Review release notes", target.ID)
	verify := piece("Verify the package", target.ID)
	delivered := piece("Run the smoke tests", target.ID)
	cancelled := piece("Publish the old package", target.ID)
	waiting := piece("Verify after sign-off", target.ID)
	prerequisite := e.create("Approve the release")
	e.sessions("server", proto.Session{SessionID: "release-worker", Status: proto.StatusWorking, State: proto.StateWorking})
	e.must(http.MethodPut, "/api/v1/todos/"+sibling.ID+"/agents/server/release-worker", "")
	storeTodoViewState(t, st.Store.DB, sibling.ID, db.TodoStateRecord{Lifecycle: "open", ExecutionState: "running"})
	for _, id := range []string{parent.ID, idleChild.ID, grandchild.ID} {
		storeTodoViewState(t, st.Store.DB, id, db.TodoStateRecord{Lifecycle: "open", ExecutionState: "idle"})
	}
	for _, phase := range []struct{ id, state string }{{review.ID, reviewPending}, {verify.ID, reviewUserCheck}} {
		_, _, err := e.s.updateSupervision(ctx, phase.id, func(v *Supervision) bool {
			v.State = phase.state
			return true
		})
		mustDo(t, err)
		storeTodoViewState(t, st.Store.DB, phase.id, db.TodoStateRecord{Lifecycle: "open", ExecutionState: "needs_review"})
	}
	for id, accepted := range map[string]bool{delivered.ID: true, cancelled.ID: false} {
		if closed, err := e.s.reviewDoneTodoWithSupervision(ctx, id, "Reviewed the delivery", accepted, nil, true); err != nil || !closed {
			t.Fatalf("close %s: %t, %v", id, closed, err)
		}
	}
	for _, id := range []string{waiting.ID, grandchild.ID} {
		mustAddTodoBlocker(t, ctx, e.s, id, todoBlockerKindTodoDone, prerequisite.ID, "")
	}
	wantPhases := map[assistantwire.TaskID]assistantwire.CoreTaskPhase{
		assistantwire.TaskID(review.ID): assistantwire.CoreTaskPhaseWorking, assistantwire.TaskID(verify.ID): assistantwire.CoreTaskPhasePendingReview,
		assistantwire.TaskID(delivered.ID): assistantwire.CoreTaskPhaseDone, assistantwire.TaskID(cancelled.ID): assistantwire.CoreTaskPhaseCancelled,
		assistantwire.TaskID(waiting.ID): assistantwire.CoreTaskPhaseWaiting, assistantwire.TaskID(idleChild.ID): assistantwire.CoreTaskPhaseIdle,
	}
	ids := make([]assistantwire.TaskID, 0, len(wantPhases))
	for id := range wantPhases {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	path := taskWorkspacePrefix + "/hierarchy/" + target.ID
	for _, v2 := range []bool{true, false} {
		t.Run(fmt.Sprintf("todos_v2=%t", v2), func(t *testing.T) {
			setTodosV2Enabled(t, e.s, v2)
			core := workspaceConfigJSON[assistantwire.TaskList](t, e, http.MethodGet, "/api/v1/tasks", "")
			byID := make(map[assistantwire.TaskID]assistantwire.TaskSummary, len(core.Tasks))
			for _, row := range core.Tasks {
				byID[row.ID] = row
			}
			if item := byID[assistantwire.TaskID(sibling.ID)]; item.Phase != assistantwire.CoreTaskPhaseWorking {
				t.Fatalf("active sibling = %+v, want working", item)
			}
			if item := byID[assistantwire.TaskID(grandchild.ID)]; item.Phase != assistantwire.CoreTaskPhaseWaiting ||
				item.Wait == nil || item.Wait.Kind != assistantwire.TaskWaitKindDependency {
				t.Fatalf("active grandchild = %+v, want a dependency wait", item)
			}
			for _, id := range []string{parent.ID, idleChild.ID} {
				if item := byID[assistantwire.TaskID(id)]; item.Phase != assistantwire.CoreTaskPhaseIdle || item.Wait != nil {
					t.Fatalf("Core summary %s = %+v, want its own idle phase without a wait", id, item)
				}
			}
			st.mu.Lock()
			st.full, st.displays = 0, nil
			st.mu.Unlock()
			got := workspaceConfigJSON[assistantwire.WorkspaceHierarchy](t, e, http.MethodGet, path, "")
			if got.TaskID.String() != target.ID || got.PartOf.String() != parent.ID || !slices.Equal(got.Children, ids) ||
				got.Parent == nil || !reflect.DeepEqual(*got.Parent, byID[assistantwire.TaskID(parent.ID)]) || len(got.ChildItems) != len(ids) {
				t.Fatalf("hierarchy = %+v, want parent %+v and children %v", got, byID[assistantwire.TaskID(parent.ID)], ids)
			}
			for i, item := range got.ChildItems {
				id := ids[i]
				if item.ID != id || item.Phase != wantPhases[id] || !reflect.DeepEqual(item, byID[id]) {
					t.Errorf("child %s = %+v, want Core summary %+v with phase %s", id, item, byID[id], wantPhases[id])
				}
				if item.ID.String() == waiting.ID && (item.Wait == nil || item.Wait.Kind != assistantwire.TaskWaitKindDependency) {
					t.Errorf("dependency wait = %+v", item.Wait)
				}
			}
			st.mu.Lock()
			full, displays := st.full, st.displays
			st.mu.Unlock()
			if full != 0 {
				t.Errorf("hierarchy reloaded the full inventory %d times", full)
			}
			wantScope := append(workspaceIDs[string](ids), target.ID, parent.ID)
			slices.Sort(wantScope)
			if v2 && (len(displays) != 1 || !slices.Equal(slices.Sorted(slices.Values(displays[0])), wantScope)) {
				t.Errorf("projected state scope = %v, want one batch of %v", displays, wantScope)
			}
			tool := repositoryAddCall(t.Context(), e.s, "workspace_hierarchy_get", fmt.Sprintf(`{"task_id":%q}`, target.ID))
			if tool.IsError || len(tool.Content) != 1 {
				t.Fatalf("workspace_hierarchy_get: %+v", tool)
			}
			fromTool := pureCoreJSON[assistantwire.WorkspaceHierarchy](t, []byte(tool.Content[0].Text))
			if !reflect.DeepEqual(fromTool, got) {
				t.Errorf("MCP hierarchy = %+v, want the HTTP hierarchy %+v", fromTool, got)
			}
		})
	}
	for _, role := range []string{roleAnswer, roleExtension} {
		if w := e.doAs(role, http.MethodGet, path, ""); w.Code != http.StatusForbidden || bytes.Contains(w.Body.Bytes(), []byte(parent.Title)) {
			t.Errorf("hierarchy as %s = %d %s, want 403 without the parent", role, w.Code, w.Body)
		}
	}
	for request, status := range map[string]int{
		path + "?manager=other": http.StatusForbidden, taskWorkspacePrefix + "/hierarchy/todo_missing": http.StatusNotFound,
	} {
		if w := e.do(http.MethodGet, request, ""); w.Code != status {
			t.Errorf("hierarchy %s = %d %s, want %d", request, w.Code, w.Body, status)
		}
	}
	leaf := e.must(http.MethodGet, taskWorkspacePrefix+"/hierarchy/"+prerequisite.ID, "").Body.Bytes()
	if !bytes.Contains(leaf, []byte(`"children":[]`)) || bytes.Contains(leaf, []byte(`"parent":`)) || bytes.Contains(leaf, []byte(`"child_items":`)) {
		t.Errorf("unrelated root = %s, want legacy children array and omitted summaries", leaf)
	}
}

func TestTaskWorkspaceSplitMergePostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	ctx := t.Context()
	source := e.create("Original release plan")
	target := e.create("Revised release plan")
	const pr = "https://github.com/example/project/pull/41"
	_, _, err := st.ImportTodoRepositoryLinks(ctx, source.ID, []string{pr}, "explicit")
	mustDo(t, err)
	blocker := mustAddTodoBlocker(t, ctx, e.s, source.ID, todoBlockerKindPRMerged, pr, "{}")
	setTodosV2Enabled(t, e.s, false)
	splitPath := taskWorkspacePrefix + "/tasks/" + source.ID + "/split?manager=assistant"
	splitBody := fmt.Sprintf(`{"children":[{"title":"Prepare changes","copy_repo_links":true},{"title":"Verify changes","after_indices":[0],"move_blocker_ids":[%q]}]}`, blocker.ID)
	// The source blocker is cancelled after the children and their bindings are written.
	allowSplit := rejectTopologyWrite(t, st, "todo_blockers", "workspace_split_test_active", "state <> 'cancelled'")
	if w := e.do(http.MethodPost, splitPath, splitBody); w.Code != http.StatusInternalServerError {
		t.Fatalf("split rollback = %d %s", w.Code, w.Body)
	}
	if rows, err := st.ListTodos(ctx); err != nil || len(rows) != 2 {
		t.Fatalf("failed split left rows: %+v, %v", rows, err)
	}
	if edges, err := st.ListActiveTodoBlockers(ctx); err != nil || len(edges) != 1 || edges[0].ID != blocker.ID {
		t.Fatalf("failed split changed blockers: %+v, %v", edges, err)
	}
	if got := workspaceConfigJSON[assistantwire.WorkspaceHierarchy](t, e, http.MethodGet, taskWorkspacePrefix+"/hierarchy/"+source.ID, ""); len(got.Children) != 0 {
		t.Fatalf("failed split published children: %+v", got)
	}
	allowSplit()
	split := workspaceConfigJSON[assistantwire.WorkspaceSplitResult](t, e, http.MethodPost, splitPath, splitBody)
	if split.SourceID.String() != source.ID || len(split.Children) != 2 || split.MovedBlockers != 1 ||
		!slices.Equal(split.Children[1].After, []assistantwire.TaskID{split.Children[0].ID}) {
		t.Fatalf("split result = %+v", split)
	}
	e = taskWorkspaceEnv(t, st)
	setTodosV2Enabled(t, e.s, false)
	if retry := workspaceConfigJSON[assistantwire.WorkspaceSplitResult](t, e, http.MethodPost, splitPath, splitBody); !reflect.DeepEqual(split, retry) {
		t.Fatalf("split retry after restart = %+v, want %+v", retry, split)
	}

	mergePath := taskWorkspacePrefix + "/tasks/" + target.ID + "/merge?manager=assistant"
	mergeBody := fmt.Sprintf(`{"source_id":%q}`, source.ID)
	verifyMerge := func(parent string, closed bool) {
		t.Helper()
		row, err := st.GetTodo(ctx, source.ID)
		mustDo(t, err)
		if (row.DoneAt != nil) != closed || closed && row.MergedInto != target.ID {
			t.Fatalf("unexpected source closure: %+v", row)
		}
		for _, child := range split.Children {
			row, err := st.GetTodo(ctx, child.ID.String())
			mustDo(t, err)
			live, _ := e.s.todoNow(child.ID.String())
			if row.PartOf != parent || live.PartOf != parent || row.SplitFrom != source.ID {
				t.Fatalf("merge child = %+v, live parent %q, want parent %q", row, live.PartOf, parent)
			}
		}
		links, err := st.TodoRepositories(ctx, target.ID)
		mustDo(t, err)
		if (len(links.Repositories) > 0) != closed {
			t.Fatalf("unexpected target links: %+v", links)
		}
	}
	// Refuse the source close after the target's links and child relations are written.
	allowMerge := rejectTopologyWrite(t, st, "todos", "workspace_merge_test_open", "done_by <> 'cancelled'")
	if w := e.do(http.MethodPost, mergePath, mergeBody); w.Code != http.StatusInternalServerError {
		t.Fatalf("merge rollback = %d %s", w.Code, w.Body)
	}
	verifyMerge(source.ID, false)
	allowMerge()
	merge := workspaceConfigJSON[assistantwire.WorkspaceMergeResult](t, e, http.MethodPost, mergePath, mergeBody)
	if merge.SourceID.String() != source.ID || merge.TargetID.String() != target.ID ||
		len(merge.ReparentedChildren) != 2 || merge.TransferredLinks != 1 {
		t.Fatalf("merge result = %+v", merge)
	}
	verifyMerge(target.ID, true)
}

func TestTaskWorkspaceWriteConflictsPostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	a, b, c, other := e.create("Shared editor"), e.create("API editor"), e.create("Test editor"), e.create("Other repository")
	now := time.Now()
	mustDo(t, e.s.savePlan(t.Context(), &TaskPlan{
		ID: "plan_workspace", State: planStarted, Conversation: "conv1", CreatedAt: now, UpdatedAt: now,
		Tasks: []PlanTask{
			{TodoID: a.ID, Machine: "box", Cwd: "/code/app", WriteScope: &planWriteScope{WritePrefixes: []string{"src"}, ChangedFiles: []string{"src/shared.go"}}},
			{TodoID: b.ID, Machine: "box", Cwd: "/code/app", WriteScope: &planWriteScope{WritePrefixes: []string{"src/api"}, ForceParallel: true}},
			{TodoID: c.ID, Machine: "box", Cwd: "/code/app", WriteScope: &planWriteScope{WritePrefixes: []string{"tests"}, ChangedFiles: []string{"src/shared.go"}, ForceParallel: true}},
			{TodoID: other.ID, Machine: "box", Cwd: "/code/other", WriteScope: &planWriteScope{WritePrefixes: []string{"src"}, ChangedFiles: []string{"src/shared.go"}}},
		},
	}))
	e = taskWorkspaceEnv(t, st)
	const path = taskWorkspacePrefix + "/write-conflicts"
	query := func(query string) []assistantwire.WorkspaceWriteConflict {
		t.Helper()
		return workspaceConfigJSON[assistantwire.WorkspaceWriteConflicts](t, e, http.MethodGet, path+query, "").Conflicts
	}
	if all := query(""); len(all) != 2 {
		t.Fatalf("write conflicts = %+v, want exactly two pairs", all)
	}
	if pairs := query("?task_id=" + b.ID); len(pairs) != 1 || pairs[0].Layer != assistantwire.WorkspaceConflictStatic ||
		pairs[0].Action != assistantwire.WorkspaceConflictWarnOverridden || !slices.Equal(pairs[0].StaticOverlaps, []string{"src/api"}) {
		t.Fatalf("static override = %+v", pairs)
	}
	if pairs := query("?task_id=" + c.ID); len(pairs) != 1 || pairs[0].Layer != assistantwire.WorkspaceConflictRuntime ||
		pairs[0].Action != assistantwire.WorkspaceConflictSerialize || !slices.Equal(pairs[0].RuntimeFiles, []string{"src/shared.go"}) {
		t.Fatalf("runtime conflict = %+v", pairs)
	}
	e.must(http.MethodPatch, "/api/v1/todos/"+b.ID, `{"done":true}`)
	if pairs := query("?task_id=" + b.ID); len(pairs) != 0 {
		t.Fatalf("closed task still has conflicts: %+v", pairs)
	}
}

func TestTaskWorkspaceMergeTrainPostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	ctx := t.Context()
	observe := func(title, pr string, status TodoPRStatus) Todo {
		t.Helper()
		task := e.create(title)
		e.s.setTaskStage(ctx, task.ID, "review", pr)
		status.URL = pr
		observeMergeTrainPR(t, e.s, todoNow(e.s, task.ID), status)
		return task
	}
	approved := observe("Approved release", "https://github.com/example/project/pull/1",
		TodoPRStatus{State: "open", Review: "approved", Checks: "success", HeadOID: "abc123"})
	waiting := observe("Release follow-up", "https://github.com/example/project/pull/2",
		TodoPRStatus{State: "open", Conflicts: true})
	const ref = "https://github.com/example/project/pull/3"
	reference := observe("Reference only", ref, TodoPRStatus{State: "open"})
	_, _, err := st.ImportTodoRepositoryLinkDetails(ctx, reference.ID, []repository.LinkInput{
		{URL: ref, Role: repository.LinkRoleReference},
	}, "explicit")
	mustDo(t, err)
	readStored := func() ([]byte, int) {
		t.Helper()
		var stages json.RawMessage
		ok, err := st.Setting(ctx, reportStagesKey, &stages)
		if err != nil || !ok {
			t.Fatalf("saved PR observations unavailable: %v", err)
		}
		outbox, err := st.OutboxCount(ctx)
		mustDo(t, err)
		return stages, outbox
	}
	before, receipts := readStored()
	e = taskWorkspaceEnv(t, st)
	const path = taskWorkspacePrefix + "/mergetrain"
	first := e.must(http.MethodGet, path, "").Body.Bytes()
	train := pureCoreJSON[assistantwire.MergeTrainSnapshot](t, first)
	if len(train.Repos) != 1 || train.Repos[0].Head == nil || train.Repos[0].Head.TodoID.String() != approved.ID ||
		!train.Repos[0].Head.Approved || len(train.Repos[0].Queue) != 1 ||
		train.Repos[0].Queue[0].TodoID.String() != waiting.ID || !train.Repos[0].Queue[0].Conflicts {
		t.Fatalf("merge train = %+v", train)
	}
	if legacy := e.must(http.MethodGet, "/api/v1/todos/mergetrain", "").Body.Bytes(); !bytes.Equal(legacy, first) {
		t.Fatalf("merge train differs from the legacy projection: %s, legacy %s", first, legacy)
	}
	setTodosV2Enabled(t, e.s, false)
	if repeat := e.must(http.MethodGet, path, "").Body.Bytes(); !bytes.Equal(repeat, first) {
		t.Fatalf("the legacy flag changed the module snapshot: %s", repeat)
	}
	if w := e.do(http.MethodPost, path+"?manager=assistant", "{}"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("merge train write = %d %s, want 405", w.Code, w.Body)
	}
	if after, outbox := readStored(); outbox != receipts || !bytes.Equal(before, after) {
		t.Fatalf("reading the merge train changed observations or receipts, outbox %d -> %d", receipts, outbox)
	}
}
