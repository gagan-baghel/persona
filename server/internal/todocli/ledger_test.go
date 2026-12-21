package todocli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
)

func newLedgerTestClient(t *testing.T, srv *httptest.Server) *hubclient.Client {
	t.Helper()
	base, err := hubclient.BaseURL(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return hubclient.New(base, "test-token", i18n.En, 5*time.Second)
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		t.Fatal(err)
	}
}

// TestOwnerLedgerDualMerge pins the normal W2-S4 aggregation: owner_rows tasks
// and personal items merge by ID, overlapping rows collapse, and the mapped CLI
// shape carries the reconciled fields.
func TestOwnerLedgerDualMerge(t *testing.T) {
	var taskQuery, itemQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case tasksPath:
			taskQuery = r.URL.Query()
			w.Header().Set(ext.TaskOwnerRowsHeader, "1")
			writeJSON(t, w, map[string]any{"tasks": []map[string]any{
				{
					"id": "task_1", "manager": "mgr-a", "title": "Core work", "project": "proj",
					"effective_direction_id": "dir-1", "effective_direction_name": "Home",
					"updated_at": "2026-12-19T10:00:00Z",
				},
				{"id": "todo_ask_9", "title": "Approve", "ask_pending": true},
				{"id": "shared_1", "title": "Task title", "due_at": "2026-12-20T09:00:00Z"},
				{"id": "sch_1", "title": "Scheduled twin"},
			}})
		case personalItemsPath:
			itemQuery = r.URL.Query()
			writeJSON(t, w, map[string]any{"items": []map[string]any{
				{"id": "personal_1", "title": "Buy milk", "section": "today", "notes": "Oat"},
				{"id": "shared_1", "title": "Personal title", "section": "week", "notes": "Shared notes", "priority": "high"},
				{"id": "sch_1", "title": "Scheduled twin", "schedule_only": true},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	o := options{command: "ls"}
	rows, err := o.ownerLedger(t.Context(), newLedgerTestClient(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if taskQuery.Get("include") != "owner_rows" || taskQuery.Get("limit") != "200" {
		t.Fatalf("bad task query %v", taskQuery)
	}
	if taskQuery.Get("filter") != "active" {
		t.Fatalf("bounded ls must request active tasks, got filter=%q", taskQuery.Get("filter"))
	}
	if itemQuery == nil {
		t.Fatal("personal items route not called")
	}
	byID := map[string]todo{}
	for _, row := range rows {
		if _, dup := byID[row.ID]; dup {
			t.Fatalf("duplicate merged row %s", row.ID)
		}
		byID[row.ID] = row
	}
	for _, id := range []string{"task_1", "todo_ask_9", "personal_1", "shared_1", "sch_1"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
	if got := byID["task_1"]; got.Manager != "mgr-a" || got.Project != "proj" ||
		got.DirectionID != "dir-1" || got.Direction != "Home" {
		t.Errorf("task fields not mapped: %+v", got)
	}
	if got := byID["personal_1"]; got.View.Section != "today" || got.Notes != "Oat" {
		t.Errorf("personal fields not mapped: %+v", got)
	}
	shared := byID["shared_1"]
	if shared.Title != "Task title" {
		t.Errorf("task side must own title, got %q", shared.Title)
	}
	if shared.View.Section != "week" || shared.Notes != "Shared notes" {
		t.Errorf("personal checklist fields must fill the overlap: %+v", shared)
	}
}

// TestOwnerLedgerFullFetchHasNoActiveFilter: --all and ID resolution need the
// complete ledger, so the task request must not carry filter=active.
func TestOwnerLedgerFullFetchHasNoActiveFilter(t *testing.T) {
	for _, command := range []string{"ls-all", "show"} {
		t.Run(command, func(t *testing.T) {
			var filter string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tasksPath {
					filter = r.URL.Query().Get("filter")
					w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					writeJSON(t, w, map[string]any{"tasks": []any{}})
					return
				}
				if r.URL.Path == personalItemsPath {
					writeJSON(t, w, map[string]any{"items": []any{}})
					return
				}
				http.NotFound(w, r)
			}))
			t.Cleanup(srv.Close)
			o := options{command: "show"}
			if command == "ls-all" {
				o = options{command: "ls", all: true}
			}
			if _, err := o.ownerLedger(t.Context(), newLedgerTestClient(t, srv)); err != nil {
				t.Fatal(err)
			}
			if filter != "" {
				t.Fatalf("full ledger must not filter active, got %q", filter)
			}
		})
	}
}

// TestOwnerLedgerPersonalModuleOffDegrades: the optional personal module is
// absent before its handler on 404 or 405; Tasks-only rows still return.
func TestOwnerLedgerPersonalModuleOffDegrades(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusMethodNotAllowed} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case tasksPath:
					w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					writeJSON(t, w, map[string]any{"tasks": []map[string]any{{"id": "t1", "title": "Core"}}})
				case personalItemsPath:
					w.WriteHeader(status)
					_, _ = w.Write([]byte("not here\n"))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			rows, err := (options{command: "ls"}).ownerLedger(t.Context(), newLedgerTestClient(t, srv))
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0].ID != "t1" {
				t.Fatalf("want tasks-only t1, got %+v", rows)
			}
		})
	}
}

