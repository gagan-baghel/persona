package memrecall

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

type fakeBatchSource struct {
	mu     sync.Mutex
	now    time.Time
	gen    uint64
	reads  int
	batch  []string
	failed bool
	onRead func(n int)
}

func (f *fakeBatchSource) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeBatchSource) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fakeBatchSource) read(_ context.Context) ([]string, bool) {
	f.mu.Lock()
	f.reads++
	n, b, failed, hook := f.reads, slices.Clone(f.batch), f.failed, f.onRead
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return b, failed
}

func (f *fakeBatchSource) generation() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gen
}

func (f *fakeBatchSource) readCount(t *testing.T, c *BatchCache[[]string]) int {
	t.Helper()
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Wait(waitCtx); err != nil {
		t.Fatalf("background read did not finish: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads
}

// TestBatchCacheStaleWhileRevalidateAndBackoff verifies stale-cache resilience end-to-end:
//   - same-generation failures retain a non-empty previous good batch up to 15m;
//   - bounded exponential backoff follows 10s -> 20s -> 30s (capped at 30s);
//   - sustained failures past 15m clear the stale batch;
//   - a subsequent full success resets failures to 0 and refreshes goodAt;
//   - a generation change refreshes cleanly without carrying over stale entries.
func TestBatchCacheStaleWhileRevalidateAndBackoff(t *testing.T) {
	ctx := context.Background()
	errSlow := errors.New("slow")
	src := &fakeBatchSource{
		now:   time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		batch: []string{"proj-alpha:rule-1"},
	}
	c := NewBatchCache(src.read, src.generation, func(b []string) bool { return len(b) > 0 }, src.clock)

	// 1. Initial healthy read caches batch for 1 minute.
	got, err := c.Get(ctx, time.Second, errSlow)
	if err != nil || !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 1 {
		t.Fatalf("initial read: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}
	src.advance(59 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 1 {
		t.Fatalf("within fresh window: reads=%d want 1", src.readCount(t, c))
	}

	// 2. Refresh fails (#1 -> 10s backoff): keeps previous good batch.
	src.mu.Lock()
	src.batch, src.failed = nil, true
	src.mu.Unlock()
	src.advance(2 * time.Second) // t = 61s
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 2 {
		t.Fatalf("fail #1: got=%v reads=%d", got, src.readCount(t, c))
	}
	if c.Failures() != 1 {
		t.Fatalf("failures after #1 = %d, want 1", c.Failures())
	}

	// 9s later (< 10s): must not retry yet, still serves retained batch.
	src.advance(9 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 2 {
		t.Fatalf("backoff #1 fired early: got=%v reads=%d", got, src.readCount(t, c))
	}

	// 11s after #1 (>= 10s): retry #2 fails -> 20s backoff, still retains good batch.
	src.advance(2 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 3 {
		t.Fatalf("fail #2: got=%v reads=%d", got, src.readCount(t, c))
	}
	if c.Failures() != 2 {
		t.Fatalf("failures after #2 = %d, want 2", c.Failures())
	}

	// 19s later (< 20s): must not retry yet.
	src.advance(19 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 3 {
		t.Fatalf("backoff #2 fired early: reads=%d", src.readCount(t, c))
	}

	// 21s after #2 (>= 20s): retry #3 fails -> 30s backoff cap, still retains good batch.
	src.advance(2 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 4 {
		t.Fatalf("fail #3: got=%v reads=%d", got, src.readCount(t, c))
	}
	if c.Failures() != 3 {
		t.Fatalf("failures after #3 = %d, want 3", c.Failures())
	}

	// 29s later (< 30s): must not retry yet.
	src.advance(29 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 4 {
		t.Fatalf("backoff #3 fired early: reads=%d", src.readCount(t, c))
	}

	// 31s after #3 (>= 30s): retry #4 fails -> stays capped at 30s, still within 15m of goodAt.
	src.advance(2 * time.Second)
	if got, _ = c.Get(ctx, time.Second, errSlow); !slices.Equal(got, []string{"proj-alpha:rule-1"}) || src.readCount(t, c) != 5 {
		t.Fatalf("fail #4: got=%v reads=%d", got, src.readCount(t, c))
	}

	// 3. Advance past 15m from goodAt while still inside the 30s retry window:
	// stale batch must be cleared immediately rather than served indefinitely.
	src.advance(14 * time.Minute) // > 15m from t=0
	if got, _ = c.Get(ctx, time.Second, errSlow); len(got) != 0 || src.readCount(t, c) != 6 {
		t.Fatalf("past 15m stale ceiling: got=%v reads=%d, want empty", got, src.readCount(t, c))
	}

	// 4. Full-source recovery resets failure count to 0 and refreshes goodAt.
	src.mu.Lock()
	src.batch, src.failed = []string{"proj-alpha:rule-2"}, false
	src.mu.Unlock()
	src.advance(31 * time.Second)
	_, _ = c.Get(ctx, time.Second, errSlow)
	if src.readCount(t, c) != 7 {
		t.Fatalf("recovery read count = %d, want 7", src.readCount(t, c))
	}
	if got = c.Cached(ctx); !slices.Equal(got, []string{"proj-alpha:rule-2"}) || c.Failures() != 0 {
		t.Fatalf("after recovery: got=%v failures=%d", got, c.Failures())
	}

	// Subsequent failure after recovery restarts backoff at 10s and retains the newly refreshed batch.
	src.mu.Lock()
	src.batch, src.failed = nil, true
	src.mu.Unlock()
	src.advance(61 * time.Second)
	_, _ = c.Get(ctx, time.Second, errSlow)
	if src.readCount(t, c) != 8 || c.Failures() != 1 {
		t.Fatalf("post-recovery fail #1: reads=%d failures=%d", src.readCount(t, c), c.Failures())
	}
	if got = c.Cached(ctx); !slices.Equal(got, []string{"proj-alpha:rule-2"}) {
		t.Fatalf("post-recovery retained batch = %v, want rule-2", got)
	}

	// 5. Generation change must NOT keep stale data from the previous generation.
	src.mu.Lock()
	src.gen++
	src.mu.Unlock()
	if got, err = c.Get(ctx, time.Second, errSlow); err != nil || len(got) != 0 || src.readCount(t, c) != 9 {
		t.Fatalf("gen change with failure: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}
	if c.Failures() != 1 {
		t.Fatalf("new gen failures = %d, want 1", c.Failures())
	}
}

// TestBatchCacheConcurrentReadsAndGenBump exercises concurrent callers under -race.
func TestBatchCacheConcurrentReadsAndGenBump(t *testing.T) {
	ctx := context.Background()
	errSlow := errors.New("slow")
	src := &fakeBatchSource{
		now:   time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC),
		batch: []string{"proj-alpha:v1"},
	}
	c := NewBatchCache(src.read, src.generation, func(b []string) bool { return len(b) > 0 }, src.clock)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, err := c.Get(ctx, 2*time.Second, errSlow)
			if err != nil || len(b) != 1 {
				t.Errorf("concurrent Get = %v %v", b, err)
			}
		}()
	}
	wg.Wait()
	if n := src.readCount(t, c); n != 1 {
		t.Fatalf("8 concurrent cold callers triggered %d reads, want 1", n)
	}

	// Generation changes mid-read -> cache follows up with a read for the new generation.
	src.mu.Lock()
	src.gen++
	src.batch = []string{"proj-alpha:v2"}
	src.onRead = func(n int) {
		if n == 2 {
			src.mu.Lock()
			src.gen++
			src.batch = []string{"proj-alpha:v3"}
			src.mu.Unlock()
		}
	}
	src.mu.Unlock()
	got, err := c.Get(ctx, 2*time.Second, errSlow)
	if err != nil || !slices.Equal(got, []string{"proj-alpha:v3"}) || src.readCount(t, c) != 3 {
		t.Fatalf("mid-read gen change: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}
}

// TestBatchCacheInvalidateAndNotifyChange verifies immediate single-event invalidation,
// non-blocking push refresh, coalescing of concurrent notifications mid-read, preserved
// 60s periodic polling after recovery, and preserved 10s->20s->30s failure backoff.
func TestBatchCacheInvalidateAndNotifyChange(t *testing.T) {
	ctx := context.Background()
	errSlow := errors.New("slow")
	src := &fakeBatchSource{
		now:   time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC),
		batch: []string{"entry-v1"},
	}
	c := NewBatchCache(src.read, src.generation, func(b []string) bool { return len(b) > 0 }, src.clock)

	// 1. Prime cache; within 60s window no re-read happens.
	if got, err := c.Get(ctx, time.Second, errSlow); err != nil || !slices.Equal(got, []string{"entry-v1"}) || src.readCount(t, c) != 1 {
		t.Fatalf("initial read: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}

	// 2. Lazy Invalidate() bypasses the 60s CacheFresh window on next Get without advancing clock.
	src.mu.Lock()
	src.batch = []string{"entry-v2"}
	src.mu.Unlock()
	c.Invalidate()
	if got, err := c.Get(ctx, time.Second, errSlow); err != nil || !slices.Equal(got, []string{"entry-v2"}) || src.readCount(t, c) != 2 {
		t.Fatalf("after Invalidate: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}

	// 3. NotifyChange() refreshes asynchronously immediately and updates Cached() without advancing clock.
	src.mu.Lock()
	src.batch = []string{"entry-v3-after-mark-wrong"}
	src.mu.Unlock()
	c.NotifyChange(ctx)
	if src.readCount(t, c) != 3 {
		t.Fatalf("after NotifyChange: reads=%d, want 3", src.readCount(t, c))
	}
	if got := c.Cached(ctx); !slices.Equal(got, []string{"entry-v3-after-mark-wrong"}) {
		t.Fatalf("Cached after NotifyChange = %v, want v3", got)
	}

	// 4. Normal 60s CacheFresh still holds after NotifyChange completes.
	src.advance(59 * time.Second)
	if got, err := c.Get(ctx, time.Second, errSlow); err != nil || !slices.Equal(got, []string{"entry-v3-after-mark-wrong"}) || src.readCount(t, c) != 3 {
		t.Fatalf("within 60s after NotifyChange: got=%v err=%v reads=%d", got, err, src.readCount(t, c))
	}

	// 5. Burst of NotifyChange calls during an in-flight read coalesces into exactly one follow-up read,
	// while Cached() keeps serving the same-generation batch (stale-while-revalidate) and Get() waits for the new batch.
	started := make(chan struct{})
	release := make(chan struct{})
	src.mu.Lock()
	src.batch = []string{"entry-v4-mid"}
	src.onRead = func(n int) {
		if n == 4 {
			close(started)
			<-release
		}
	}
	src.mu.Unlock()

	c.NotifyChange(ctx)
	<-started
	// While the live invalidation read is in flight on the same config generation, Cached() must NOT return empty.
	if got := c.Cached(ctx); !slices.Equal(got, []string{"entry-v3-after-mark-wrong"}) {
		t.Fatalf("Cached during in-flight NotifyChange = %v, want retained v3", got)
	}
	src.mu.Lock()
	src.batch = []string{"entry-v5-coalesced"}
	src.mu.Unlock()
	// Fire 3 rapid notifications while read #4 is blocked.
	c.NotifyChange(ctx)
	c.NotifyChange(ctx)
	c.NotifyChange(ctx)

	// Start Get() while read #4 is still blocked; it must wait and return the final post-burst batch.
	getDone := make(chan []string, 1)
	go func() {
		b, err := c.Get(ctx, 2*time.Second, errSlow)
		if err != nil {
			t.Errorf("Get during in-flight NotifyChange failed: %v", err)
		}
		getDone <- b
	}()
	close(release)

	if got := <-getDone; !slices.Equal(got, []string{"entry-v5-coalesced"}) {
		t.Fatalf("after coalesced burst: got=%v, want v5", got)
	}
	if n := src.readCount(t, c); n != 5 {
		t.Fatalf("coalesced burst read count = %d, want 5 (1 in-flight + 1 coalesced follow-up)", n)
	}

	// 5b. Unlike data invalidation, a configuration generation change must NOT serve old-generation entries via Cached().
	genStarted := make(chan struct{})
	genRelease := make(chan struct{})
	src.mu.Lock()
	src.gen++
	src.batch = []string{"entry-new-gen"}
	src.onRead = func(n int) {
		if n == 6 {
			close(genStarted)
			<-genRelease
		}
	}
	src.mu.Unlock()
	if got := c.Cached(ctx); len(got) != 0 {
		t.Fatalf("Cached after config gen bump = %v, want empty", got)
	}
	<-genStarted
	close(genRelease)
	if src.readCount(t, c) != 6 {
		t.Fatalf("config gen read count = %d, want 6", src.readCount(t, c))
	}

	// 6. Failure on NotifyChange keeps prior good batch and enters normal 10s backoff;
	// a new NotifyChange can still preempt backoff immediately once healthy again.
	src.mu.Lock()
	src.onRead = nil
	src.batch, src.failed = nil, true
	src.mu.Unlock()
	c.NotifyChange(ctx)
	if src.readCount(t, c) != 7 || c.Failures() != 1 {
		t.Fatalf("failed NotifyChange: reads=%d failures=%d", src.readCount(t, c), c.Failures())
	}
	if got := c.Cached(ctx); !slices.Equal(got, []string{"entry-new-gen"}) {
		t.Fatalf("retained batch after failed NotifyChange = %v", got)
	}
	src.advance(9 * time.Second)
	if _, _ = c.Get(ctx, time.Second, errSlow); src.readCount(t, c) != 7 {
		t.Fatalf("backoff fired early: reads=%d, want 7", src.readCount(t, c))
	}
	src.mu.Lock()
	src.batch, src.failed = []string{"entry-v6-recovered"}, false
	src.mu.Unlock()
	c.NotifyChange(ctx)
	if src.readCount(t, c) != 8 || c.Failures() != 0 {
		t.Fatalf("recovery NotifyChange: reads=%d failures=%d", src.readCount(t, c), c.Failures())
	}
	if got := c.Cached(ctx); !slices.Equal(got, []string{"entry-v6-recovered"}) {
		t.Fatalf("recovered batch = %v, want v6", got)
	}
}

// TestBatchCacheNotifyChangeCancellation verifies that NotifyChange respects cancellation
// of its long-lived runtime context: already-canceled contexts do not start a read, and
// canceling mid-read propagates to the read function and skips queued follow-up reads.
func TestBatchCacheNotifyChangeCancellation(t *testing.T) {
	started := make(chan struct{})
	canceledInRead := make(chan bool, 1)
	var readsMu sync.Mutex
	reads := 0
	c := NewBatchCache(
		func(ctx context.Context) ([]string, bool) {
			readsMu.Lock()
			reads++
			n := reads
			readsMu.Unlock()
			if n == 1 {
				close(started)
				<-ctx.Done()
				canceledInRead <- true
				return nil, true
			}
			return []string{"unexpected"}, false
		},
		func() uint64 { return 1 },
		func(b []string) bool { return len(b) > 0 },
		nil,
	)

	preCanceled, cancelPre := context.WithCancel(context.Background())
	cancelPre()
	c.NotifyChange(preCanceled)
	readsMu.Lock()
	if reads != 0 {
		t.Fatalf("pre-canceled NotifyChange started %d reads, want 0", reads)
	}
	readsMu.Unlock()

	runCtx, cancelRun := context.WithCancel(context.Background())
	c.NotifyChange(runCtx)
	<-started
	// Queue a follow-up refresh with the same runtime context, then cancel it.
	c.NotifyChange(runCtx)
	cancelRun()

	if !<-canceledInRead {
		t.Fatal("in-flight NotifyChange read did not observe ctx cancellation")
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelWait()
	if err := c.Wait(waitCtx); err != nil {
		t.Fatalf("Wait after cancel: %v", err)
	}
	readsMu.Lock()
	defer readsMu.Unlock()
	if reads != 1 {
		t.Fatalf("reads after canceled follow-up = %d, want 1", reads)
	}
}
