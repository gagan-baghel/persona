package weeklyreview

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
)

func dualTestService(t *testing.T, handler http.HandlerFunc) *service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := ext.NewHubHTTPClient(srv.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	return &service{runState: &runState{client: client}}
}

func writeDualJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatal(err)
	}
}

// TestTodosDualPathMerge pins the weekly-review W2-S4 read: owner_rows tasks
// and personal items merge by ID, schedule_only overlap collapses, and the
// weekly todo projection carries closed/cancelled state.
func TestTodosDualPathMerge(t *testing.T) {
	var gotInclude string
	svc := dualTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tasks":
			gotInclude = r.URL.Query().Get("include")
			w.Header().Set(ext.TaskOwnerRowsHeader, "1")
			writeDualJSON(t, w, map[string]any{"tasks": []map[string]any{
				{"id": "task_1", "title": "Core", "project": "p", "updated_at": time.Now()},
				{"id": "todo_ask_2", "title": "Ask", "ask_pending": true, "updated_at": time.Now()},
				{"id": "done_1", "title": "Done", "done_at": time.Now()},
				{"id": "shared_1", "title": "Task", "updated_at": time.Now()},
				{"id": "sch_1", "title": "Scheduled", "updated_at": time.Now()},
			}})
		case "/api/v1/modules/personal-todos/items":
			writeDualJSON(t, w, map[string]any{"items": []map[string]any{
				{"id": "personal_1", "title": "Milk"},
				{"id": "shared_1", "section": "week"},
				{"id": "sch_1", "schedule_only": true},
			}})
		default:
			http.NotFound(w, r)
		}
	})
	rows, err := svc.todos(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if gotInclude != "owner_rows" {
		t.Fatalf("include=%q want owner_rows", gotInclude)
	}
	byID := map[string]todo{}
	for _, row := range rows {
		if _, dup := byID[row.ID]; dup {
			t.Fatalf("duplicate %s", row.ID)
		}
		byID[row.ID] = row
	}
	for _, id := range []string{"task_1", "todo_ask_2", "personal_1", "shared_1", "sch_1", "done_1"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	if byID["done_1"].Closed.IsZero() {
		t.Error("done task must map its closed time")
	}
}

// TestTodosPersonalModuleOffDegrades: a pre-handler absence on the personal
// route (plain 404/405) leaves the Core task set.
func TestTodosPersonalModuleOffDegrades(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			svc := dualTestService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/tasks":
					w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					writeDualJSON(t, w, map[string]any{"tasks": []map[string]any{{"id": "t1", "title": "Core"}}})
				case "/api/v1/modules/personal-todos/items":
					w.WriteHeader(status)
					_, _ = w.Write([]byte("no module\n"))
				default:
					http.NotFound(w, r)
				}
			})
			rows, err := svc.todos(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].ID != "t1" {
				t.Fatalf("want tasks-only t1, got %+v", rows)
			}
		})
	}
}

// TestTodosNFallback covers the strict legacy fallback triggers and asserts the
// complete /todos ledger is used (including its incompleteness guard).
func TestTodosNFallback(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		marker bool
	}{
		{"route_404", http.StatusNotFound, "404 page not found\n", false},
		{"contracts_gate", http.StatusConflict, `{"code":"tasks_contracts_unavailable","error":"x"}`, false},
		{"marker_absent", http.StatusOK, `{"tasks":[{"id":"new"}]}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			legacyCalled := false
			svc := dualTestService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/tasks":
					if tc.marker {
						w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				case "/api/v1/todos":
					legacyCalled = true
					writeDualJSON(t, w, map[string]any{"todos": []map[string]any{{"id": "legacy_1", "title": "Old"}}})
				default:
					http.NotFound(w, r)
				}
			})
			rows, err := svc.todos(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !legacyCalled {
				t.Fatal("expected /todos fallback")
			}
			if len(rows) != 1 || rows[0].ID != "legacy_1" {
				t.Fatalf("want legacy row, got %+v", rows)
			}
		})
	}
}

// TestTodosLegacyIncompleteGuard: a paged/partial /todos answer is not treated
// as a complete ledger.
func TestTodosLegacyIncompleteGuard(t *testing.T) {
	svc := dualTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/tasks":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("404 page not found\n"))
		case "/api/v1/todos":
			writeDualJSON(t, w, map[string]any{"todos": []any{}, "has_more": true})
		default:
			http.NotFound(w, r)
		}
	})
	if _, err := svc.todos(t.Context()); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("want incomplete ledger error, got %v", err)
	}
}

// TestTodosBusiness404DoesNotFallback guards the strict predicate.
func TestTodosBusiness404DoesNotFallback(t *testing.T) {
	svc := dualTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/tasks" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"task_not_found","error":"gone"}`))
			return
		}
		t.Errorf("legacy /todos must not be called")
	})
	if _, err := svc.todos(t.Context()); err == nil || !strings.Contains(err.Error(), "gone") {
		t.Fatalf("want business error, got %v", err)
	}
}
