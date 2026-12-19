package categories

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The owner's correction locks a to-do's category and offers a rule from it; learning that rule moves it into the
// chosen category once, and a stale suggestion is refused.
func TestACorrectionLocksAndTeachesARule(t *testing.T) {
	c, h := newFake(t)
	cfg := save(t, h, assistantwire.TodoCategorySettings{Enabled: true, Categories: []assistantwire.TodoCategory{
		{Name: "Old", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "release checklist"}}},
		{Name: "Delivery"},
	}})
	old, delivery := cfg.Categories[0].ID, cfg.Categories[1].ID
	h.put("t1", "Release checklist")
	c.AfterTodoWrite(t.Context(), "t1")
	if got := assignment(t, c, "t1"); got.CategoryID != old {
		t.Fatalf("t1 before the correction = %+v", got)
	}

	corrected := must[assistantwire.TodoCategoryCorrection](t, h, http.MethodPut, "/api/v1/todos/t1/category",
		map[string]string{"category_id": string(delivery)})
	rule := assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryKeyword, Value: "release checklist"}
	if corrected.CategoryID != delivery || corrected.CategorySource != assistantwire.TodoCategoryManual ||
		corrected.Rule == nil || *corrected.Rule != rule {
		t.Fatalf("correction = %+v", corrected)
	}
	learn := map[string]any{"category_id": delivery, "rule": rule}
	learned := must[assistantwire.TodoCategorySettings](t, h, http.MethodPut, "/api/v1/todos/t1/category/rule", learn)
	if learned.Revision != cfg.Revision+1 || len(learned.Categories[0].Rules) != 0 || len(learned.Categories[1].Rules) != 1 {
		t.Fatalf("learned catalog = %+v", learned)
	}
	if again := must[assistantwire.TodoCategorySettings](t, h, http.MethodPut, "/api/v1/todos/t1/category/rule", learn); again.Revision != learned.Revision {
		t.Fatalf("learning the same rule again saved revision %d", again.Revision)
	}
	h.put("t2", "Prepare the release checklist")
	c.AfterTodoWrite(t.Context(), "t2")
	if got := assignment(t, c, "t2"); got != (assistantwire.TodoCategoryAssignment{CategoryID: delivery, CategorySource: assistantwire.TodoCategoryByRule}) {
		t.Fatalf("t2 = %+v", got)
	}

	must[assistantwire.TodoCategoryCorrection](t, h, http.MethodPut, "/api/v1/todos/t1/category", map[string]string{"category_id": ""})
	if w := h.do(http.MethodPut, "/api/v1/todos/t1/category/rule", `{"category_id":"`+string(delivery)+`","rule":{"kind":"keyword","value":"release checklist"}}`, ""); w.Code != http.StatusConflict {
		t.Fatalf("a suggestion the owner changed since: %d %s", w.Code, w.Body)
	}
}

// A correction into a paused category locks the to-do there but offers no rule, and a rule into it is refused.
func TestACorrectionIntoAPausedCategoryOffersNoRule(t *testing.T) {
	c, h := newFake(t)
	cfg := save(t, h, assistantwire.TodoCategorySettings{Enabled: true, Categories: []assistantwire.TodoCategory{
		{Name: "Paused", Paused: true}, {Name: "Delivery"},
	}})
	paused := cfg.Categories[0].ID
	h.put("t1", "Release checklist")
	corrected := must[assistantwire.TodoCategoryCorrection](t, h, http.MethodPut, "/api/v1/todos/t1/category",
		map[string]string{"category_id": string(paused)})
	locked := assistantwire.TodoCategoryAssignment{CategoryID: paused, CategorySource: assistantwire.TodoCategoryManual}
	if corrected.TodoCategoryAssignment != locked || corrected.Rule != nil {
		t.Fatalf("correction into a paused category = %+v", corrected)
	}
	if got := assignment(t, c, "t1"); got != locked {
		t.Fatalf("t1 = %+v, want %+v", got, locked)
	}
	body := `{"category_id":"` + string(paused) + `","rule":{"kind":"keyword","value":"release checklist"}}`
	if w := h.do(http.MethodPut, "/api/v1/todos/t1/category/rule", body, ""); w.Code != http.StatusConflict {
		t.Fatalf("a rule into a paused category: %d %s", w.Code, w.Body)
	}
}

// What the correction routes refuse: a to-do that is not there or is a concern, a category that is not, a missing
// category_id, a read-only device, and to-dos that cannot be loaded.
func TestTheCorrectionRoutesRefuse(t *testing.T) {
	c, h := newFake(t)
	save(t, h, assistantwire.TodoCategorySettings{Categories: []assistantwire.TodoCategory{{Name: "Only"}}})
	h.put("t1", "Plan the week")
	h.todos["concern"] = fakeTodo{concern: true}
	for _, tc := range []struct {
		name, path, body, role string
		code                   int
	}{
		{"a missing to-do", "/api/v1/todos/gone/category", `{"category_id":""}`, "", http.StatusNotFound},
		{"a concern", "/api/v1/todos/concern/category", `{"category_id":""}`, "", http.StatusNotFound},
		{"an unknown category", "/api/v1/todos/t1/category", `{"category_id":"cat_gone"}`, "", http.StatusConflict},
		{"no category_id", "/api/v1/todos/t1/category", `{}`, "", http.StatusBadRequest},
		{"a read-only device", "/api/v1/todos/t1/category", `{"category_id":""}`, "answer", http.StatusForbidden},
		{"a rule into an unknown category", "/api/v1/todos/t1/category/rule", `{"category_id":"cat_gone","rule":{"kind":"keyword","value":"plan"}}`, "", http.StatusConflict},
	} {
		if w := h.do(http.MethodPut, tc.path, tc.body, tc.role); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	if got := assignment(t, c, "t1"); got != (assistantwire.TodoCategoryAssignment{}) {
		t.Fatalf("a refused correction filed t1: %+v", got)
	}
	h.loadErr = errors.New("store down")
	if w := h.do(http.MethodPut, "/api/v1/todos/t1/category", `{"category_id":""}`, ""); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a correction while the to-dos cannot be loaded: %d %s", w.Code, w.Body)
	}
}
