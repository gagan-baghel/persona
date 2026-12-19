package categories

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// The catalog starts empty, is saved only against its current revision, gives each new category an id and keeps the
// one it names; only a full device reads or writes it, one JSON object at a time.
func TestCatalogIsSavedAgainstItsRevision(t *testing.T) {
	c, h := newFake(t)
	initial := must[assistantwire.TodoCategorySettings](t, h, http.MethodGet, "/api/v1/todos/categories", nil)
	if initial.Revision != 0 || initial.Enabled || len(initial.Categories) != 0 || !c.NeverSaved() {
		t.Fatalf("initial catalog = %+v, never saved %v", initial, c.NeverSaved())
	}
	saved := save(t, h, assistantwire.TodoCategorySettings{Enabled: true, Categories: []assistantwire.TodoCategory{
		{Name: "Review"}, {Name: "Delivery"},
	}})
	id := regexp.MustCompile(`^cat_[0-9a-f]{16}$`)
	if saved.Revision != 1 || !id.MatchString(string(saved.Categories[0].ID)) || saved.Categories[0].ID == saved.Categories[1].ID {
		t.Fatalf("saved catalog = %+v", saved)
	}
	if c.NeverSaved() || h.changes() != 1 {
		t.Fatalf("after the save: never saved %v, %d changes", c.NeverSaved(), h.changes())
	}
	var stored assistantwire.TodoCategorySettings
	raw, ok := h.MemStore().Raw(db.TodoCategorySettingsKey)
	if !ok || json.Unmarshal(raw, &stored) != nil || stored.Revision != 1 || stored.Categories[1].ID != saved.Categories[1].ID {
		t.Fatalf("stored catalog = %s", raw)
	}
	renamed := saved
	renamed.Categories = []assistantwire.TodoCategory{saved.Categories[1], {ID: saved.Categories[0].ID, Name: "Code review"}}
	if got := save(t, h, renamed); got.Revision != 2 || got.Categories[1].ID != saved.Categories[0].ID || got.Categories[1].Name != "Code review" {
		t.Fatalf("reordered catalog = %+v", got)
	}

	for _, tc := range []struct {
		name, body, role string
		code             int
	}{
		{"a stale revision", `{"revision":1,"categories":[]}`, "", http.StatusConflict},
		{"an unknown id", `{"revision":2,"categories":[{"id":"cat_gone","name":"Gone"}]}`, "", http.StatusConflict},
		{"two objects", `{"revision":2,"categories":[]} {}`, "", http.StatusBadRequest},
		{"a duplicated name", `{"revision":2,"categories":[{"name":"Same"},{"name":" same "}]}`, "", http.StatusBadRequest},
		{"a read-only device", `{"revision":2,"categories":[]}`, "answer", http.StatusForbidden},
	} {
		if w := h.do(http.MethodPut, "/api/v1/todos/categories", tc.body, tc.role); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	if w := h.do(http.MethodGet, "/api/v1/todos/categories", "", "answer"); w.Code != http.StatusForbidden {
		t.Errorf("a read-only device's read: %d", w.Code)
	}
	if got, err := c.Catalog(t.Context()); err != nil || got.Revision != 2 {
		t.Fatalf("catalog after the refused saves = %+v, %v", got, err)
	}
}

// A catalog the store cannot read answers 503 and is read again on the next request.
func TestCatalogTheStoreCannotReadIsUnavailable(t *testing.T) {
	c, h := newFake(t)
	h.MemStore().FailSettings(errors.New("store down"))
	if w := h.do(http.MethodGet, "/api/v1/todos/categories", "", ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("read while the store is down: %d %s", w.Code, w.Body)
	}
	if rows, ok := c.Projection(t.Context(), []string{"t1"}); ok || rows != nil {
		t.Fatalf("projection while the store is down = %v, %v", rows, ok)
	}
	h.MemStore().FailSettings(nil)
	if got := must[assistantwire.TodoCategorySettings](t, h, http.MethodGet, "/api/v1/todos/categories", nil); got.Revision != 0 {
		t.Fatalf("read after the store came back = %+v", got)
	}
}

// A removed category disappears from the lists, except a manual choice, which keeps its lock without a category.
func TestProjectionDropsRemovedCategoriesButKeepsManualLocks(t *testing.T) {
	c, h := newFake(t)
	if rows, ok := c.Projection(t.Context(), []string{"t1"}); !ok || rows != nil {
		t.Fatalf("projection before any catalog = %v, %v", rows, ok)
	}
	cfg := save(t, h, assistantwire.TodoCategorySettings{Categories: []assistantwire.TodoCategory{{Name: "Kept"}, {Name: "Removed"}}})
	kept, removed := cfg.Categories[0].ID, cfg.Categories[1].ID
	c.categories.assignments = map[string]assistantwire.TodoCategoryAssignment{
		"rule":   {CategoryID: removed, CategorySource: assistantwire.TodoCategoryByRule},
		"manual": {CategoryID: removed, CategorySource: assistantwire.TodoCategoryManual},
		"kept":   {CategoryID: kept, CategorySource: assistantwire.TodoCategoryByAI},
	}
	cfg.Categories = cfg.Categories[:1]
	save(t, h, cfg)
	rows, ok := c.Projection(t.Context(), []string{"rule", "manual", "kept", "none"})
	want := map[string]assistantwire.TodoCategoryAssignment{
		"manual": {CategorySource: assistantwire.TodoCategoryManual},
		"kept":   {CategoryID: kept, CategorySource: assistantwire.TodoCategoryByAI},
	}
	if !ok || len(rows) != len(want) || rows["manual"] != want["manual"] || rows["kept"] != want["kept"] {
		t.Fatalf("projection = %v, %v, want %v", rows, ok, want)
	}

	c.ForgetLocal("kept")
	if got := assignment(t, c, "kept"); got != (assistantwire.TodoCategoryAssignment{}) {
		t.Fatalf("a forgotten to-do still has %+v", got)
	}
}

// A store's assignments are its own: the component reads them in one query and leaves a deleted to-do's to the store.
func TestADurableStoreHoldsTheAssignments(t *testing.T) {
	c, h := newFake(t)
	st := newDurableStore(h)
	cfg := save(t, h, assistantwire.TodoCategorySettings{Categories: []assistantwire.TodoCategory{{Name: "Kept"}}})
	st.rows["t1"] = assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: assistantwire.TodoCategoryByRule}
	if got := assignment(t, c, "t1"); got != st.rows["t1"] {
		t.Fatalf("projection = %+v, want the store's %+v", got, st.rows["t1"])
	}
	c.ForgetLocal("t1")
	if _, ok := st.rows["t1"]; !ok {
		t.Fatal("ForgetLocal dropped a durable assignment")
	}
	st.readErr = errors.New("store down")
	if rows, ok := c.Projection(t.Context(), []string{"t1"}); ok || rows != nil {
		t.Fatalf("projection while the store is down = %v, %v", rows, ok)
	}
}