// TestOwnerLedgerStrictFallback covers every N-1 trigger: plain 404/405 on the
// Tasks twin, the contracts 409 gate, and a 200 that omits the marker.
func TestOwnerLedgerStrictFallback(t *testing.T) {
	cases := []struct {
		name        string
		status      int
		body        string
		marker      bool
		wantClosedQ string
	}{
		{"route_404", http.StatusNotFound, "404 page not found\n", false, "1"},
		{"route_405", http.StatusMethodNotAllowed, "Method Not Allowed\n", false, "1"},
		{"contracts_gate", http.StatusConflict, `{"code":"tasks_contracts_unavailable","error":"unavailable"}`, false, "1"},
		{"marker_absent", http.StatusOK, `{"tasks":[{"id":"new","title":"New"}]}`, false, "1"},
		{"all_mode_no_closed_limit", http.StatusNotFound, "404 page not found\n", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var legacyQuery url.Values
			var legacyCalled bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case tasksPath:
					if tc.marker {
						w.Header().Set(ext.TaskOwnerRowsHeader, "1")
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				case todosPath:
					legacyCalled = true
					legacyQuery = r.URL.Query()
					writeJSON(t, w, map[string]any{"todos": []map[string]any{
						{"id": "legacy_1", "title": "Legacy"},
					}})
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			o := options{command: "ls"}
			if tc.name == "all_mode_no_closed_limit" {
				o.all = true
			}
			rows, err := o.ownerLedger(t.Context(), newLedgerTestClient(t, srv))
			if err != nil {
				t.Fatal(err)
			}
			if !legacyCalled {
				t.Fatal("expected strict fallback to /todos")
			}
			if got := legacyQuery.Get("closed_limit"); got != tc.wantClosedQ {
				t.Fatalf("closed_limit=%q want %q", got, tc.wantClosedQ)
			}
			if len(rows) != 1 || rows[0].ID != "legacy_1" {
				t.Fatalf("want legacy row, got %+v", rows)
			}
		})
	}
}

