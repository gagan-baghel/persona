package categories

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// reviewCatalog is an enabled catalog of a category no rule names (the model's pick) and one whose rule matches
// "review".
func reviewCatalog(useAI bool) assistantwire.TodoCategorySettings {
	return assistantwire.TodoCategorySettings{Enabled: true, UseAI: useAI, Categories: []assistantwire.TodoCategory{
		{Name: "Picked"},
		{Name: "Review", Rules: []assistantwire.TodoCategoryRule{{Kind: assistantwire.TodoCategoryKeyword, Value: "review"}}},
	}}
}

// After a write, a to-do takes the category its rules match, with no model call; a concern takes none, and a manual
// choice stays whatever the to-do becomes.
func TestAfterTodoWriteFilesByRuleAndKeepsManualChoices(t *testing.T) {
	c, h := newFake(t)
	var calls atomic.Int32
	c.categories.classify = func(context.Context, todoCategoryJob) assistantwire.TodoCategoryID {
		calls.Add(1)
		return ""
	}
	h.put("t1", "Review the release")
	c.AfterTodoWrite(t.Context(), "t1") // no catalog yet
	if got := assignment(t, c, "t1"); got != (assistantwire.TodoCategoryAssignment{}) {
		t.Fatalf("filed before any catalog: %+v", got)
	}
	cfg := save(t, h, reviewCatalog(true))
	review := cfg.Categories[1].ID
	c.AfterTodoWrite(t.Context(), "t1")
	byRule := assistantwire.TodoCategoryAssignment{CategoryID: review, CategorySource: assistantwire.TodoCategoryByRule}
	if got := assignment(t, c, "t1"); got != byRule {
		t.Fatalf("t1 = %+v, want %+v", got, byRule)
	}
	h.todos["concern"] = fakeTodo{concern: true, signals: h.todos["t1"].signals}
	c.AfterTodoWrite(t.Context(), "concern")
	c.AfterTodoWrite(t.Context(), "missing")
	if got := assignment(t, c, "concern"); got != (assistantwire.TodoCategoryAssignment{}) {
		t.Fatalf("a concern was filed: %+v", got)
	}

	manual := must[assistantwire.TodoCategoryCorrection](t, h, "PUT", "/api/v1/todos/t1/category", map[string]string{"category_id": ""})
	if manual.CategorySource != assistantwire.TodoCategoryManual || manual.CategoryID != "" || manual.Rule != nil {
		t.Fatalf("manual clear = %+v", manual)
	}
	c.AfterTodoWrite(t.Context(), "t1")
	if got := assignment(t, c, "t1"); got != manual.TodoCategoryAssignment {
		t.Fatalf("a rule replaced the manual choice: %+v", got)
	}

	// With the model off, so that a to-do no rule matches is not queued for it.
	cfg.Categories[1].Paused = true
	cfg.UseAI = false
	cfg = save(t, h, cfg)
	h.put("t2", "Review the notes")
	c.AfterTodoWrite(t.Context(), "t2")
	if got := assignment(t, c, "t2"); got.CategorySource == assistantwire.TodoCategoryByRule {
		t.Fatalf("a paused category's rule filed t2: %+v", got)
	}
	cfg = save(t, h, func() assistantwire.TodoCategorySettings { c := cfg; c.Enabled = false; return c }())
	h.put("t3", "Review the plan")
	c.AfterTodoWrite(t.Context(), "t3")
	if got := assignment(t, c, "t3"); got != (assistantwire.TodoCategoryAssignment{}) {
		t.Fatalf("a disabled catalog filed t3: %+v", got)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("the model was called %d times, though a rule matched or nothing could be filed each time", n)
	}
}

