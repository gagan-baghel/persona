//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func getMergeTrainHTTP(t *testing.T, s *Service, role string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/mergetrain", nil)
	if role != "" {
		req.Header.Set(RoleHeader, role)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	return w
}

func pendingMergeTrainTurn(s *Service, todoID string) (superviseSignal, bool) {
	s.supervise.mu.Lock()
	defer s.supervise.mu.Unlock()
	for _, g := range s.supervise.pending {
		if g.Todo == todoID && g.Kind == sigMergeTrainTurn {
			return g, true
		}
	}
	return superviseSignal{}, false
}

func TestTodosV2MergeTrainEndpointSnapshotAndScope(t *testing.T) {
	e := newTodoEnv(t, nil)
	s := e.s
	ctx := context.Background()
	setSettings(t, s, func(v *Settings) { v.Main = "conv1" })
	setTodosV2Enabled(t, s, false)
	e.sessions("server", scopeListed()...)

	now := time.Now().UTC()

	// Hidden todo originates from health conversation "h0"; visible todo originates from "conv1".
	hiddenTodo, err := s.createTodo(ctx, "Private health PR", "Hidden from extensions.", "h0", "")
	if err != nil {
		t.Fatal(err)
	}
	s.superviseTodo(ctx, hiddenTodo.ID, "h0", []string{"Merged."}, 0)
	s.setTaskStage(ctx, hiddenTodo.ID, "review", "https://github.com/example/scoped-repo/pull/10")
	hiddenTodo = todoNow(s, hiddenTodo.ID)

	visibleTodo, err := s.createTodo(ctx, "Public work PR", "Visible to extensions.", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	s.superviseTodo(ctx, visibleTodo.ID, "conv1", []string{"Merged."}, 0)
	s.setTaskStage(ctx, visibleTodo.ID, "review", "https://github.com/example/scoped-repo/pull/11")
	visibleTodo = todoNow(s, visibleTodo.ID)

	if err := s.applyPRStatus(ctx, hiddenTodo, TodoPRStatus{
		URL: hiddenTodo.PRURL, State: "open", HeadOID: "priv-1", Review: "approved", Checks: "pending", CheckedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.applyPRStatus(ctx, visibleTodo, TodoPRStatus{
		URL: visibleTodo.PRURL, State: "open", HeadOID: "pub-1", Conflicts: true, Review: "required", Checks: "success", CheckedAt: now.Add(time.Second),
	}); err != nil {
		t.Fatal(err)
	}

	// Full role sees both head and queued follower plus ahead_pr_url.
	wFull := getMergeTrainHTTP(t, s, "full")
	if wFull.Code != http.StatusOK {
		t.Fatalf("full role GET /api/v1/todos/mergetrain: code=%d body=%s", wFull.Code, wFull.Body.String())
	}
	var fullResp assistantwire.MergeTrainSnapshot
	if err := json.Unmarshal(wFull.Body.Bytes(), &fullResp); err != nil {
		t.Fatalf("unmarshal full response: %v", err)
	}
	if len(fullResp.Repos) != 1 || fullResp.Repos[0].Head == nil || fullResp.Repos[0].Head.TodoID.String() != hiddenTodo.ID {
		t.Fatalf("full role repos = %+v", fullResp.Repos)
	}
	if len(fullResp.Repos[0].Queue) != 1 || fullResp.Repos[0].Queue[0].TodoID.String() != visibleTodo.ID || fullResp.Repos[0].Queue[0].Position != 2 {
		t.Fatalf("full role queue = %+v", fullResp.Repos[0].Queue)
	}
	if item := fullResp.Repos[0].Queue[0]; !item.Conflicts || item.HeadOID != "pub-1" || !item.CheckedAt.Equal(now.Add(time.Second)) {
		t.Fatalf("PR conflict observation = %+v", item)
	}
	if badge := fullResp.ByTodo[assistantwire.TaskID(visibleTodo.ID)]; badge.Position != 2 || badge.AheadPRURL != hiddenTodo.PRURL || badge.State != assistantwire.MergeTrainQueued {
		t.Fatalf("full role by_todo[visible] = %+v", badge)
	}

	// Extension role must NOT see the hidden todo or its PR URL anywhere in repos or by_todo.
	wExt := getMergeTrainHTTP(t, s, roleExtension)
	if wExt.Code != http.StatusOK {
		t.Fatalf("extension role GET /api/v1/todos/mergetrain: code=%d body=%s", wExt.Code, wExt.Body.String())
	}
	noneOf(t, "extension GET /api/v1/todos/mergetrain", wExt.Body.Bytes(), hiddenTodo.ID, hiddenTodo.PRURL)
	var extResp assistantwire.MergeTrainSnapshot
	if err := json.Unmarshal(wExt.Body.Bytes(), &extResp); err != nil {
		t.Fatalf("unmarshal extension response: %v", err)
	}
	if len(extResp.Repos) != 1 || extResp.Repos[0].Head != nil {
		t.Fatalf("extension role should not see hidden head: %+v", extResp.Repos)
	}
	if len(extResp.Repos[0].Queue) != 1 || extResp.Repos[0].Queue[0].TodoID.String() != visibleTodo.ID || extResp.Repos[0].Queue[0].Position != 2 {
		t.Fatalf("extension role queue = %+v", extResp.Repos[0].Queue)
	}
	if _, leaked := extResp.ByTodo[assistantwire.TaskID(hiddenTodo.ID)]; leaked {
		t.Fatalf("extension role by_todo leaked hidden todo %s", hiddenTodo.ID)
	}
	if badge := extResp.ByTodo[assistantwire.TaskID(visibleTodo.ID)]; badge.Position != 2 || badge.AheadPRURL != "" {
		t.Fatalf("extension role by_todo[visible] leaked ahead_pr_url or wrong position: %+v", badge)
	}
}
