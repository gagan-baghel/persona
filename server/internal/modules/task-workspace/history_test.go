package taskworkspace

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestTaskWorkspaceHistoryQuery(t *testing.T) {
	h := &testHost{mux: http.NewServeMux()}
	if err := (Module{}).Register(h); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, params string
		query        modapi.WorkspaceHistoryQuery
		status       int
	}{
		{name: "defaults", query: modapi.WorkspaceHistoryQuery{Status: modapi.WorkspaceHistoryDone, Limit: 20}, status: 200},
		{name: "empty status", params: "?status=", query: modapi.WorkspaceHistoryQuery{Status: modapi.WorkspaceHistoryDone, Limit: 20}, status: 200},
		{name: "filters", params: "?status=cancelled&direction=__uncategorized__&repository=repo_web,+repo_api+&repository=repo_web,repo_docs&repository=,&q=+Review+&limit=100",
			query: modapi.WorkspaceHistoryQuery{Status: modapi.WorkspaceHistoryCancelled, Direction: "__uncategorized__",
				Repositories: []modapi.WorkspaceRepositoryID{"repo_web", "repo_api", "repo_docs"}, Search: "Review", Limit: 100}, status: 200},
		{name: "open status", params: "?status=working", status: 400},
		{name: "alternate spelling", params: "?status=canceled", status: 400},
		{name: "empty limit", params: "?limit=", status: 400},
		{name: "zero limit", params: "?limit=0", status: 400},
		{name: "negative limit", params: "?limit=-1", status: 400},
		{name: "oversized limit", params: "?limit=101", status: 400},
		{name: "fractional limit", params: "?limit=1.5", status: 400},
		{name: "invalid query escape", params: "?limit=%xx", status: 400},
		{name: "empty cursor", params: "?cursor=", status: 400},
		{name: "invalid base64", params: "?cursor=%21", status: 400},
		{name: "invalid cursor time", params: "?cursor=" + base64.RawURLEncoding.EncodeToString([]byte("now\ntodo_release")), status: 400},
		{name: "missing cursor ID", params: "?cursor=" + base64.RawURLEncoding.EncodeToString([]byte("2026-12-05T03:24:50Z\n")), status: 400},
		{name: "unavailable", query: modapi.WorkspaceHistoryQuery{Status: modapi.WorkspaceHistoryDone, Limit: 20}, status: 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.todos.history = func(query modapi.WorkspaceHistoryQuery) (modapi.WorkspaceHistoryPage, bool, error) {
				if tc.status == http.StatusBadRequest || !reflect.DeepEqual(query, tc.query) {
					t.Fatalf("ledger query = %+v, want %+v", query, tc.query)
				}
				if tc.status == http.StatusServiceUnavailable {
					return modapi.WorkspaceHistoryPage{}, false, errors.New("ledger unavailable")
				}
				return modapi.WorkspaceHistoryPage{Items: []modapi.WorkspaceHistoryItem{}}, false, nil
			}
			w := getWorkspaceHistory(h, tc.params)
			if w.Code != tc.status {
				t.Fatalf("history = %d %s, want status %d", w.Code, w.Body, tc.status)
			}
			if w.Code == http.StatusOK && (w.Header().Get("Content-Type") != "application/json" ||
				strings.TrimSpace(w.Body.String()) != `{"items":[],"total_count":0}`) {
				t.Fatalf("empty history response = %q %s", w.Header().Get("Content-Type"), w.Body)
			}
		})
	}
}

func TestTaskWorkspaceHistoryCursorRoundTrip(t *testing.T) {
	h := &testHost{mux: http.NewServeMux()}
	if err := (Module{}).Register(h); err != nil {
		t.Fatal(err)
	}
	last := modapi.WorkspaceHistoryPosition{UpdatedAt: time.Date(2026, 12, 5, 3, 24, 50, 12345, time.UTC), ID: "todo_delivery"}
	h.todos.history = func(q modapi.WorkspaceHistoryQuery) (modapi.WorkspaceHistoryPage, bool, error) {
		page := modapi.WorkspaceHistoryPage{Items: []modapi.WorkspaceHistoryItem{{ID: last.ID, UpdatedAt: last.UpdatedAt}}, TotalCount: 2}
		return page, true, nil
	}
	w := getWorkspaceHistory(h, "?limit=1")
	var first modapi.WorkspaceHistoryPage
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &first) != nil || first.NextCursor == "" {
		t.Fatalf("first page = %d %s", w.Code, w.Body)
	}
	h.todos.history = func(q modapi.WorkspaceHistoryQuery) (modapi.WorkspaceHistoryPage, bool, error) {
		if q.After != last || q.Limit != 1 {
			t.Fatalf("continuation query = %+v, want position %+v and limit 1", q, last)
		}
		page := modapi.WorkspaceHistoryPage{Items: []modapi.WorkspaceHistoryItem{{ID: "todo_earlier", UpdatedAt: last.UpdatedAt.Add(-time.Second)}}, TotalCount: 2}
		return page, false, nil
	}
	w = getWorkspaceHistory(h, "?limit=1&cursor="+first.NextCursor)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "next_cursor") {
		t.Fatalf("last page = %d %s", w.Code, w.Body)
	}
}

func getWorkspaceHistory(h *testHost, params string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, modapi.TaskWorkspacePath+"/history"+params, nil)
	r.Header.Set("X-Persona-Role", "full")
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	return w
}