// A to-do no rule matches goes to the model in the background. While the model runs, a write with the same inputs
// does not ask it again, even when its answer files nothing; a write with new inputs does, and its pick is filed as the
// model's.
func TestAnUnmatchedTodoIsFiledByTheModel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newFake(t)
		var calls atomic.Int32
		release := make(chan struct{})
		c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
			calls.Add(1)
			if job.id != "t1" {
				t.Errorf("the model was asked about %s %q", job.id, job.signals.Title())
			}
			if job.signals.Title() == "Prepare the catalog" {
				<-release
				return "" // no pick: a second job for these inputs would ask the model again
			}
			return job.cfg.Catalog().Categories[0].ID
		}
		cfg := save(t, h, reviewCatalog(true))
		h.put("t1", "Prepare the catalog")
		c.AfterTodoWrite(t.Context(), "t1")
		synctest.Wait()
		if got := assignment(t, c, "t1"); got != (assistantwire.TodoCategoryAssignment{}) || queueIdle(c) {
			t.Fatalf("filed before the model answered: %+v (idle %v)", got, queueIdle(c))
		}
		c.AfterTodoWrite(t.Context(), "t1") // the same inputs while the model runs: not queued again
		close(release)
		synctest.Wait()
		if got := assignment(t, c, "t1"); got != (assistantwire.TodoCategoryAssignment{}) || calls.Load() != 1 || !queueIdle(c) {
			t.Fatalf("t1 = %+v after %d model calls (idle %v), want nothing filed after one call", got, calls.Load(), queueIdle(c))
		}

		h.put("t1", "Prepare the summary")
		c.AfterTodoWrite(t.Context(), "t1")
		synctest.Wait()
		byAI := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: assistantwire.TodoCategoryByAI}
		if got := assignment(t, c, "t1"); got != byAI || calls.Load() != 2 || !queueIdle(c) {
			t.Fatalf("t1 after its new title = %+v after %d model calls (idle %v), want %+v", got, calls.Load(), queueIdle(c), byAI)
		}

		cfg.UseAI = false
		save(t, h, cfg)
		h.put("t2", "Prepare the summary")
		c.AfterTodoWrite(t.Context(), "t2")
		synctest.Wait()
		if got := assignment(t, c, "t2"); got != (assistantwire.TodoCategoryAssignment{}) || calls.Load() != 2 {
			t.Fatalf("with use_ai off: t2 = %+v after %d calls", got, calls.Load())
		}
	})
}

// While the model runs, at most todoCategoryQueueLimit more to-dos wait for it. A to-do beyond that stays unfiled until
// its next write.
func TestTheModelsQueueIsCapped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newFake(t)
		var calls atomic.Int32
		release := make(chan struct{})
		c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
			calls.Add(1)
			<-release
			return job.cfg.Catalog().Categories[0].ID
		}
		cfg := save(t, h, reviewCatalog(true))
		byAI := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: assistantwire.TodoCategoryByAI}
		ids := make([]string, todoCategoryQueueLimit+2) // the one the model runs on, a full queue, and one more
		for i := range ids {
			ids[i] = "t" + strconv.Itoa(i)
			h.put(ids[i], "Prepare the catalog")
			c.AfterTodoWrite(t.Context(), ids[i])
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		first, queued, over := ids[0], ids[len(ids)-2], ids[len(ids)-1]
		if n := calls.Load(); n != todoCategoryQueueLimit+1 || !queueIdle(c) {
			t.Fatalf("%d model calls (idle %v), want %d", n, queueIdle(c), todoCategoryQueueLimit+1)
		}
		if a, b, o := assignment(t, c, first), assignment(t, c, queued), assignment(t, c, over); a != byAI || b != byAI || o != (assistantwire.TodoCategoryAssignment{}) {
			t.Fatalf("%s = %+v, %s = %+v, %s = %+v; want the last one unfiled", first, a, queued, b, over, o)
		}
		c.AfterTodoWrite(t.Context(), over)
		synctest.Wait()
		if got := assignment(t, c, over); got != byAI || calls.Load() != todoCategoryQueueLimit+2 {
			t.Fatalf("%s after its next write = %+v after %d model calls", over, got, calls.Load())
		}
	})
}

// A pick the catalog does not offer, a paused category or an id it does not hold, is not filed.
func TestAPickTheCatalogDoesNotOfferIsNotFiled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newFake(t)
		cfg := reviewCatalog(true)
		cfg.Categories = append(cfg.Categories, assistantwire.TodoCategory{Name: "Paused", Paused: true})
		cfg = save(t, h, cfg)
		picks := map[string]assistantwire.TodoCategoryID{"t1": cfg.Categories[2].ID, "t2": "cat_gone"}
		c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
			return picks[job.id]
		}
		for id := range picks {
			h.put(id, "Prepare the catalog")
			c.AfterTodoWrite(t.Context(), id)
			synctest.Wait()
			if got := assignment(t, c, id); got != (assistantwire.TodoCategoryAssignment{}) || !queueIdle(c) {
				t.Fatalf("%s, picked %s, = %+v (idle %v)", id, picks[id], got, queueIdle(c))
			}
		}
	})
}

