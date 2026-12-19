package categories

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Smart Categories' test hooks: what only the root's tests take of the component, because those tests still run it
// through the whole Service (the to-do routes, the stores, the models). Each goes when the last root test that uses it
// moves into this package (docs/server/architecture.md "The assistant root package"). The component's own code and
// tests keep its unexported names.

// UseClassifier makes fn file a to-do no rule matched instead of the model, given the catalog the to-do was queued
// under (todo_categories_test.go). Install it before a to-do is queued.
func (c *Component) UseClassifier(fn func(ctx context.Context, catalog assistantwire.TodoCategorySettings) assistantwire.TodoCategoryID) {
	c.categories.classify = func(ctx context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
		return fn(ctx, job.cfg.Catalog())
	}
}

// QueueIdle says whether no model call is queued or running (todo_categories_test.go).
func (c *Component) QueueIdle() bool {
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	return c.categories.running == nil
}

// AskModel is the model call for a to-do with signals under catalog cfg (todo_categories_test.go, whose fake hub's
// hello configures the models).
func (c *Component) AskModel(ctx context.Context, cfg *todocategory.Settings, signals todocategory.Signals) assistantwire.TodoCategoryID {
	return c.askTodoCategoryModel(ctx, todoCategoryJob{cfg: cfg, signals: signals})
}
