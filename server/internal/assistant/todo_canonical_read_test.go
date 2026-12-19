//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTodoCanonicalDetailReadsOnlyNeighborhoodPostgres(t *testing.T) {
	st := &todoReadScopeStore{Store: repositorystore.New(todoTestDB(t))}
	e := newTodoEnv(t, overrideRepos(st.Store, st))
	setTodosV2Enabled(t, e.s, true)
	parent := e.create("Prepare release")
	target := createRequestAndPiece(t, e.s, "", "Publish release", "", parent.ID, nil)
	sibling := createRequestAndPiece(t, e.s, "", "Read release notes", "", parent.ID, nil)
	unrelated := e.create("Water the plants")
	e.sessions("server", proto.Session{SessionID: "publish", Status: proto.StatusWorking, State: proto.StateWorking})
	e.must(http.MethodPut, "/api/v1/todos/"+target.ID+"/agents/server/publish", "")
	edge, err := e.s.AddTodoBlocker(t.Context(), target.ID, todoBlockerKindTodoDone, sibling.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	storeTodoViewState(t, st.Store.DB, target.ID, db.TodoStateRecord{
		Lifecycle: "open", ExecutionState: "waiting_external", WaitSource: "todo_done", WaitReference: sibling.ID, Wake: "on_event",
	})
	storeTodoViewState(t, st.Store.DB, unrelated.ID, db.TodoStateRecord{Lifecycle: "open", ExecutionState: "idle"})
	var list todosList
	if err := json.Unmarshal(e.must(http.MethodGet, "/api/v1/todos", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list.Todos, func(row listedTodo) bool { return row.ID == target.ID })
	if i < 0 || list.Board == nil {
		t.Fatalf("missing target or board in list: %+v", list)
	}
	want := list.Todos[i]
	if want.View.Section != assistantwire.TodoListSectionWaiting || want.Wait == nil || want.Wait.HandoffTodoID.String() != sibling.ID ||
		len(want.ActiveBlockers) != 1 || string(want.ActiveBlockers[0].ID) != edge.ID {
		t.Fatalf("stored external wait did not win over the running session: %+v", want)
	}
	st.mu.Lock()
	st.full, st.displays, st.blockers = 0, nil, nil
	st.mu.Unlock()
	var detail struct{ Todo listedTodo }
	if err := json.Unmarshal(e.must(http.MethodGet, "/api/v1/todos/"+target.ID, "").Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	want.View.Rank = 0
	if !reflect.DeepEqual(want, detail.Todo) {
		t.Fatalf("detail differs from list row\nlist:   %+v\ndetail: %+v", want, detail.Todo)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	// The blocker target's label is a direct book lookup. It and the sibling's runtime are not projected.
	wantIDs := []string{parent.ID, target.ID}
	slices.Sort(wantIDs)
	if st.full != 0 || len(st.displays) != 1 || len(st.blockers) == 0 {
		t.Fatalf("full reads=%d, state queries=%v, blocker queries=%v", st.full, st.displays, st.blockers)
	}
	for _, batch := range append(st.displays, st.blockers...) {
		slices.Sort(batch)
		if !slices.Equal(batch, wantIDs) {
			t.Fatalf("detail read %v, want only %v", batch, wantIDs)
		}
	}
}

func TestTodoExternalRunWithStoredIdleStatePostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	id := e.create("Follow a release workflow").ID
	path := "/api/v1/todos/" + id
	e.must(http.MethodPut, path+"/seen", "")
	record, err := st.ReadTodoState(t.Context(), id)
	if err != nil || record.State.ExecutionState != "idle" {
		t.Fatalf("expected a materialized idle state, got %+v, %v", record.State, err)
	}
	at := time.Now().UTC()
	for _, step := range []struct {
		at     time.Time
		status assistantwire.TodoExternalRunStatus
		phase  assistantwire.TodoPhase
	}{
		{at, assistantwire.TodoExternalRunStatusRunning, assistantwire.TodoPhaseWorking},
		{at.Add(time.Second), assistantwire.TodoExternalRunStatusDone, assistantwire.TodoPhaseReady},
	} {
		e.must(http.MethodPut, path+"/external-run", externalRunBody("workflow", "run-1", step.status, step.at))
		list := readTodoBoardForTest(t, e)
		var item struct{ Todo listedTodo }
		if err := json.Unmarshal(e.must(http.MethodGet, path, "").Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		if list.Todos[0].View.Phase != step.phase || item.Todo.View.Phase != step.phase {
			t.Fatalf("%s: list = %+v, detail = %+v, want %s", step.status, list.Todos[0].View, item.Todo.View, step.phase)
		}
	}
}

func TestTodoDetailIndexRebuildsWithInventoryPostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	root := e.create("Plan the release")
	child := createRequestAndPiece(t, e.s, "", "Prepare the package", "", root.ID, nil)
	if err := st.DeleteTodo(t.Context(), child.ID); err != nil {
		t.Fatal(err)
	}
	e.s.todos.mu.Lock()
	e.s.todos.loaded = false
	e.s.todos.mu.Unlock()
	var detail struct{ Todo listedTodo }
	if err := json.Unmarshal(e.must(http.MethodGet, "/api/v1/todos/"+root.ID, "").Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Todo.ID != root.ID || detail.Todo.ChildSummary != nil {
		t.Fatalf("detail kept a deleted child after reloading: %+v", detail.Todo)
	}
}