// The model's pick is dropped when, while it ran, the owner chose a category, a rule came to match or the catalog
// changed.
func TestTheModelsPickYieldsToWhatChangedMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*testing.T, *fakeHost, assistantwire.TodoCategorySettings)
		want   assistantwire.TodoCategorySource
	}{
		{name: "nothing", want: assistantwire.TodoCategoryByAI},
		{name: "manual choice", want: assistantwire.TodoCategoryManual, change: func(t *testing.T, h *fakeHost, _ assistantwire.TodoCategorySettings) {
			must[assistantwire.TodoCategoryCorrection](t, h, "PUT", "/api/v1/todos/t1/category", map[string]string{"category_id": ""})
		}},
		{name: "title now matches a rule", want: assistantwire.TodoCategoryByRule, change: func(t *testing.T, h *fakeHost, _ assistantwire.TodoCategorySettings) {
			h.put("t1", "Review the catalog")
		}},
		{name: "model turned off", change: func(t *testing.T, h *fakeHost, cfg assistantwire.TodoCategorySettings) {
			cfg.UseAI = false
			save(t, h, cfg)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, h := newFake(t)
				release := make(chan struct{})
				c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
					<-release
					return job.cfg.Catalog().Categories[0].ID
				}
				cfg := save(t, h, reviewCatalog(true))
				h.put("t1", "Prepare the catalog")
				c.AfterTodoWrite(t.Context(), "t1")
				synctest.Wait()
				if tc.change != nil {
					tc.change(t, h, cfg)
					c.AfterTodoWrite(t.Context(), "t1")
				}
				close(release)
				synctest.Wait()
				if got := assignment(t, c, "t1"); got.CategorySource != tc.want || !queueIdle(c) {
					t.Fatalf("t1 = %+v (idle %v), want source %q", got, queueIdle(c), tc.want)
				}
			})
		})
	}
}

// A pick for a title the to-do no longer has is not filed; the pick for its new title is.
func TestAPickForAnOldTitleIsNotFiled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newFake(t)
		cfg := save(t, h, reviewCatalog(true))
		picks := map[string]assistantwire.TodoCategoryID{"Prepare the catalog": cfg.Categories[0].ID, "Prepare the summary": cfg.Categories[1].ID}
		release := make(chan struct{})
		c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
			<-release
			return picks[job.signals.Title()]
		}
		h.put("t1", "Prepare the catalog")
		c.AfterTodoWrite(t.Context(), "t1")
		synctest.Wait()
		h.put("t1", "Prepare the summary") // no rule matches the new title either
		c.AfterTodoWrite(t.Context(), "t1")
		close(release)
		synctest.Wait()
		want := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[1].ID, CategorySource: assistantwire.TodoCategoryByAI}
		if got := assignment(t, c, "t1"); got != want || !queueIdle(c) {
			t.Fatalf("t1 = %+v (idle %v), want %+v", got, queueIdle(c), want)
		}
	})
}

// With a store, the model's attempt is staged first and its pick lands for that attempt and catalog revision only.
func TestADurableStoreTakesTheModelsPickForItsAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, h := newFake(t)
		st := newDurableStore(h)
		c.categories.classify = func(_ context.Context, job todoCategoryJob) assistantwire.TodoCategoryID {
			return job.cfg.Catalog().Categories[0].ID
		}
		cfg := save(t, h, reviewCatalog(true))
		h.put("t1", "Prepare the catalog")
		changes := h.changes()
		c.AfterTodoWrite(t.Context(), "t1")
		synctest.Wait()
		if len(st.finished) != 1 {
			t.Fatalf("finishes = %q", st.finished)
		}
		fields := strings.Fields(st.finished[0])
		if len(fields) != 4 || fields[0] != "t1" || !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(fields[1]) ||
			fields[2] != string(cfg.Categories[0].ID) || fields[3] != "1" {
			t.Fatalf("finish = %q", st.finished[0])
		}
		want := assistantwire.TodoCategoryAssignment{CategoryID: cfg.Categories[0].ID, CategorySource: assistantwire.TodoCategoryByAI}
		if got := assignment(t, c, "t1"); got != want || h.changes() != changes+1 {
			t.Fatalf("t1 = %+v after %d changes, want %+v after one", got, h.changes()-changes, want)
		}
	})
}
