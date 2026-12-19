package categories

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Routes serves the owner's routes: the catalog's read and save, a to-do's correction and the rule learned from it.
func (c *Component) Routes() {
	c.host.Handle(assistantwire.RouteTodoCategories, func(w http.ResponseWriter, r *http.Request) {
		if !todoCategoryOwner(w, r) {
			return
		}
		cfg, err := c.Catalog(r.Context())
		if err != nil {
			writeTodoCategoryError(w, errTodoCategoriesUnavailable)
			return
		}
		apierr.WriteJSON(w, cfg)
	})
	c.host.Handle(assistantwire.RoutePutTodoCategories, func(w http.ResponseWriter, r *http.Request) {
		var in assistantwire.TodoCategorySettings
		if !todoCategoryBody(w, r, &in) {
			return
		}
		c.categories.mu.Lock()
		out, err := c.saveTodoCategorySettingsLocked(r.Context(), in)
		c.categories.mu.Unlock()
		if err != nil {
			writeTodoCategoryError(w, err)
			return
		}
		apierr.WriteJSON(w, out)
	})
	c.host.Handle(assistantwire.RoutePutTodoCategory, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			CategoryID *assistantwire.TodoCategoryID `json:"category_id"`
		}
		if !todoCategoryBody(w, r, &in) {
			return
		}
		if in.CategoryID == nil {
			writeTodoCategoryError(w, errors.New("category_id is required"))
			return
		}
		out, err := c.correctTodoCategory(r.Context(), r.PathValue("id"), *in.CategoryID)
		if err != nil {
			writeTodoCategoryError(w, err)
			return
		}
		apierr.WriteJSON(w, out)
	})
	c.host.Handle(assistantwire.RouteLearnTodoCategory, func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			CategoryID assistantwire.TodoCategoryID   `json:"category_id"`
			Rule       assistantwire.TodoCategoryRule `json:"rule"`
		}
		if !todoCategoryBody(w, r, &in) {
			return
		}
		out, err := c.learnTodoCategory(r.Context(), r.PathValue("id"), in.CategoryID, in.Rule)
		if err != nil {
			writeTodoCategoryError(w, err)
			return
		}
		apierr.WriteJSON(w, out)
	})
}

func todoCategoryOwner(w http.ResponseWriter, r *http.Request) bool {
	if requestrole.Full(r) {
		return true
	}
	apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-todos.categories_owner"))
	return false
}

func todoCategoryBody(w http.ResponseWriter, r *http.Request, out any) bool {
	if !todoCategoryOwner(w, r) {
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	if err := decoder.Decode(out); err != nil {
		writeTodoCategoryError(w, err)
		return false
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		writeTodoCategoryError(w, errors.New("expected one JSON object"))
		return false
	}
	return true
}

func writeTodoCategoryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTodoNotFound):
		apierr.WriteCode(w, http.StatusNotFound, "todo_not_found", i18n.Err("assistant-todos.not_found"))
	case errors.Is(err, errTodoCategoriesUnavailable):
		apierr.WriteCode(w, http.StatusServiceUnavailable, "todo_categories_unavailable", i18n.Err("assistant-todos.categories_unavailable"))
	case errors.Is(err, errTodoCategoriesStale), errors.Is(err, errTodoCategoryUnknown), errors.Is(err, errTodoCategoryRuleGone):
		apierr.WriteCode(w, http.StatusConflict, "todo_categories_changed", i18n.Err("assistant-todos.categories_changed"))
	default:
		apierr.WriteCode(w, http.StatusBadRequest, "todo_categories_invalid", i18n.Err("assistant-todos.categories_invalid"))
	}
}

func (c *Component) correctTodoCategory(ctx context.Context, id string, categoryID assistantwire.TodoCategoryID) (assistantwire.TodoCategoryCorrection, error) {
	var out assistantwire.TodoCategoryCorrection
	if err := c.host.EnsureTodosLoaded(ctx); err != nil {
		return out, errTodoCategoriesUnavailable
	}
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	cfg, err := c.todoCategorySettingsLocked(ctx)
	if err != nil {
		return out, errTodoCategoriesUnavailable
	}
	todo, ok := c.host.TodoNow(id)
	if !ok || todo.Concern() {
		return out, db.ErrTodoNotFound
	}
	category, known := cfg.Category(categoryID)
	if categoryID != "" && !known || len(cfg.Catalog().Categories) == 0 {
		return out, errTodoCategoryUnknown
	}
	out.TodoCategoryAssignment = assistantwire.TodoCategoryAssignment{CategoryID: categoryID, CategorySource: assistantwire.TodoCategoryManual}
	if err := c.setTodoCategoryLocked(ctx, id, out.TodoCategoryAssignment); err != nil {
		return assistantwire.TodoCategoryCorrection{}, errTodoCategoriesUnavailable
	}
	if known && !category.Paused {
		if signals, err := todo.Signals(ctx); err == nil {
			out.Rule = signals.SuggestedRule()
		}
	}
	return out, nil
}

func (c *Component) learnTodoCategory(ctx context.Context, id string, categoryID assistantwire.TodoCategoryID, rule assistantwire.TodoCategoryRule) (assistantwire.TodoCategorySettings, error) {
	if err := c.host.EnsureTodosLoaded(ctx); err != nil {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
	}
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	cfg, err := c.todoCategorySettingsLocked(ctx)
	if err != nil {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
	}
	todo, ok := c.host.TodoNow(id)
	if !ok || todo.Concern() {
		return assistantwire.TodoCategorySettings{}, db.ErrTodoNotFound
	}
	category, ok := cfg.Category(categoryID)
	if !ok || category.Paused {
		return assistantwire.TodoCategorySettings{}, errTodoCategoryUnknown
	}
	rows, err := c.todoCategoryRowsLocked(ctx, []string{id})
	if err != nil {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
	}
	if a := rows[id]; a.CategorySource != assistantwire.TodoCategoryManual || a.CategoryID != categoryID {
		return assistantwire.TodoCategorySettings{}, errTodoCategoryRuleGone
	}
	signals, err := todo.Signals(ctx)
	if err != nil {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
	}
	if suggested := signals.SuggestedRule(); suggested == nil || rule != *suggested {
		return assistantwire.TodoCategorySettings{}, errTodoCategoryRuleGone
	}
	next := cfg.Catalog()
	next.Categories = slices.Clone(next.Categories)
	changed := false
	for i := range next.Categories {
		entry := &next.Categories[i]
		has := slices.Contains(entry.Rules, rule)
		switch {
		case entry.ID == categoryID && !has:
			entry.Rules = append(slices.Clone(entry.Rules), rule)
			changed = true
		case entry.ID != categoryID && has:
			entry.Rules = slices.DeleteFunc(slices.Clone(entry.Rules), func(r assistantwire.TodoCategoryRule) bool { return r == rule })
			changed = true
		}
	}
	if !changed {
		return cfg.Catalog(), nil
	}
	return c.saveTodoCategorySettingsLocked(ctx, next)
}
