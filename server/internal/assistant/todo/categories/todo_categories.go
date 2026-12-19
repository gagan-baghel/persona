package categories

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todocategory"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

const todoCategoryStoreWait = 350 * time.Millisecond

var (
	errTodoCategoriesUnavailable = errors.New("to-do categories are unavailable")
	errTodoCategoriesStale       = errors.New("categories changed while you were editing")
	errTodoCategoryUnknown       = errors.New("category no longer exists")
	errTodoCategoryRuleGone      = errors.New("the suggested rule no longer matches this to-do")
)

type todoCategoryStore interface {
	TodoCategoryAssignments(context.Context, []string) (map[string]assistantwire.TodoCategoryAssignment, error)
	SetTodoCategory(context.Context, string, assistantwire.TodoCategoryAssignment) (bool, error)
	StageTodoCategoryAI(context.Context, string, string) (bool, error)
	FinishTodoCategoryAI(context.Context, string, string, assistantwire.TodoCategoryID, int64) (bool, error)
}

var _ todoCategoryStore = (*db.DB)(nil)

// Todo is a to-do as the categories read it: whether it is a concern, which is never categorized, and the
// signals the rules match. The root reads it from the to-do book (todocategories_wire.go).
type Todo interface {
	Concern() bool
	Signals(ctx context.Context) (todoCategorySignals, error)
}

// The deterministic rule engine moved to internal/assistant/todocategory (PR-D2 Orca B1 root-line ratchet).
// These aliases and the thin wrapper keep the category book and routes on their old names.
type (
	todoCategorySettings = todocategory.Settings
	todoCategorySignals  = todocategory.Signals
)

func compileTodoCategorySettings(in assistantwire.TodoCategorySettings) (todoCategorySettings, error) {
	return todocategory.Compile(in)
}

// todoCategoryBook serializes foreground category writes separately from execution and supervision. Inference and
// durable AI result writes run outside mu.
// In-memory assignments are for storeless services only, as with the to-do ledger itself.
type todoCategoryBook struct {
	mu          sync.Mutex
	settings    atomic.Pointer[todoCategorySettings]
	assignments map[string]assistantwire.TodoCategoryAssignment
	pending     []todoCategoryJob
	running     *todoCategoryJob
	classify    func(context.Context, todoCategoryJob) assistantwire.TodoCategoryID // test override, installed before use
}

func (c *Component) todoCategorySettingsLocked(ctx context.Context) (*todoCategorySettings, error) {
	b := &c.categories
	if cfg := b.settings.Load(); cfg != nil {
		return cfg, nil
	}
	var raw assistantwire.TodoCategorySettings
	if st := c.host.Store(); st != nil {
		if _, err := st.Setting(ctx, db.TodoCategorySettingsKey, &raw); err != nil {
			return nil, err
		}
	}
	cfg, err := compileTodoCategorySettings(raw)
	if err != nil {
		return nil, err
	}
	b.settings.Store(&cfg)
	return &cfg, nil
}

// Catalog is the manager's catalog: its revision, its switches and its ordered categories.
func (c *Component) Catalog(ctx context.Context) (assistantwire.TodoCategorySettings, error) {
	if cfg := c.categories.settings.Load(); cfg != nil {
		return cfg.Catalog(), nil
	}
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	cfg, err := c.todoCategorySettingsLocked(ctx)
	if err != nil {
		return assistantwire.TodoCategorySettings{}, err
	}
	return cfg.Catalog(), nil
}

func (c *Component) saveTodoCategorySettingsLocked(ctx context.Context, next assistantwire.TodoCategorySettings) (assistantwire.TodoCategorySettings, error) {
	current, err := c.todoCategorySettingsLocked(ctx)
	if err != nil {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
	}
	if next.Revision != current.Catalog().Revision {
		return assistantwire.TodoCategorySettings{}, errTodoCategoriesStale
	}
	next.Categories = slices.Clone(next.Categories)
	for i := range next.Categories {
		category := &next.Categories[i]
		if category.ID == "" {
			category.ID = assistantwire.TodoCategoryID("cat_" + randomHex(8))
		} else if _, ok := current.Category(category.ID); !ok {
			return assistantwire.TodoCategorySettings{}, errTodoCategoryUnknown
		}
	}
	next.Revision++
	cfg, err := compileTodoCategorySettings(next)
	if err != nil {
		return assistantwire.TodoCategorySettings{}, err
	}
	if st := c.host.Store(); st != nil {
		if err := st.PutSetting(ctx, db.TodoCategorySettingsKey, cfg.Catalog()); err != nil {
			return assistantwire.TodoCategorySettings{}, errTodoCategoriesUnavailable
		}
	}
	c.categories.settings.Store(&cfg)
	c.categories.pending = nil // old revisions no longer describe this catalog
	c.host.CategoriesChanged()
	return cfg.Catalog(), nil
}

