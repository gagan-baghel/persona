package voice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
)

// TestOpenTodosDualPathMerge pins the W2-S4 dual-domain read: Core owner_rows
// tasks and personal-todos items merge by ID, schedule_only overlaps collapse,
// asks become waiting, and closed rows stay out.
func TestOpenTodosDualPathMerge(t *testing.T) {
	var gotInclude string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tasks":
			gotInclude = r.URL.Query().Get("include")
			w.Header().Set(ext.TaskOwnerRowsHeader, "1")
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{
				{"id": "task_1", "title": "Core work", "updated_at": time.Now()},
				{"id": "todo_ask_7", "title": "Approve plan", "ask_pending": true},
				{"id": "task_done", "title": "Finished", "done_at": time.Now()},
				{"id": "shared_1", "title": "Both domains", "due_at": time.Now()},
				{"id": "sch_1", "title": "Scheduled task"},
			}})
		case "/api/v1/modules/personal-todos/items":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{
				{"id": "personal_1", "title": "Buy milk"},
				{"id": "shared_1", "title": "Both domains", "section": "home"},
				{"id": "sch_1", "title": "Scheduled task", "schedule_only": true},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	h := newHubClient(srv.URL, "t")
	rows, err := h.openTodos(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if gotInclude != "owner_rows" {
		t.Fatalf("include=%q, want owner_rows", gotInclude)
	}
	byID := map[string]todoRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	for _, id := range []string{"task_1", "todo_ask_7", "personal_1", "shared_1", "sch_1"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing merged row %s", id)
		}
	}
	if _, ok := byID["task_done"]; ok {
		t.Error("done row must be filtered from open todos")
	}
	if len(rows) != len(byID) {
		t.Errorf("duplicate IDs after merge: %d rows, %d unique", len(rows), len(byID))
	}
	if byID["todo_ask_7"].Ask == nil {
		t.Error("ask row must be marked waiting")
	}
}

// TestOpenTodosPersonalModuleOffDegradesToTasks: the personal-todos route is
// absent before its handler (plain 404), so voice keeps the Core task rows.
func TestOpenTodosPersonalModuleOffDegradesToTasks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tasks":
			w.Header().Set(ext.TaskOwnerRowsHeader, "1")
			_ = json.NewEncoder(w).Encode(map[string]any{"tasks": []map[string]any{{"id": "t1", "title": "Core"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	rows, err := newHubClient(srv.URL, "t").openTodos(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "t1" {
		t.Fatalf("want tasks-only row, got %+v", rows)
	}
}

// TestOpenTodosNFallback covers the strict pre-handler fallback to /todos:
// absent /tasks, the contracts 409 gate, and a 200 without the marker.
func TestOpenTodosNFallback(t *testing.T) {
	for _, tc := range []struct {
		name        string
		tasksStatus int
		tasksBody   string
		marker      bool
	}{
		{"tasks_route_absent", http.StatusNotFound, "404 page not found\n", false},
		{"contracts_gate", http.StatusConflict, `{"code":"tasks_contracts_unavailable","error":"unavailable"}`, false},
		{"marker_absent", http.StatusOK, `{"tasks":[{"id":"old","title":"Old"}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calledLegacy bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/tasks":
					if tc.marker {
						w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					}
					w.WriteHeader(tc.tasksStatus)
					_, _ = w.Write([]byte(tc.tasksBody))
				case "/api/v1/todos":
					calledLegacy = true
					_ = json.NewEncoder(w).Encode(map[string]any{"todos": []map[string]any{
						{"id": "legacy_1", "title": "Legacy open"},
						{"id": "legacy_done", "title": "Done", "done_at": time.Now()},
						{"id": "legacy_ask", "title": "Ask", "ask": map[string]any{}},
					}})
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			rows, err := newHubClient(srv.URL, "t").openTodos(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !calledLegacy {
				t.Fatal("expected strict fallback to /todos")
			}
			if len(rows) != 2 {
				t.Fatalf("want 2 open legacy rows, got %+v", rows)
			}
			var ask *todoRow
			for i := range rows {
				if rows[i].ID == "legacy_ask" {
					ask = &rows[i]
				}
			}
			if ask == nil || ask.Ask == nil {
				t.Fatalf("legacy ask row not waiting: %+v", rows)
			}
		})
	}
}

// TestOpenTodosBusiness404DoesNotFallback guards the strict predicate: a JSON
// business 404 with a non-standard code must not trigger the legacy fallback.
func TestOpenTodosBusiness404DoesNotFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"task_not_found","error":"task is gone"}`))
			return
		}
		t.Errorf("legacy /todos must not be called")
	}))
	t.Cleanup(srv.Close)
	_, err := newHubClient(srv.URL, "t").openTodos(t.Context())
	if err == nil || !strings.Contains(err.Error(), "task is gone") {
		t.Fatalf("want business error surfaced, got %v", err)
	}
}
