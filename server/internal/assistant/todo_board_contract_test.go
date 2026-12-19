//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/wireids"
)

func readTodoBoardForTest(t *testing.T, e *todoEnv) todosList {
	t.Helper()
	var list todosList
	if err := json.Unmarshal(e.must(http.MethodGet, "/api/v1/todos", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestTodoBoardProjectGroupsAndExactPRWaitPostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	e.s.repositoryCheck = func(context.Context, repository.Identity) error { return nil }
	const begin = "https://github.com/example/"
	byRepo := map[assistantwire.TodoRepositoryID]wireids.TodoID{}
	for i, name := range []string{"first", "second"} {
		var catalog struct{ Repository RepositoryBinding }
		w := placeDo(e.s, "", http.MethodPost, repoBase, fmt.Sprintf(`{"url":%q}`, begin+name))
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &catalog) != nil {
			t.Fatal(w.Code, w.Body)
		}
		body := fmt.Sprintf(`{"title":%q,"repository_bindings":{"catalog_revision":%d,"repositories":[{"repo_id":%q,"links":[{"kind":"pull_request","number":"123"}]}]}}`,
			"Release "+name, i+1, catalog.Repository.ID)
		var created struct{ Todo Todo }
		if err := json.Unmarshal(e.must(http.MethodPost, "/api/v1/todos", body).Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		id, pr := created.Todo.ID, begin+name+"/pull/123"
		if _, err := e.s.AddTodoBlocker(t.Context(), id, todoBlockerKindPRMerged, pr, ""); err != nil {
			t.Fatal(err)
		}
		storeTodoViewState(t, st.DB, id, db.TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_external", WaitSource: "pull_request", WaitReference: pr, Wake: "on_event"})
		byRepo[assistantwire.TodoRepositoryID(catalog.Repository.ID)] = wireids.TodoID(id)
	}
	list := readTodoBoardForTest(t, e)
	if list.Board == nil || len(list.Board.ProjectGroups) != 2 || len(list.Todos) != 2 {
		t.Fatalf("unexpected board: %+v", list)
	}
	for _, group := range list.Board.ProjectGroups {
		if len(group.Repositories) != 1 || group.Counts != (assistantwire.TodoBoardProjectCounts{Total: 1, Open: 1}) ||
			!slices.Equal(group.TodoIds, []wireids.TodoID{byRepo[group.Repositories[0].RepoID]}) {
			t.Fatalf("incorrect repository grouping: %+v", group)
		}
	}
	first, second := list.Todos[0].PrimaryWait, list.Todos[1].PrimaryWait
	if first == nil || second == nil {
		t.Fatalf("missing primary wait: %+v", list.Todos)
	}
	for i, w := range []*assistantwire.TodoPrimaryWait{first, second} {
		if w.TargetKind != assistantwire.TodoWaitTargetKindPullRequest || w.PrNumber != 123 ||
			w.BlockerID == "" || byRepo[w.RepoID].String() != list.Todos[i].ID {
			t.Fatalf("wrong target identity: %+v", w)
		}
	}
	if first.RepoKey == second.RepoKey || first.RepoID == second.RepoID || first.BlockerID == second.BlockerID {
		t.Fatalf("same-number PRs shared an identity: %+v, %+v", first, second)
	}
	var settings assistantView
	if err := json.Unmarshal(e.must(http.MethodGet, "/api/v1/assistant", "").Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if list.SettingsRevision == "" || list.SettingsRevision != settings.SettingsRevision || list.TodoContract == nil ||
		!list.TodoContract.PrimaryWait || !list.TodoContract.ProjectGroups {
		t.Fatalf("unexpected board metadata: %+v", list.TodoReadMetadata)
	}
}

func TestTodoBoardPendingDecisionsFencePersistedRoundPostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	id := e.create("Choose a release date").ID
	at := e.s.todoViewNow().UTC().Add(-time.Minute)
	ask := &acceptAsk{Conclusion: true, Outcome: outcomeDecide, AskedAt: at, Reason: "When should we ship?",
		Options: []DecisionOption{{Label: "Friday"}, {Label: "Monday"}}}
	e.s.todos.mu.Lock()
	e.s.todos.todos[id].Supervision = &Supervision{State: reviewNeedsUser}
	e.s.todos.mu.Unlock()
	e.s.accept.mu.Lock()
	if !e.s.loadAcceptLocked(t.Context()) {
		e.s.accept.mu.Unlock()
		t.Fatal("load acceptance book")
	}
	e.s.accept.asks[id] = ask
	e.s.accept.mu.Unlock()

	record := db.TodoStateRecord{Lifecycle: "open", ExecutionState: "waiting_owner", CanWait: new(bool), AskID: projection.DecisionAskID(at)}
	storeTodoViewState(t, st.DB, id, record)
	board := readTodoBoardForTest(t, e).Board
	if len(board.PendingDecisions) != 1 || board.PendingDecisions[0].TodoID.String() != id ||
		string(board.PendingDecisions[0].AskID) != record.AskID || !board.PendingDecisions[0].AskedAt.Equal(at) {
		t.Fatalf("current round is missing: %+v", board.PendingDecisions)
	}
	record.AskID = projection.DecisionAskID(at.Add(time.Second))
	storeTodoViewState(t, st.DB, id, record)
	list := readTodoBoardForTest(t, e)
	if len(list.Board.PendingDecisions) != 0 || list.Todos[0].Ask == nil || len(list.Todos[0].View.Asks) != 0 {
		t.Fatalf("stale ask was answerable: %+v", list)
	}
}

func TestTodoWriteReturnsBoardCountDeltasPostgres(t *testing.T) {
	e, st := topologyPostgres(t)
	target := e.create("Note the release")
	other := e.create("Unrelated work")
	path := "/api/v1/todos/" + target.ID
	check := func(method, path, body string, deleted bool) {
		t.Helper()
		before := readTodoBoardForTest(t, e)
		var response todoWriteResponse
		if err := json.Unmarshal(e.must(method, path, body).Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		after := readTodoBoardForTest(t, e)
		want := subtractBoardCounts(after.Board.Counts, before.Board.Counts)
		if response.Counts == nil || *response.Counts != want || response.BaseCountRevision != before.CountRevision ||
			response.CountRevision != after.CountRevision || response.Summary == nil || response.Summary.Deleted != deleted ||
			response.Summary.TodoID.String() != target.ID {
			t.Fatalf("%s delta = %+v, counts=%+v, summary=%+v, want counts=%+v", method, response, response.Counts, response.Summary, want)
		}
	}
	check(http.MethodPatch, path, `{"done":true}`, false)
	check(http.MethodPatch, path, `{"done":false}`, false)
	now := time.Now().UTC()
	row, closed, err := st.AutoDoneTodo(t.Context(), target.ID, "Finished", now, now, nil)
	if err != nil || !closed {
		t.Fatalf("auto-complete: %v", err)
	}
	e.s.applyTodoRow(t.Context(), target.ID, *row, nil)
	check(http.MethodPut, path+"/seen", "", false)
	check(http.MethodDelete, path+"/seen", "", false)
	check(http.MethodDelete, path, "", true)

	setTodosV2Enabled(t, e.s, false)
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(e.must(http.MethodPatch, "/api/v1/todos/"+other.ID, `{"title":"Updated work"}`).Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if raw["todo"] == nil || raw["count_revision"] == nil {
		t.Fatalf("compatibility PATCH lost its task or count revision: %v", raw)
	}
}

func TestTodoWriteDoesNotReturnRacedCountDeltaPostgres(t *testing.T) {
	e, _ := topologyPostgres(t)
	target := e.create("Write the release notes")
	other := e.create("Read the release notes")
	e.s.editWriteHook = func(id string) {
		if id == target.ID {
			if _, err := e.s.seeTodo(t.Context(), other.ID, true); err != nil {
				t.Error(err)
			}
		}
	}
	w := e.must(http.MethodPatch, "/api/v1/todos/"+target.ID, `{"done":true}`)
	var result todoWriteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Todo == nil || result.Todo.DoneAt == nil || result.Summary == nil ||
		result.Counts != nil || result.BaseCountRevision != "" || result.CountRevision != "" {
		t.Fatalf("raced write result = %+v", result)
	}
}
