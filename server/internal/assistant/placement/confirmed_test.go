package placement

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

type fakeConfirmStore struct {
	confirms int
	puts     int
	err      error
}

func (f *fakeConfirmStore) ConfirmPendingPlacement(context.Context, string, string, string) (bool, error) {
	f.confirms++
	return f.err == nil, f.err
}

func (f *fakeConfirmStore) PutPlacement(context.Context, db.PlacementRow) error {
	f.puts++
	return nil
}

func TestConfirmedCacheMarkHasInvalidate(t *testing.T) {
	var c ConfirmedCache
	if c.Has("todo_1", "mac", "s1") {
		t.Fatal("empty cache must not report hit")
	}
	c.Mark("todo_1", "mac", "s1")
	c.Mark("todo_1", "mac", "s2")
	c.Mark("todo_2", "mac", "s1")
	if !c.Has("todo_1", "mac", "s1") || !c.Has("todo_1", "mac", "s2") || !c.Has("todo_2", "mac", "s1") {
		t.Fatal("marked entries must be present")
	}
	if c.Has("todo_1", "mac", "s3") || c.Has("", "mac", "s1") {
		t.Fatal("unmarked or empty key must miss")
	}

	c.InvalidateIfPending("todo_1", false)
	if !c.Has("todo_1", "mac", "s1") {
		t.Fatal("non-pending invalidate must not evict entry")
	}
	c.InvalidateIfPending("todo_1", true)
	if c.Has("todo_1", "mac", "s1") || c.Has("todo_1", "mac", "s2") {
		t.Fatal("invalidated todo entries must be removed")
	}
	if !c.Has("todo_2", "mac", "s1") {
		t.Fatal("unrelated todo entry must stay cached")
	}
}

func TestConfirmedCacheConfirmLifecycle(t *testing.T) {
	var c ConfirmedCache
	st := &fakeConfirmStore{err: errors.New("db down")}
	planCalls := 0
	confirmPlan := func(context.Context) (bool, error) {
		planCalls++
		return false, nil
	}

	// Store error must not cache the triple.
	c.Confirm(context.Background(), "todo_1", "mac", "s1", confirmPlan, st, nil)
	if planCalls != 1 || st.confirms != 1 || c.Has("todo_1", "mac", "s1") {
		t.Fatalf("after store err: plan=%d confirms=%d cached=%v", planCalls, st.confirms, c.Has("todo_1", "mac", "s1"))
	}

	// Plan error also prevents caching even when store succeeds.
	st.err = nil
	c.Confirm(context.Background(), "todo_1", "mac", "s1", func(context.Context) (bool, error) {
		planCalls++
		return false, errors.New("plan read failed")
	}, st, nil)
	if planCalls != 2 || st.confirms != 2 || c.Has("todo_1", "mac", "s1") {
		t.Fatalf("after plan err: plan=%d confirms=%d cached=%v", planCalls, st.confirms, c.Has("todo_1", "mac", "s1"))
	}

	// Clean confirm caches and suppresses subsequent repeats.
	c.Confirm(context.Background(), "todo_1", "mac", "s1", confirmPlan, st, nil)
	c.Confirm(context.Background(), "todo_1", "mac", "s1", confirmPlan, st, nil)
	if planCalls != 3 || st.confirms != 3 || !c.Has("todo_1", "mac", "s1") {
		t.Fatalf("after settled repeat: plan=%d confirms=%d cached=%v", planCalls, st.confirms, c.Has("todo_1", "mac", "s1"))
	}

	// Saving a new pending placement invalidates the cache so confirm runs again.
	c.SaveRecord(context.Background(), st, true, db.PlacementRow{ID: "pl_2", TaskID: "todo_1"}, map[string]string{"status": "pending"}, nil)
	if st.puts != 1 || c.Has("todo_1", "mac", "s1") {
		t.Fatalf("after pending save: puts=%d cached=%v", st.puts, c.Has("todo_1", "mac", "s1"))
	}

	// Handled by plan skips store fallback and caches.
	c.Confirm(context.Background(), "todo_1", "mac", "s1", func(context.Context) (bool, error) {
		planCalls++
		return true, nil
	}, st, nil)
	if planCalls != 4 || st.confirms != 3 || !c.Has("todo_1", "mac", "s1") {
		t.Fatalf("after plan handled: plan=%d confirms=%d cached=%v", planCalls, st.confirms, c.Has("todo_1", "mac", "s1"))
	}
}

func TestConfirmedCacheBoundAndConcurrency(t *testing.T) {
	var c ConfirmedCache
	for i := range confirmedCacheLimit + 5 {
		c.Mark(fmt.Sprintf("todo_%d", i), "mac", "s1")
	}
	if len(c.entries) > confirmedCacheLimit {
		t.Fatalf("cache size %d exceeded limit %d", len(c.entries), confirmedCacheLimit)
	}
	if !c.Has(fmt.Sprintf("todo_%d", confirmedCacheLimit+4), "mac", "s1") {
		t.Fatal("newest entry after rollover must remain present")
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			todo := fmt.Sprintf("conc_%d", id%3)
			for i := range 50 {
				sess := fmt.Sprintf("s_%d", i)
				c.Mark(todo, "mac", sess)
				_ = c.Has(todo, "mac", sess)
				if i%10 == 0 {
					c.InvalidateTodo(todo)
				}
			}
		}(g)
	}
	wg.Wait()
}
