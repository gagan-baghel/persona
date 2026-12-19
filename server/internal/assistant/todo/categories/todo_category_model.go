package categories

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	todoCategoryQueueLimit = 64
	todoCategoryTimeout    = 20 * time.Second
)

type todoCategoryJob struct {
	id      string
	attempt string
	cfg     *todoCategorySettings
	signals todoCategorySignals
}

// Queue at most one pending input per to-do, with a single worker per manager. Bursts beyond the queue's capacity
// leave items uncategorized until their next meaningful edit. Automatic matching never waits for a model.
func (c *Component) queueTodoCategoryLocked(ctx context.Context, id string, cfg *todoCategorySettings, signals todoCategorySignals, replacedAssignment bool) error {
	if !cfg.Catalog().UseAI || !cfg.Catalog().Enabled {
		return nil
	}
	active := false
	for _, category := range cfg.Catalog().Categories {
		if !category.Paused {
			active = true
			break
		}
	}
	if !active {
		return nil
	}
	b := &c.categories
	index := slices.IndexFunc(b.pending, func(pending todoCategoryJob) bool { return pending.id == id })
	if index < 0 && !replacedAssignment && b.running != nil && b.running.id == id && b.running.cfg == cfg && b.running.signals.Equal(signals) {
		return nil
	}
	if index < 0 && len(b.pending) >= todoCategoryQueueLimit {
		return nil
	}
	job := todoCategoryJob{id: id, cfg: cfg, signals: signals}
	if st, ok := c.host.Store().(todoCategoryStore); ok {
		job.attempt = randomHex(8)
		staged, err := st.StageTodoCategoryAI(ctx, id, job.attempt)
		if err != nil || !staged {
			return err
		}
	}
	switch {
	case index >= 0:
		b.pending[index] = job
	case b.running == nil:
		b.running = &job
		go c.runTodoCategoryQueue(c.host.RunCtx(), job)
	default:
		b.pending = append(b.pending, job)
	}
	return nil
}

func (c *Component) runTodoCategoryQueue(ctx context.Context, job todoCategoryJob) {
	b := &c.categories
	for {
		c.runTodoCategoryJob(ctx, job)
		b.mu.Lock()
		if len(b.pending) == 0 || ctx.Err() != nil {
			b.pending = nil
			b.running = nil
			b.mu.Unlock()
			return
		}
		next := b.pending[0]
		b.pending[0] = todoCategoryJob{}
		b.pending = b.pending[1:]
		b.running = &next
		job = next
		b.mu.Unlock()
	}
}

func (c *Component) runTodoCategoryJob(ctx context.Context, job todoCategoryJob) {
	ctx, cancel := context.WithTimeout(db.Background(ctx), todoCategoryTimeout)
	defer cancel()
	b := &c.categories
	st, _ := c.host.Store().(todoCategoryStore)
	if !c.todoCategoryJobCurrent(ctx, job, st) {
		return
	}
	classify := b.classify
	if classify == nil {
		classify = c.askTodoCategoryModel
	}
	id := classify(ctx, job)
	category, ok := job.cfg.Category(id)
	if !ok || category.Paused || ctx.Err() != nil {
		return
	}
	if st != nil {
		if !c.todoCategoryJobCurrent(ctx, job, st) {
			return
		}
		ctx, cancel := context.WithTimeout(ctx, todoCategoryStoreWait)
		defer cancel()
		changed, err := st.FinishTodoCategoryAI(ctx, job.id, job.attempt, id, job.cfg.Catalog().Revision)
		if err != nil {
			c.host.Logf("todo categories: cannot save classification: %v", err)
		} else if changed {
			c.host.CategoriesChanged()
		}
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.todoCategoryJobMatches(ctx, job, c.todoCategoryRowsLocked) {
		return
	}
	if err := c.setTodoCategoryLocked(ctx, job.id, assistantwire.TodoCategoryAssignment{
		CategoryID: id, CategorySource: assistantwire.TodoCategoryByAI,
	}); err != nil {
		c.host.Logf("todo categories: cannot save classification: %v", err)
	}
}

func (c *Component) todoCategoryJobCurrent(ctx context.Context, job todoCategoryJob, st todoCategoryStore) bool {
	if st != nil {
		return c.todoCategoryJobMatches(ctx, job, st.TodoCategoryAssignments)
	}
	c.categories.mu.Lock()
	defer c.categories.mu.Unlock()
	return c.todoCategoryJobMatches(ctx, job, c.todoCategoryRowsLocked)
}

func (c *Component) todoCategoryJobMatches(ctx context.Context, job todoCategoryJob,
	read func(context.Context, []string) (map[string]assistantwire.TodoCategoryAssignment, error),
) bool {
	if ctx.Err() != nil || c.categories.settings.Load() != job.cfg {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, todoCategoryStoreWait)
	defer cancel()
	todo, ok := c.host.TodoNow(job.id)
	if !ok {
		return false
	}
	rows, err := read(ctx, []string{job.id})
	if err != nil || rows[job.id].CategorySource != "" {
		return false
	}
	signals, err := todo.Signals(ctx)
	return err == nil && job.signals.Equal(signals)
}

func (c *Component) askTodoCategoryModel(ctx context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
	type modelCategory struct {
		ID   assistantwire.TodoCategoryID `json:"id"`
		Name string                       `json:"name"`
		Hint string                       `json:"hint,omitempty"`
	}
	// The opt-in classifier gets the title and user-supplied category hints. Notes, links, and source contents
	// are unnecessary, and it receives no tools or ability to change a to-do.
	input := struct {
		Title      string          `json:"title"`
		Categories []modelCategory `json:"categories"`
	}{Title: clipRunesTo(job.signals.Title(), 240)}
	for _, category := range job.cfg.Catalog().Categories {
		if !category.Paused {
			input.Categories = append(input.Categories, modelCategory{ID: category.ID, Name: category.Name, Hint: category.Hint})
		}
	}
	raw, _ := json.Marshal(input)
	var answer struct {
		CategoryID assistantwire.TodoCategoryID `json:"category_id"`
	}
	req := ai.Request{System: prompts.RenderTodoCategory(), Messages: []ai.Message{{Role: ai.RoleUser, Content: string(raw)}},
		MaxTokens: 80, DisableThinking: true, BoundOutput: true}
	err := c.host.Models().PurposeModel(purposeTriage).JSONRequest(ctx, req, &answer)
	if ai.IsNotConfigured(err) {
		answer.CategoryID = ""
		err = c.host.Models().PurposeModel("kb").JSONRequest(ctx, req, &answer)
	}
	if err != nil {
		return ""
	}
	return answer.CategoryID
}
