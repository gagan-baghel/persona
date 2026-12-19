// Package categories is the assistant's Smart Categories (docs/assistant/todos.md "Smart Categories", #21001): an
// optional way to organize the legacy To-dos list, personal items and tasks alike. It keeps the manager's catalog of up
// to eight ordered categories in its settings, files a to-do under one by the catalog's rules after each committed
// change (todocategory's rule engine, with no model call) and, when the owner opts in, by one bounded background model
// call for a to-do no rule matched, and serves the owner's routes under /api/v1/todos/ that read and save the catalog,
// correct a to-do's category and learn a rule from it. A category is metadata beside the to-do ledger: it never starts
// work or changes a task's lifecycle. It moved out of the root package as one component (docs/server/architecture.md
// "The assistant root package"): it reaches the rest of the assistant only through its Host, and the root reaches it
// only through its exported names.
//
//persona:layer application
package categories

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what Smart Categories take from the rest of the assistant: the platform's base and its routes, and what they
// ask of the other parts in their own words (docs/server/architecture.md "The assistant root package"). The root's
// todocategories_wire.go implements it.
type Host interface {
	platform.Base
	platform.Routes

	// CategoriesChanged moves the to-do list's revision and pushes the list, so open apps refresh it; the board's and
	// the counts' revisions stay.
	CategoriesChanged()
	// EnsureTodosLoaded loads the to-do book from the store if it is not yet; an error when it cannot be read.
	EnsureTodosLoaded(ctx context.Context) error
	// Models is the assistant's models: the model call that files a to-do no rule matched asks the Inbox triage
	// purpose's model, or the knowledge base's when triage has none.
	Models() *models.Component
	// TodoNow is to-do id as the book holds it now; false when there is none.
	TodoNow(id string) (Todo, bool)
}

// Component is Smart Categories: the catalog the manager's settings hold, the storeless service's assignments and the
// model queue, behind one lock. The root makes it once per Service.
type Component struct {
	host       Host
	categories todoCategoryBook
}

// New is Smart Categories on h.
func New(h Host) *Component { return &Component{host: h} }
