package assistant

import (
	"context"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/todo/categories"
	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Smart Categories' side of the root package (internal/assistant/todo/categories, docs/assistant/todos.md "Smart
// Categories"): the component and its Host; a to-do as the categories read it, with the signals its rules match, which
// come from the to-do book, the Inbox and the to-do's repositories; the categories the to-do lists and details show;
// and the root's names for what the to-do writes, todos.go and todo_view_routes.go call.

// todoCategories is the Service's Smart Categories (internal/assistant/todo/categories). A Service gets it at its first
// use, including a Service a test builds as a literal, so the routes, the to-do writes and the model queue share the
// catalog, the storeless assignments and the queue.
func (s *Service) todoCategories() *categories.Component {
	if c := s.todoCategoriesComponent.Load(); c != nil {
		return c
	}
	c := categories.New(todoCategoriesHost{s, s, s})
	if s.todoCategoriesComponent.CompareAndSwap(nil, c) {
		return c
	}
	return s.todoCategoriesComponent.Load()
}

// todoCategoriesHost is Smart Categories' Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type todoCategoriesHost struct {
	platform.Base
	platform.Routes
	s *Service
}

var _ categories.Host = todoCategoriesHost{}

func (h todoCategoriesHost) CategoriesChanged() { h.s.todoCategoriesChanged() }

func (h todoCategoriesHost) EnsureTodosLoaded(ctx context.Context) error {
	return h.s.ensureTodosLoaded(ctx)
}

func (h todoCategoriesHost) Models() *models.Component { return h.s.models() }

// TodoNow is to-do id from the book as the categories read it; false when there is none.
func (h todoCategoriesHost) TodoNow(id string) (categories.Todo, bool) {
	t, ok := h.s.todoNow(id)
	if !ok {
		return nil, false
	}
	return categorizedTodoRow{s: h.s, t: t}, true
}

// categorizedTodoRow is a copy of a to-do from the book, read for its category.
type categorizedTodoRow struct {
	s *Service
	t Todo
}

func (r categorizedTodoRow) Concern() bool { return r.t.isConcern() }

func (r categorizedTodoRow) Signals(ctx context.Context) (todocategory.Signals, error) {
	return r.s.todoCategorySignals(ctx, r.t)
}

// categoryAfterTodoWrite files to-do id under a category after a committed change (categories.Component.AfterTodoWrite),
// as the to-do writes call it.
func (s *Service) categoryAfterTodoWrite(ctx context.Context, id string) {
	s.todoCategories().AfterTodoWrite(ctx, id)
}

// forgetLocalTodoCategory drops a deleted to-do's storeless assignment (categories.Component.ForgetLocal), as todos.go
// calls it.
func (s *Service) forgetLocalTodoCategory(id string) { s.todoCategories().ForgetLocal(id) }

// readTodoCategorySettings is the catalog (categories.Component.Catalog), as todo_view_routes.go reads it.
func (s *Service) readTodoCategorySettings(ctx context.Context) (assistantwire.TodoCategorySettings, error) {
	return s.todoCategories().Catalog(ctx)
}

// todoCategoryRoutes serves the categories' routes (categories.Component.Routes), as todos.go calls it.
func (s *Service) todoCategoryRoutes() { s.todoCategories().Routes() }

func newTodoCategorySignals(title, project, source string, repositories []string, fromInbox bool) todocategory.Signals {
	return todocategory.NewSignals(title, project, source, repositories, fromInbox)
}

func (s *Service) todoCategorySignals(ctx context.Context, t Todo) (todocategory.Signals, error) {
	source := "manual"
	fromInbox := false
	var repositories []string
	if t.Source != nil || t.Origin != "" {
		source = "chat"
	}
	if t.InboxItem != "" {
		source, fromInbox = "inbox", true
		item, ok := s.workbenchItem(t.InboxItem)
		if !ok {
			var err error
			item, ok, err = s.storedInboxItem(ctx, t.InboxItem)
			if err != nil {
				return newTodoCategorySignals(t.Title, t.Project, source, repositories, fromInbox), err
			}
		}
		if ok && item.Source == "github" {
			source = "github"
			if inboxItemNumber(&item) != 0 {
				repo, _, _ := strings.Cut(item.Connector.Thread, "#")
				identity, err := repository.ParseReference("https://github.com/" + strings.TrimSpace(repo))
				if err == nil {
					repositories = append(repositories, identity.CanonicalURL)
				}
			}
		}
	}
	if store, ok := s.store().(todoRepositoryStore); ok {
		set, err := store.TodoRepositories(ctx, t.ID)
		if err != nil {
			return newTodoCategorySignals(t.Title, t.Project, source, repositories, fromInbox), err
		}
		for _, repo := range set.Repositories {
			if url := repo.SourceSnapshot.Identity.CanonicalURL; url != "" {
				repositories = append(repositories, url)
			}
		}
	}
	slices.Sort(repositories)
	repositories = slices.Compact(repositories)
	return newTodoCategorySignals(t.Title, t.Project, source, repositories, fromInbox), nil
}

func (s *Service) decorateTodoCategories(ctx context.Context, rows []listedTodo) bool {
	if s.todoCategories().NeverSaved() {
		return true
	}
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = rows[i].ID
	}
	assignments, ok := s.todoCategories().Projection(ctx, ids)
	for i := range rows {
		rows[i].TodoCategoryAssignment = assignments[rows[i].ID]
	}
	return ok
}

func (s *Service) decorateTodoCategory(ctx context.Context, todo *Todo) {
	assignments, _ := s.todoCategories().Projection(ctx, []string{todo.ID})
	todo.TodoCategoryAssignment = assignments[todo.ID]
}