// TestOwnerLedgerBusiness404DoesNotFallback guards the strict predicate: a JSON
// business 404 (non-standard code/text) is a real handler error and must not
// trigger the legacy ledger.
func TestOwnerLedgerBusiness404DoesNotFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == tasksPath {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"task_not_found","error":"task is gone"}`))
			return
		}
		t.Errorf("legacy /todos must not be called for a business 404")
	}))
	t.Cleanup(srv.Close)
	_, err := (options{command: "ls"}).ownerLedger(t.Context(), newLedgerTestClient(t, srv))
	if err == nil || !strings.Contains(err.Error(), "task is gone") {
		t.Fatalf("want surfaced business error, got %v", err)
	}
}

// TestShowUsesCanonicalRoundsEndpoint is the end-to-end pin: `show --rounds`
// pages /tasks/{id}/rounds, never the legacy timeline, when the twin serves.
func TestShowUsesCanonicalRoundsEndpoint(t *testing.T) {
	var timelineCalled bool
	setup(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == tasksPath:
			w.Header().Set(ext.TaskOwnerRowsHeader, "1")
			writeJSON(t, w, map[string]any{"tasks": []map[string]any{
				{"id": "todo_x", "manager": "assistant", "title": "X"},
			}})
		case r.URL.Path == personalItemsPath:
			writeJSON(t, w, map[string]any{"items": []any{}})
		case r.URL.Path == todosPath+"/todo_x":
			writeJSON(t, w, map[string]any{
				"todo":         map[string]any{"id": "todo_x", "title": "X"},
				"rounds_total": 3,
				"rounds":       []map[string]any{{"id": "old"}},
			})
		case r.URL.Path == todosPath+"/todo_x/decisions":
			writeJSON(t, w, map[string]any{"decisions": []any{}})
		case r.URL.Path == tasksPath+"/todo_x/rounds":
			writeJSON(t, w, map[string]any{"rounds": []map[string]any{
				{"id": "rnew", "entries": []map[string]any{{"text": "Canonical round"}}},
			}})
		case r.URL.Path == todosPath+"/todo_x/timeline":
			timelineCalled = true
			writeJSON(t, w, map[string]any{"rounds": []any{}})
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	var out strings.Builder
	if err := Run(t.Context(), []string{"show", "todo_x", "--rounds", "1"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Canonical round") || strings.Contains(out.String(), "old") {
		t.Fatalf("rounds output wrong: %q", out.String())
	}
	if timelineCalled {
		t.Fatal("show must read /tasks/{id}/rounds, not /todos/{id}/timeline")
	}
}

// TestOwnerLedgerPagesCursor pins keyset paging through next_cursor and the
// marker on every page.
func TestOwnerLedgerPagesCursor(t *testing.T) {
	var cursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != tasksPath {
			http.NotFound(w, r)
			return
		}
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		w.Header().Set(ext.TaskOwnerRowsHeader, "1")
		if r.URL.Query().Get("cursor") == "" {
			writeJSON(t, w, map[string]any{
				"tasks":       []map[string]any{{"id": "a"}},
				"next_cursor": "cur-2",
			})
			return
		}
		writeJSON(t, w, map[string]any{"tasks": []map[string]any{{"id": "b"}}})
	}))
	t.Cleanup(srv.Close)
	rows, err := (options{command: "show"}).ownerLedger(t.Context(), newLedgerTestClient(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" {
		t.Fatalf("paged rows wrong: %+v", rows)
	}
	if len(cursors) != 2 || cursors[0] != "" || cursors[1] != "cur-2" {
		t.Fatalf("cursor sequence wrong: %v", cursors)
	}
}

// TestRoundsPageCanonicalRoute pins the mandatory /tasks/{id}/rounds read and
// its strict timeline fallback.
func TestRoundsPageCanonicalRoute(t *testing.T) {
	t.Run("canonical", func(t *testing.T) {
		var timelineCalled bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case tasksPath + "/todo_x/rounds":
				if r.URL.Query().Get("limit") != "1" {
					t.Errorf("wrong limit %q", r.URL.Query().Get("limit"))
				}
				writeJSON(t, w, map[string]any{"rounds": []map[string]any{
					{"id": "r1", "entries": []map[string]any{{"text": "Canonical"}}},
				}})
			case todosPath + "/todo_x/timeline":
				timelineCalled = true
				writeJSON(t, w, map[string]any{"rounds": []any{}})
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		page, err := roundsPage(t.Context(), newLedgerTestClient(t, srv), "todo_x", url.Values{"limit": {"1"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Rounds) != 1 || page.Rounds[0].Entries[0].Text != "Canonical" {
			t.Fatalf("canonical rounds wrong: %+v", page.Rounds)
		}
		if timelineCalled {
			t.Fatal("timeline must not be used when rounds twin answers")
		}
	})

	t.Run("strict fallback to timeline", func(t *testing.T) {
		var roundsCalled, timelineCalled bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case tasksPath + "/todo_x/rounds":
				roundsCalled = true
				http.NotFound(w, r)
			case todosPath + "/todo_x/timeline":
				timelineCalled = true
				writeJSON(t, w, map[string]any{"rounds": []map[string]any{
					{"id": "old", "entries": []map[string]any{{"text": "Legacy"}}},
				}})
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		page, err := roundsPage(t.Context(), newLedgerTestClient(t, srv), "todo_x", url.Values{})
		if err != nil {
			t.Fatal(err)
		}
		if !roundsCalled || !timelineCalled || len(page.Rounds) != 1 || page.Rounds[0].Entries[0].Text != "Legacy" {
			t.Fatalf("fallback wrong: rounds=%v timeline=%v page=%+v", roundsCalled, timelineCalled, page)
		}
	})

	t.Run("business error does not fall back", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == tasksPath+"/todo_x/rounds" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"code":"task_not_found","error":"gone"}`))
				return
			}
			t.Errorf("timeline must not be called")
		}))
		t.Cleanup(srv.Close)
		_, err := roundsPage(t.Context(), newLedgerTestClient(t, srv), "todo_x", url.Values{})
		if err == nil || !strings.Contains(err.Error(), "gone") {
			t.Fatalf("want business error, got %v", err)
		}
	})
}
