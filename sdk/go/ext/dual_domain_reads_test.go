package ext

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestListTasksQueryAndDecode(t *testing.T) {
	now := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tasks": []map[string]any{{
				"id":            "task_1",
				"manager":       "assistant",
				"title":         "Ship W2-S4",
				"phase":         "in_progress",
				"created_at":    now,
				"updated_at":    now,
				"ask_pending":   true,
				"due_at":        now.Add(24 * time.Hour),
				"project":       "core",
				"role_pipeline": map[string]any{"stage": "review"},
			}},
			"counts":      map[string]any{"open": 1, "closed": 0, "needs_you": 1},
			"next_cursor": "cur_9",
		})
	}))
	defer srv.Close()
	c, err := NewHubHTTPClient(srv.URL, "pext_fixture")
	if err != nil {
		t.Fatal(err)
	}

	res, err := c.ListTasks(context.Background(), ListTasksOptions{
		Filter: TaskListFilterNeedsYou, Query: "W2", Limit: 50, Cursor: "cur_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "cursor=cur_1&filter=needs_you&limit=50&q=W2" {
		t.Fatalf("query = %q", gotQuery)
	}
	if len(res.Tasks) != 1 {
		t.Fatalf("tasks = %d", len(res.Tasks))
	}
	tk := res.Tasks[0]
	if tk.ID != "task_1" || tk.Title != "Ship W2-S4" || tk.Phase != "in_progress" || !tk.AskPending {
		t.Fatalf("task decoded wrong: %+v", tk)
	}
	if tk.DueAt.IsZero() || !tk.DueAt.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("due_at = %v", tk.DueAt)
	}
	if string(tk.RolePipeline) != `{"stage":"review"}` {
		t.Fatalf("role_pipeline raw = %s", tk.RolePipeline)
	}
	if res.NextCursor != "cur_9" || res.Counts.Open != 1 || res.Counts.NeedsYou != 1 {
		t.Fatalf("envelope wrong: %+v", res)
	}
}

func TestListTasksEmptyOptionsSendsNoQuery(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tasks":[],"counts":{}}`))
	}))
	defer srv.Close()
	c, _ := NewHubHTTPClient(srv.URL, "pext_fixture")
	if _, err := c.ListTasks(context.Background(), ListTasksOptions{}); err != nil {
		t.Fatal(err)
	}
	if gotQuery != "" {
		t.Fatalf("empty options must omit query, got %q", gotQuery)
	}
}

func TestListTasksRejectsNegativeLimit(t *testing.T) {
	c, _ := NewHubHTTPClient("http://127.0.0.1:1", "pext_fixture")
	if _, err := c.ListTasks(context.Background(), ListTasksOptions{Limit: -1}); err == nil {
		t.Fatal("expected negative limit error")
	}
}

func TestListPersonalTodoItemsDecode(t *testing.T) {
	due := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/modules/personal-todos/items" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{{
				"id":            "pt_1",
				"title":         "Buy milk",
				"created_at":    due,
				"updated_at":    due,
				"due_date":      "2026-12-20",
				"schedule_only": false,
				"section":       "errands",
				"priority":      "high",
				"checklist":     []map[string]any{{"text": "oat", "done": false}},
			}},
			"due": map[string]any{"date": "2026-12-20"},
		})
	}))
	defer srv.Close()
	c, _ := NewHubHTTPClient(srv.URL, "pext_fixture")
	res, err := c.ListPersonalTodoItems(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %d", len(res.Items))
	}
	it := res.Items[0]
	if it.ID != "pt_1" || it.Title != "Buy milk" || it.DueDate != "2026-12-20" || it.Section != "errands" || it.Priority != "high" {
		t.Fatalf("item wrong: %+v", it)
	}
	if len(it.Checklist) == 0 {
		t.Fatal("checklist raw should be preserved")
	}
	if len(res.Due) == 0 {
		t.Fatal("due envelope raw should be preserved")
	}
}

func TestListPersonalTodoItemsModuleAbsentIsStrictError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"Not Found","code":"not_found","retryable":false}`))
	}))
	defer srv.Close()
	c, _ := NewHubHTTPClient(srv.URL, "pext_fixture")
	_, err := c.ListPersonalTodoItems(context.Background())
	if !IsPreHandlerRouteAbsent(err) {
		t.Fatalf("expected strict route absence, got %v", err)
	}
}
