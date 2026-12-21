package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
)

func TestTaskListProjectionCacheSharedAcrossFilters(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	database, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	store := &workspaceReadStore{Store: repositorystore.New(database)}
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": true}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC)
	closedAt := now.Add(-time.Hour)
	for _, row := range []db.TodoRow{
		{ID: "todo_cache_active", Title: "Active alpha task", ItemType: db.ItemTypeTask, CreatedAt: now, UpdatedAt: now},
		{ID: "todo_cache_closed", Title: "Closed beta task", ItemType: db.ItemTypeTask, CreatedAt: closedAt, UpdatedAt: closedAt, DoneAt: &closedAt},
	} {
		if err := store.CreateTodo(ctx, row); err != nil {
			t.Fatal(err)
		}
	}

	svc := assistant.New(assistant.Options{Hub: &inboxHub{}, Store: func() assistant.Store { return store }, Logf: t.Logf})
	do := func(method, target, body, ifNoneMatch string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set(w.RoleHeader, "full")
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		res := httptest.NewRecorder()
		svc.ServeHTTP(res, req)
		return res
	}

	seedBuilds := store.builds.Load()
	activeRes := do(http.MethodGet, "/api/v1/tasks?filter=active", "", "")
	if activeRes.Code != http.StatusOK {
		t.Fatalf("active = %d %s", activeRes.Code, activeRes.Body)
	}
	var activeList w.TaskList
	if err := json.Unmarshal(activeRes.Body.Bytes(), &activeList); err != nil || len(activeList.Tasks) != 1 || activeList.Tasks[0].ID != "todo_cache_active" {
		t.Fatalf("active list = %+v (err=%v)", activeList, err)
	}

	closedRes := do(http.MethodGet, "/api/v1/tasks?filter=closed", "", "")
	if closedRes.Code != http.StatusOK {
		t.Fatalf("closed = %d %s", closedRes.Code, closedRes.Body)
	}
	var closedList w.TaskList
	if err := json.Unmarshal(closedRes.Body.Bytes(), &closedList); err != nil || len(closedList.Tasks) != 1 || closedList.Tasks[0].ID != "todo_cache_closed" {
		t.Fatalf("closed list = %+v (err=%v)", closedList, err)
	}

	searchRes := do(http.MethodGet, "/api/v1/tasks?filter=active&q=alpha", "", "")
	if searchRes.Code != http.StatusOK {
		t.Fatalf("search = %d %s", searchRes.Code, searchRes.Body)
	}

	condRes := do(http.MethodGet, "/api/v1/tasks?filter=active", "", activeRes.Header().Get("ETag"))
	if condRes.Code != http.StatusNotModified {
		t.Fatalf("conditional active = %d, want 304", condRes.Code)
	}

	if got := store.builds.Load() - seedBuilds; got != 1 {
		t.Fatalf("4 unchanged task-list reads across filters built %d projections, want 1", got)
	}

	if createRes := do(http.MethodPost, "/api/v1/tasks", `{"title":"Active gamma task"}`, ""); createRes.Code != http.StatusCreated && createRes.Code != http.StatusOK {
		t.Fatalf("create task = %d %s", createRes.Code, createRes.Body)
	}
	beforeRefresh := store.builds.Load()
	afterRes := do(http.MethodGet, "/api/v1/tasks?filter=active", "", "")
	if afterRes.Code != http.StatusOK {
		t.Fatalf("after create = %d %s", afterRes.Code, afterRes.Body)
	}
	var afterList w.TaskList
	if err := json.Unmarshal(afterRes.Body.Bytes(), &afterList); err != nil || len(afterList.Tasks) != 2 {
		t.Fatalf("tasks after create = %+v (err=%v)", afterList, err)
	}
	if got := store.builds.Load() - beforeRefresh; got != 1 {
		t.Fatalf("builds after mutation = %d, want 1", got)
	}
}
