package categories

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fakeTodo is a to-do as the fake's book holds it.
type fakeTodo struct {
	concern bool
	signals todocategory.Signals
}

func (t fakeTodo) Concern() bool { return t.concern }

func (t fakeTodo) Signals(context.Context) (todocategory.Signals, error) { return t.signals, nil }

// fakeHost is the component's Host in its tests: the platform's fake (the settings store and the routes the component
// serves), a to-do book of its own, and how often the categories said they changed.
type fakeHost struct {
	*platformtest.FakeBase
	mu      sync.Mutex
	todos   map[string]fakeTodo
	changed int
	loadErr error // EnsureTodosLoaded's answer
}

func (h *fakeHost) CategoriesChanged() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changed++
}

func (h *fakeHost) EnsureTodosLoaded(context.Context) error { return h.loadErr }

func (h *fakeHost) Models() *models.Component { return models.New(nil) }

func (h *fakeHost) TodoNow(id string) (Todo, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.todos[id]
	if !ok {
		return nil, false
	}
	return t, true
}

// put files a to-do titled title in the fake's book.
func (h *fakeHost) put(id, title string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.todos[id] = fakeTodo{signals: todocategory.NewSignals(title, "", "manual", nil, false)}
}

func (h *fakeHost) changes() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.changed
}

// newFake is the component on a fake Host with its routes served there.
func newFake(t *testing.T) (*Component, *fakeHost) {
	t.Helper()
	h := &fakeHost{FakeBase: platformtest.NewBase(t), todos: map[string]fakeTodo{}}
	c := New(h)
	c.Routes()
	return c, h
}

// do is a request to the routes the component served, as the hub relays it from a full device unless role says
// otherwise.
func (h *fakeHost) do(method, path, body, role string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	for _, p := range h.Patterns() {
		mux.HandleFunc(p, h.Route(p))
	}
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

// must is a request that has to answer 200, decoded into a T.
func must[T any](t *testing.T, h *fakeHost, method, path string, body any) T {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := h.do(method, path, string(raw), "")
	if w.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return out
}

// save replaces the catalog through the route.
func save(t *testing.T, h *fakeHost, cfg assistantwire.TodoCategorySettings) assistantwire.TodoCategorySettings {
	t.Helper()
	return must[assistantwire.TodoCategorySettings](t, h, http.MethodPut, "/api/v1/todos/categories", cfg)
}

// queueIdle says whether no model call is queued or running.
func queueIdle(c *Component) bool {
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	return c.categories.running == nil && len(c.categories.pending) == 0
}

// assignment is to-do id's category as the lists show it.
func assignment(t *testing.T, c *Component, id string) assistantwire.TodoCategoryAssignment {
	t.Helper()
	rows, ok := c.Projection(t.Context(), []string{id})
	if !ok {
		t.Fatalf("the assignment of %s could not be read", id)
	}
	return rows[id]
}

// durableStore is a store with assignments of its own, as the manager's database keeps them: a manual choice is only
// replaced by another, and a model's result lands only for the attempt staged last.
type durableStore struct {
	*platformtest.MemStore
	mu       sync.Mutex
	rows     map[string]assistantwire.TodoCategoryAssignment
	staged   map[string]string // the to-do's current attempt
	finished []string          // "<id> <attempt> <category> <revision>" of each finish asked
	readErr  error
}

// newDurableStore is the fake's store from now on, keeping the settings it had.
func newDurableStore(h *fakeHost) *durableStore {
	st := &durableStore{MemStore: h.MemStore(), rows: map[string]assistantwire.TodoCategoryAssignment{}, staged: map[string]string{}}
	h.SetStore(st)
	return st
}

func (st *durableStore) TodoCategoryAssignments(_ context.Context, ids []string) (map[string]assistantwire.TodoCategoryAssignment, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.readErr != nil {
		return nil, st.readErr
	}
	out := map[string]assistantwire.TodoCategoryAssignment{}
	for _, id := range ids {
		if a, ok := st.rows[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}

func (st *durableStore) SetTodoCategory(_ context.Context, id string, a assistantwire.TodoCategoryAssignment) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	old := st.rows[id]
	if old == a || old.CategorySource == assistantwire.TodoCategoryManual && a.CategorySource != assistantwire.TodoCategoryManual {
		return false, nil
	}
	if a.CategorySource == "" {
		delete(st.rows, id)
	} else {
		st.rows[id] = a
	}
	delete(st.staged, id)
	return true, nil
}

func (st *durableStore) StageTodoCategoryAI(_ context.Context, id, attempt string) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.rows[id].CategorySource == assistantwire.TodoCategoryManual {
		return false, nil
	}
	st.staged[id] = attempt
	return true, nil
}

func (st *durableStore) FinishTodoCategoryAI(_ context.Context, id, attempt string, category assistantwire.TodoCategoryID, revision int64) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.finished = append(st.finished, strings.Join([]string{id, attempt, string(category), strconv.FormatInt(revision, 10)}, " "))
	if st.staged[id] != attempt {
		return false, nil
	}
	delete(st.staged, id)
	st.rows[id] = assistantwire.TodoCategoryAssignment{CategoryID: category, CategorySource: assistantwire.TodoCategoryByAI}
	return true, nil
}
