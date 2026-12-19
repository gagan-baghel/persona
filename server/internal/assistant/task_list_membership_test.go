//go:build !assistant_shard || assistant_task

package assistant

import (
	"bytes"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Personal items are filtered before paging while the personal checklist is their home. With it off, Tasks lists them
// too, so nothing the owner or the assistant makes is filed where nobody looks; a to-do that waits is a task either way
// (#26743).
func TestCoreTaskListFiltersPersonalBeforePaging(t *testing.T) {
	for _, checklist := range []bool{personalModuleCompiled(), false} {
		e := newTodoEnv(t, nil)
		if !checklist {
			e = personalTodoEnv(t, &memStore{})
		}
		todoViewClock(e)
		enableCoreTaskReads(t, e.s)
		task := decodeTaskReply[assistantwire.TaskWriteReply](t, e.must(http.MethodPost, "/api/v1/tasks", `{"title":"Prepare the release"}`)).Task
		supplies := e.create("Pick up supplies")
		personal := e.create("Book an appointment")
		e.must(http.MethodPatch, "/api/v1/todos/"+personal.ID, `{"item_type":"personal","done":true}`)
		receipt := pieceTool(t, e.s, "conv1", "todo_create", map[string]any{"title": "Release check", "waiting_kind": "external", "waiting_on": "the deploy"})
		release := mustTodo(t, e.s, "Release check")

		want, counts := []string{release.ID + " waiting", task.ID.String() + " idle"}, assistantwire.TaskListCounts{Open: 2} // the wait reads as saved (#27352)
		if !checklist {
			want, counts = append(want, supplies.ID+" idle"), assistantwire.TaskListCounts{Open: 3, Closed: 1}
		}
		list := decodeTaskReply[assistantwire.TaskList](t, e.must(http.MethodGet, "/api/v1/tasks?limit=3&filter=active", ""))
		var got []string
		for _, row := range list.Tasks {
			got = append(got, row.ID.String()+" "+string(row.Phase))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || list.NextCursor != "" || list.Counts != counts || !bytes.Contains([]byte(receipt), []byte("Status the owner sees: Waiting · the deploy")) {
			t.Fatalf("checklist %v: Core page = %v %+v, want %v %+v; receipt %s", checklist, got, list.Counts, want, counts, receipt)
		}
	}
}

// A task waiting for another names it on its list row and its page, and the other's page lists what it blocks: titles,
// never only ids. The assistant's after makes one task wait for another with no request around them (#26743).
func TestCoreTaskBlockedByNamesTheTask(t *testing.T) {
	todoStores(t, func(t *testing.T, e *todoEnv, database *db.DB) {
		if database == nil {
			t.Skip("gates are kept in the store")
		}
		todoViewClock(e)
		enableCoreTaskReads(t, e.s)
		create := func(title string) assistantwire.TaskWritten {
			return decodeTaskReply[assistantwire.TaskWriteReply](t, e.must(http.MethodPost, "/api/v1/tasks", `{"title":"`+title+`"}`)).Task
		}
		prep, report := create("Organize the test data"), create("Generate the report")
		e.must(http.MethodPost, "/api/v1/tasks/"+report.ID.String()+"/gates", `{"kind":"todo_done","target":"`+prep.ID.String()+`"}`)
		pieceTool(t, e.s, "conv1", "todo_create", map[string]any{"title": "Release check", "after": []string{report.ID.String()}})
		release := mustTodo(t, e.s, "Release check")

		blockedBy := map[string][]assistantwire.CoreTaskPrerequisite{}
		for _, row := range decodeTaskReply[assistantwire.TaskList](t, e.must(http.MethodGet, "/api/v1/tasks", "")).Tasks {
			if row.Wait != nil && row.Wait.Kind == assistantwire.TaskWaitKindDependency {
				blockedBy[row.ID.String()] = row.Wait.BlockedBy
			}
		}
		want := map[string][]assistantwire.CoreTaskPrerequisite{
			report.ID.String(): {{ID: prep.ID, Title: "Organize the test data"}},
			release.ID:         {{ID: report.ID, Title: "Generate the report"}},
		}
		if !maps.EqualFunc(blockedBy, want, slices.Equal) {
			t.Fatalf("blocked_by on the list = %+v, want %+v", blockedBy, want)
		}
		type page struct {
			Gates  []assistantwire.TaskGateRecord
			Blocks []assistantwire.TaskDependent
		}
		gates := decodeTaskReply[page](t, e.must(http.MethodGet, "/api/v1/tasks/"+report.ID.String(), "")).Gates
		if len(gates) != 1 || gates[0].TargetTitle != "Organize the test data" || gates[0].TargetStatus != assistantwire.TodoBlockerTargetStatusOpen {
			t.Fatalf("the waiting task's gates = %+v", gates)
		}
		blocks := decodeTaskReply[page](t, e.must(http.MethodGet, "/api/v1/tasks/"+report.ID.String(), "")).Blocks
		if len(blocks) != 1 || blocks[0].ID.String() != release.ID || blocks[0].Title != "Release check" {
			t.Fatalf("what the report blocks = %+v", blocks)
		}
	})
}

func TestCoreTaskListKeepsSharedLedgerHistoryPostgres(t *testing.T) {
	if !personalModuleCompiled() {
		t.Skip("personal-todos is excluded from this build")
	}
	for _, mode := range []struct {
		name string
		v2   bool
	}{{"saved_opt_in", true}, {"saved_opt_out", false}} {
		t.Run(mode.name, func(t *testing.T) {
			ctx := t.Context()
			st := repositorystore.New(todoTestDB(t))
			setPersonalModule(t, st, true, ModuleSwitch{Enabled: []string{personalModuleID}})
			now := time.Now().UTC().Truncate(time.Second)

			const repoID = "repo_release"
			identity, err := repository.Parse("https://github.com/example/release", "")
			mustDo(t, err)
			catalog := repository.Catalog{Revision: 1, Repositories: []repository.CatalogEntry{{ID: repoID, Identity: identity}}}
			mustDo(t, st.PutSetting(ctx, repository.CatalogKey, catalog))
			const parentID, childID, repoOnlyID = "todo_parent", "todo_child", "todo_repo_only"
			const agentID, supervisedID, briefID = "todo_agent", "todo_supervised", "todo_brief"
			for _, row := range []db.TodoRow{
				{ID: parentID, Title: "Prepare a delivery"},
				{ID: childID, Title: "Verify the package", PartOf: parentID},
				{ID: agentID, Title: "Review the examples"},
				{ID: supervisedID, Title: "Approve the notes"},
				{ID: briefID, Title: "Check the results"},
			} {
				row.ItemType, row.CreatedAt, row.UpdatedAt = db.ItemTypePersonal, now, now
				mustDo(t, st.CreateTodo(ctx, row))
			}
			mustDo(t, st.CreateTodoWithRepositories(ctx, db.TodoRow{
				ID: repoOnlyID, Title: "Track the release repository", ItemType: db.ItemTypePersonal, CreatedAt: now, UpdatedAt: now,
			}, repository.CreateBindings{
				CatalogRevision: &catalog.Revision, Repositories: []repository.TaskInput{{RepoID: repoID}},
			}))
			_, err = st.LinkTodoAgent(ctx, agentID, "server", "agent-1", "Review Agent", "", "claude", "", now)
			mustDo(t, err)
			mustDo(t, st.ReleaseTodoAgent(ctx, agentID, "server", "agent-1", now))
			mustDo(t, st.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: supervisedID, Supervisor: "owner", State: reviewPending, UpdatedAt: now}))
			e := personalTodoEnv(t, st)
			clock := todoViewClock(e)
			setTodosV2Enabled(t, e.s, mode.v2)
			attachTaskMCPNode(t, e.s, e.f)
			_, err = e.s.putTaskBrief(ctx, briefRecord{Goal: "Review the results", DoneWhen: []string{"Record the findings"}}, briefID)
			mustDo(t, err)

			call := func(name, args string) proto.ToolResult {
				t.Helper()
				return callAssistantMCP(t, ctx, e.s, "server", "owner", name, args)
			}
			created := taskMCPReply[assistantwire.TaskWriteReply](t, call("task_create", `{"title":"Publish the package"}`))
			row, err := st.GetTodo(ctx, created.Task.ID.String())
			if err != nil || row.ItemType != db.ItemTypeTask {
				t.Fatalf("task_create persisted item_type %q (%v)", row.ItemType, err)
			}
			wantIDs := []string{parentID, childID, repoOnlyID, agentID, supervisedID, briefID, created.Task.ID.String()}
			slices.Sort(wantIDs)
			checkTaskList := func(list assistantwire.TaskList) {
				t.Helper()
				ids := make([]string, 0, len(list.Tasks))
				for _, task := range list.Tasks {
					ids = append(ids, task.ID.String())
				}
				slices.Sort(ids)
				if !slices.Equal(ids, wantIDs) || list.Counts.Open != len(wantIDs) || list.Counts.Closed != 0 || list.NextCursor != "" {
					t.Fatalf("Core tasks = %v, counts = %+v, cursor = %q, want open tasks %v", ids, list.Counts, list.NextCursor, wantIDs)
				}
			}
			const listPath, revisionPath, legacyPath = "/api/v1/tasks", "/api/v1/tasks/revision", "/api/v1/todos"
			before := e.must(http.MethodGet, listPath, "")
			oldBefore := decodeTaskReply[todosList](t, e.must(http.MethodGet, legacyPath, ""))
			personal := personalRequest[personalItemResponse](t, e, http.MethodPost, personalItems, `{"title":"Buy milk"}`, http.StatusCreated).Item
			personalPath := personalItems + "/" + string(personal.ID)
			personalRequest[personalItemResponse](t, e, http.MethodPatch, personalPath, `{"title":"Buy oat milk"}`, http.StatusOK)

			legacy := e.must(http.MethodGet, legacyPath, "")
			oldList := decodeTaskReply[todosList](t, legacy)
			idx := slices.IndexFunc(oldList.Todos, func(row listedTodo) bool { return row.ID == string(personal.ID) })
			if idx < 0 || oldList.Todos[idx].Title != "Buy oat milk" || oldList.Counts.Open != oldBefore.Counts.Open+1 || oldList.Board == nil {
				t.Fatalf("legacy personal row index = %d, open count = %d (was %d), has board = %t", idx, oldList.Counts.Open, oldBefore.Counts.Open, oldList.Board != nil)
			}
			if got := oldList.Todos[idx].ItemType; got != db.ItemTypePersonal {
				t.Fatalf("legacy item_type = %q, want %q", got, db.ItemTypePersonal)
			}

			current := e.must(http.MethodGet, listPath, "")
			revision := current.Header().Get(assistantwire.TaskRevisionHeader)
			if revision == "" {
				b := &e.s.tview
				b.mu.Lock()
				defer b.mu.Unlock()
				t.Fatalf("Core list had no revision with %d machines pending, rechecking %t, %d views listed", len(b.machines), b.rechecking, len(b.listed))
			}
			checkTaskList(decodeTaskReply[assistantwire.TaskList](t, current))
			checkTaskList(taskMCPReply[assistantwire.TaskList](t, call("task_list", `{"filter":"all"}`)))
			if !bytes.Equal(current.Body.Bytes(), before.Body.Bytes()) || current.Header().Get("ETag") != before.Header().Get("ETag") {
				t.Fatal("editing the personal checklist changed the Core task page or its ETag")
			}
			if after := e.must(http.MethodGet, legacyPath, ""); !bytes.Equal(legacy.Body.Bytes(), after.Body.Bytes()) ||
				legacy.Header().Get(assistantwire.TodoRevisionHeader) != after.Header().Get(assistantwire.TodoRevisionHeader) {
				t.Fatal("Core reads changed the legacy list or its revision")
			}
			mustDo(t, e.s.todoViewsCheck(e.s.todoViewGen(), map[string]bool{string(personal.ID): true, repoOnlyID: true}, clock.Now()))
			validator := e.must(http.MethodGet, revisionPath, "")
			if got := decodeTaskReply[assistantwire.TaskRevision](t, validator).Revision; got != revision || validator.Header().Get("ETag") != revision {
				t.Fatalf("Core revision after legacy list and recheck = %q, want %q", got, revision)
			}
			for _, read := range []struct{ path, tag string }{{listPath, current.Header().Get("ETag")}, {revisionPath, revision}} {
				r := httptest.NewRequest(http.MethodGet, read.path, nil)
				r.Header.Set("If-None-Match", read.tag)
				w := httptest.NewRecorder()
				e.s.ServeHTTP(w, r)
				if w.Code != http.StatusNotModified || w.Header().Get(assistantwire.TaskRevisionHeader) != revision {
					t.Fatalf("conditional %s returned %d with headers %v", read.path, w.Code, w.Header())
				}
			}
			e.s.tview.mu.Lock()
			cached, ok := e.s.tview.listed[string(personal.ID)]
			e.s.tview.mu.Unlock()
			if !ok || cached.task != ([32]byte{}) || !cached.taskNextChangeAt.IsZero() {
				t.Fatalf("expected a legacy cache entry with no task fingerprint or task deadline, got %+v", cached)
			}
		})
	}
}
