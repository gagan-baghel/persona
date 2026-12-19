package memrecall

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestBatchCacheGuardRejectsStaleCommit(t *testing.T) {
	t.Setenv("PERSONA_MEMORYLAB", "1")
	t.Setenv("PERSONA_MEMORYLAB_CACHE_GUARD", "1")

	got, lastGen, reads := runOutOfOrderCacheReads(t)
	if !slices.Equal(got, []string{"new"}) || lastGen != 2 {
		t.Fatalf("stale read committed: batch=%v generation=%d", got, lastGen)
	}
	if reads != 3 {
		t.Fatalf("reads=%d, want the rejected read to reschedule one latest read", reads)
	}
}

func TestBatchCacheGuardDisabledKeepsLegacyCommitOrder(t *testing.T) {
	tests := []struct {
		name       string
		memoryLab  string
		cacheGuard string
	}{
		{name: "unset"},
		{name: "memory_lab_only", memoryLab: "1"},
		{name: "cache_guard_only", cacheGuard: "1"},
		{name: "memory_lab_disabled", memoryLab: "0", cacheGuard: "1"},
		{name: "cache_guard_disabled", memoryLab: "1", cacheGuard: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PERSONA_MEMORYLAB", tt.memoryLab)
			t.Setenv("PERSONA_MEMORYLAB_CACHE_GUARD", tt.cacheGuard)

			got, lastGen, reads := runOutOfOrderCacheReads(t)
			if !slices.Equal(got, []string{"old"}) || lastGen != 1 || reads != 2 {
				t.Fatalf("legacy behavior changed: batch=%v generation=%d reads=%d", got, lastGen, reads)
			}
		})
	}
}

func TestBatchCacheGuardKeepsStaleWhileRevalidate(t *testing.T) {
	t.Setenv("PERSONA_MEMORYLAB", "1")
	t.Setenv("PERSONA_MEMORYLAB_CACHE_GUARD", "1")
	ctx := context.Background()
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})
	var mu sync.Mutex
	reads := 0
	c := NewBatchCache(func(context.Context) ([]string, bool) {
		mu.Lock()
		reads++
		n := reads
		mu.Unlock()
		switch n {
		case 1:
			return []string{"v1"}, false
		case 2:
			close(refreshStarted)
			<-releaseRefresh
			return []string{"v2"}, false
		default:
			return []string{"v3"}, false
		}
	}, func() uint64 { return 1 }, func(b []string) bool { return len(b) > 0 }, nil)

	if got, err := c.Get(ctx, time.Second, errors.New("slow")); err != nil || !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("initial read: batch=%v err=%v", got, err)
	}
	c.NotifyChange(ctx)
	awaitCacheGuardSignal(t, refreshStarted, "first refresh")
	if got := c.Cached(ctx); !slices.Equal(got, []string{"v1"}) {
		t.Fatalf("Cached during refresh=%v, want retained v1", got)
	}
	c.NotifyChange(ctx)
	close(releaseRefresh)
	waitForCacheGuardReads(t, c)
	if got := c.Cached(ctx); !slices.Equal(got, []string{"v3"}) {
		t.Fatalf("final batch=%v, want latest v3", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if reads != 3 {
		t.Fatalf("reads=%d, want initial read plus invalidated refresh and follow-up", reads)
	}
}

func TestBatchCacheGuardConcurrent1000(t *testing.T) {
	t.Setenv("PERSONA_MEMORYLAB", "1")
	t.Setenv("PERSONA_MEMORYLAB_CACHE_GUARD", "1")
	ctx := context.Background()
	errSlow := errors.New("slow")
	var sourceMu sync.Mutex
	generation, value := uint64(1), 0
	c := NewBatchCache(func(context.Context) ([]string, bool) {
		sourceMu.Lock()
		current := value
		sourceMu.Unlock()
		runtime.Gosched()
		return []string{strconv.Itoa(current)}, false
	}, func() uint64 {
		sourceMu.Lock()
		defer sourceMu.Unlock()
		return generation
	}, func(b []string) bool { return len(b) > 0 }, nil)
	if _, err := c.Get(ctx, time.Second, errSlow); err != nil {
		t.Fatalf("initial read: %v", err)
	}

	const iterations = 1000
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		for range iterations {
			_, _ = c.Get(ctx, time.Millisecond, errSlow)
		}
	}()
	go func() {
		defer wg.Done()
		for range iterations {
			_ = c.Cached(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range iterations {
			sourceMu.Lock()
			value = i + 1
			if i%10 == 0 {
				generation++
			}
			sourceMu.Unlock()
			c.NotifyChange(ctx)
		}
	}()
	go func() {
		defer wg.Done()
		for range iterations {
			c.Invalidate()
		}
	}()
	wg.Wait()

	sourceMu.Lock()
	value++
	wantValue := value
	generation++
	wantGen := generation
	sourceMu.Unlock()
	c.NotifyChange(ctx)
	waitForCacheGuardReads(t, c)

	c.mu.Lock()
	got, lastGen := slices.Clone(c.batch), c.lastGen
	c.mu.Unlock()
	if !slices.Equal(got, []string{strconv.Itoa(wantValue)}) || lastGen != wantGen {
		t.Fatalf("final cache regressed: batch=%v generation=%d, want value=%d generation=%d", got, lastGen, wantValue, wantGen)
	}
}

func runOutOfOrderCacheReads(t *testing.T) ([]string, uint64, int) {
	t.Helper()
	ctx := context.Background()
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	var readMu sync.Mutex
	reads := 0
	c := NewBatchCache(func(context.Context) ([]string, bool) {
		readMu.Lock()
		reads++
		n := reads
		readMu.Unlock()
		if n == 1 {
			close(oldStarted)
			<-releaseOld
			return []string{"old"}, false
		}
		return []string{"new"}, false
	}, func() uint64 { return 2 }, func(b []string) bool { return len(b) > 0 }, nil)

	oldDone, newDone := make(chan struct{}), make(chan struct{})
	go c.runRead(ctx, 1, 0, oldDone)
	awaitCacheGuardSignal(t, oldStarted, "old read")
	go c.runRead(ctx, 2, 0, newDone)
	awaitCacheGuardSignal(t, newDone, "new read")
	close(releaseOld)
	awaitCacheGuardSignal(t, oldDone, "old read completion")
	waitForCacheGuardReads(t, c)

	c.mu.Lock()
	got, lastGen := slices.Clone(c.batch), c.lastGen
	c.mu.Unlock()
	readMu.Lock()
	defer readMu.Unlock()
	return got, lastGen, reads
}

func awaitCacheGuardSignal(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
	}
}

func waitForCacheGuardReads(t *testing.T, c *BatchCache[[]string]) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := c.Wait(ctx); err != nil {
		t.Fatalf("waiting for rescheduled read: %v", err)
	}
}