func (c *Component) todoCategoryRowsLocked(ctx context.Context, ids []string) (map[string]assistantwire.TodoCategoryAssignment, error) {
	if st, ok := c.host.Store().(todoCategoryStore); ok {
		return st.TodoCategoryAssignments(ctx, ids)
	}
	out := make(map[string]assistantwire.TodoCategoryAssignment)
	for _, id := range ids {
		if a, ok := c.categories.assignments[id]; ok {
			out[id] = a
		}
	}
	return out, nil
}

func (c *Component) setTodoCategoryLocked(ctx context.Context, id string, a assistantwire.TodoCategoryAssignment) error {
	var changed bool
	if st, ok := c.host.Store().(todoCategoryStore); ok {
		updated, err := st.SetTodoCategory(ctx, id, a)
		if err != nil {
			return err
		}
		changed = updated
	} else {
		b := &c.categories
		old := b.assignments[id]
		if old == a || old.CategorySource == assistantwire.TodoCategoryManual && a.CategorySource != assistantwire.TodoCategoryManual {
			return nil
		}
		if a.CategorySource == "" {
			delete(b.assignments, id)
		} else {
			if b.assignments == nil {
				b.assignments = make(map[string]assistantwire.TodoCategoryAssignment)
			}
			b.assignments[id] = a
		}
		changed = true
	}
	if changed {
		c.host.CategoriesChanged()
	}
	return nil
}

// Projection reads the assignments of the to-dos that ids names in one query for the requested list window; false
// when they could not be read. Category storage cannot take the base to-do API down.
func (c *Component) Projection(ctx context.Context, ids []string) (map[string]assistantwire.TodoCategoryAssignment, bool) {
	if len(ids) == 0 {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(ctx, todoCategoryStoreWait)
	defer cancel()
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	cfg, err := c.todoCategorySettingsLocked(ctx)
	if err != nil || cfg.Catalog().Revision == 0 {
		return nil, err == nil
	}
	rows, err := c.todoCategoryRowsLocked(ctx, ids)
	if err != nil {
		c.host.Logf("todo categories: cannot read assignments: %v", err)
		return nil, false
	}
	for id, a := range rows {
		if _, ok := cfg.Category(a.CategoryID); ok {
			continue
		}
		if a.CategorySource == assistantwire.TodoCategoryManual {
			// Removing the category preserves the user's lock, even without a displayed assignment.
			a.CategoryID = ""
			rows[id] = a
		} else {
			delete(rows, id)
		}
	}
	return rows, true
}

// NeverSaved says whether the catalog is known and was never saved, so no to-do has a category.
func (c *Component) NeverSaved() bool {
	cfg := c.categories.settings.Load()
	return cfg != nil && cfg.Catalog().Revision == 0
}

// ForgetLocal drops the assignment of the deleted to-do id on a storeless service; a store drops it with the row.
func (c *Component) ForgetLocal(id string) {
	if _, durable := c.host.Store().(todoCategoryStore); !durable {
		c.categories.mu.Lock()
		delete(c.categories.assignments, id)
		c.categories.mu.Unlock()
	}
}

// AfterTodoWrite runs the cheap tier after a committed change and outside the to-do writer. Classification is
// an independent, best-effort write. Neither storage failure nor an unavailable model changes the underlying task.
func (c *Component) AfterTodoWrite(ctx context.Context, id string) {
	if cfg := c.categories.settings.Load(); cfg != nil && (!cfg.Catalog().Enabled || len(cfg.Catalog().Categories) == 0) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, todoCategoryStoreWait)
	defer cancel()
	b := &c.categories
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := c.classifyTodoByRuleLocked(ctx, id); err != nil && !errors.Is(err, db.ErrTodoNotFound) {
		c.host.Logf("todo categories: rule classification: %v", err)
	}
}

func (c *Component) classifyTodoByRuleLocked(ctx context.Context, id string) error {
	cfg, err := c.todoCategorySettingsLocked(ctx)
	if err != nil || !cfg.Catalog().Enabled || len(cfg.Catalog().Categories) == 0 {
		return err
	}
	todo, ok := c.host.TodoNow(id)
	if !ok || todo.Concern() {
		return nil
	}
	rows, err := c.todoCategoryRowsLocked(ctx, []string{id})
	assignment := rows[id]
	if err != nil || assignment.CategorySource == assistantwire.TodoCategoryManual {
		return err
	}
	if category, ok := cfg.Category(assignment.CategoryID); ok && category.Paused {
		return nil
	}
	signals, err := todo.Signals(ctx)
	if err != nil {
		return err
	}
	if category := cfg.RuleMatch(signals); category != "" {
		return c.setTodoCategoryLocked(ctx, id, assistantwire.TodoCategoryAssignment{
			CategoryID: category, CategorySource: assistantwire.TodoCategoryByRule,
		})
	}
	replacedAssignment := assignment.CategorySource != ""
	if replacedAssignment {
		if err := c.setTodoCategoryLocked(ctx, id, assistantwire.TodoCategoryAssignment{}); err != nil {
			return err
		}
	}
	if cfg.Catalog().UseAI {
		return c.queueTodoCategoryLocked(ctx, id, cfg, signals, replacedAssignment)
	}
	return nil
}
