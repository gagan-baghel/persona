package personaltodos

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestCalendarProjectsCivilDaysAndOrdersRepeatedHours(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) modapi.PersonalTodoTime {
		t.Helper()
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return modapi.PersonalTodoTimeOf(&v)
	}
	first := at("2026-11-01T01:30:00-04:00")
	second := at("2026-11-01T01:30:00-05:00")
	rows := []modapi.PersonalTodo{
		{ID: "second", DueAt: second, RemindAt: second, RemindedAt: second},
		{ID: "previous-local-day", DueAt: at("2026-11-01T03:59:59Z")},
		{ID: "all-day", DueDate: "2026-11-01"},
		{ID: "done", DueDate: "2026-11-01", DoneAt: first, RemindAt: first},
		{ID: "first", DueAt: first, RemindAt: first},
		{ID: "end-exclusive", DueDate: "2026-11-02"},
		{ID: "undated"},
	}
	got := calendarEntries(rows, loc, "2026-11-01", "2026-11-02", false)
	ids := func(entries []calendarEntry) []modapi.PersonalTodoID {
		out := make([]modapi.PersonalTodoID, len(entries))
		for i, entry := range entries {
			out[i] = entry.ID
		}
		return out
	}
	if !slices.Equal(ids(got), []modapi.PersonalTodoID{"all-day", "first", "second"}) {
		t.Fatalf("calendar entries: %+v", got)
	}
	if !got[0].AllDay || !got[0].DueAt.IsZero() || got[0].Day != "2026-11-01" ||
		got[1].AllDay || !got[1].Reminding || got[2].Reminding {
		t.Fatalf("incorrect calendar shape: %+v", got)
	}
	withDone := calendarEntries(rows, loc, "2026-11-01", "2026-11-02", true)
	if !slices.Equal(ids(withDone), []modapi.PersonalTodoID{"all-day", "done", "first", "second"}) ||
		!withDone[1].Done || withDone[1].Reminding {
		t.Fatalf("calendar with completed items: %+v", withDone)
	}
}

// GET /calendar leaves out a task with a schedule (schedule_only: task_plan's supervision deadline, say), as
// GET /items does, done or not; a personal to-do due at the same moment or on the same day is on it.
func TestCalendarRouteLeavesOutTasksWithASchedule(t *testing.T) {
	due := parseTime(t, "2026-12-14T15:00:00Z")
	at := modapi.PersonalTodoTimeOf(&due)
	port := listPort{loc: time.UTC, items: []modapi.PersonalTodo{
		{ID: "task-timed", DueAt: at, ScheduleOnly: true},
		{ID: "task-all-day", DueDate: "2026-12-14", ScheduleOnly: true},
		{ID: "task-done", DueDate: "2026-12-14", DoneAt: at, ScheduleOnly: true},
		{ID: "personal-timed", DueAt: at},
		{ID: "personal-all-day", DueDate: "2026-12-14"},
	}}
	w := httptest.NewRecorder()
	service{port: port}.calendar(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet,
		"/calendar?from=2026-12-14&to=2026-12-15&show_done=true", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var got struct {
		Entries []struct {
			ID modapi.PersonalTodoID `json:"id"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	ids := make([]modapi.PersonalTodoID, len(got.Entries))
	for i, entry := range got.Entries {
		ids[i] = entry.ID
	}
	if !slices.Equal(ids, []modapi.PersonalTodoID{"personal-all-day", "personal-timed"}) ||
		strings.Contains(w.Body.String(), "schedule_only") {
		t.Fatalf("calendar %s", w.Body)
	}
}

func TestPersonalRequestBodiesRejectTrailingDataAndTaskFields(t *testing.T) {
	for _, body := range []string{`{"title":"A note","agent":"example"}`, `{"title":"A note"} {}`} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPatch, "/items/todo_example", strings.NewReader(body))
		// A nil port is enough here because these requests must fail at decoding.
		service{}.edit(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("patch body %s: %d %s", body, w.Code, w.Body)
		}
	}
	r := httptest.NewRequest(http.MethodPatch, "/items/todo_example", strings.NewReader(`{"due_at":null}`))
	var edit modapi.PersonalTodoEdit
	if err := decodeBody(httptest.NewRecorder(), r, &edit); err != nil || edit.DueAt.IsZero() || !edit.RemindAt.IsZero() {
		t.Fatalf("decode must preserve explicit null vs omission: %+v, %v", edit, err)
	}
}

func TestManifestDeclaresTheChecklistRoutesAndTools(t *testing.T) {
	info := Module{}.Info()
	if !info.DefaultOff() || info.Feature != "module."+info.ID || len(info.Needs)+len(info.Wants) != 0 {
		t.Fatalf("manifest: %+v", info)
	}
	port := &spyPersonalPort{}
	wired := &manifestHost{mux: http.NewServeMux(), todos: stubTodoPort{personal: port}}
	if err := (Module{}).Register(wired); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.HubRoutes, wired.routes) || !slices.Equal(info.MCPTools, wired.tools) {
		t.Fatalf("registered routes %v and tools %v differ from manifest %+v", wired.routes, wired.tools, info)
	}

	h := &manifestHost{mux: http.NewServeMux()}
	if err := (Module{}).Register(h); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(info.HubRoutes, h.routes) || !slices.Equal(info.MCPTools, h.tools) {
		t.Fatalf("without runtime port: routes=%v tools=%v", h.routes, h.tools)
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, modapi.PersonalTodosPath+"/items", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("module without the runtime port: %d %s", w.Code, w.Body)
	}
}

type manifestHost struct {
	modapi.Host
	mux      *http.ServeMux
	todos    modapi.TodoPort
	routes   []string
	tools    []string
	mcpTools []modapi.MCPTool
}

func (h *manifestHost) Logf(string, ...any)    {}
func (h *manifestHost) Todos() modapi.TodoPort { return h.todos }
func (h *manifestHost) AddHubRoute(pattern string, serve http.HandlerFunc) error {
	h.routes = append(h.routes, pattern)
	h.mux.HandleFunc(pattern, serve)
	return nil
}
func (h *manifestHost) AddMCPTool(tool modapi.MCPTool) error {
	h.tools = append(h.tools, tool.Name)
	h.mcpTools = append(h.mcpTools, tool)
	return nil
}
