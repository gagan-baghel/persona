package launcherlist

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// fakeHost is one computer, "server", whose node answers launchers.list with one launcher named name.
type fakeHost struct {
	mu          sync.Mutex
	name        string
	slow        bool // the node answers only when the call gives up
	failRefresh bool // a refresh:true read fails; ordinary reads still answer
	fetch       func(ctx context.Context, refresh bool) (json.RawMessage, error)
	calls       atomic.Int32
}

func (h *fakeHost) Canonical(machine string) string { return machine }
func (h *fakeHost) ConnectedAt(string) time.Time    { return time.Time{} }
func (h *fakeHost) SyncTimeout() time.Duration      { return 10 * time.Second }
func (h *fakeHost) set(f func(h *fakeHost))         { h.mu.Lock(); defer h.mu.Unlock(); f(h) }
func (h *fakeHost) Fetch(ctx context.Context, _, _ string, refresh bool) (json.RawMessage, error) {
	h.calls.Add(1)
	h.mu.Lock()
	name, slow, failRefresh, fetch := h.name, h.slow, h.failRefresh, h.fetch
	h.mu.Unlock()
	if fetch != nil {
		return fetch(ctx, refresh)
	}
	if slow {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if refresh && failRefresh {
		return nil, errors.New("refresh failed")
	}
	return json.RawMessage(`{"launchers":[{"name":"` + name + `"}]}`), nil
}

type testListing struct {
	Launchers []struct {
		Name string `json:"name"`
	} `json:"launchers"`
}

type testRead struct {
	list testListing
	err  error
}

func read(ctx context.Context, c *Cache, h Host) testRead {
	var r testRead
	r.err = c.Read(ctx, h, "server", ReadIn(""), &r.list)
	return r
}

// readBounded reads as the assistant's listLaunchers does: bounded by the list's own timeout.
func readBounded(ctx context.Context, c *Cache, h Host) testRead {
	ctx, cancel := WithBudget(ctx, h.SyncTimeout(), h.SyncTimeout())
	defer cancel()
	return read(ctx, c, h)
}

func (r testRead) want(t *testing.T, name string) {
	t.Helper()
	if r.err != nil || len(r.list.Launchers) != 1 || r.list.Launchers[0].Name != name {
		t.Fatalf("read = %+v, %v; want %q", r.list.Launchers, r.err, name)
	}
}

func testClock(c *Cache) func(time.Duration) {
	var mu sync.Mutex
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	c.UseClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	return func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
}

func TestTimeouts(t *testing.T) {
	t.Run("flight timeout starts a failure window", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := &fakeHost{name: "recovered", slow: true}
			var c Cache
			advance := testClock(&c)
			ctx := context.Background()
			if got := read(ctx, &c, h); !errors.Is(got.err, context.DeadlineExceeded) {
				t.Fatalf("flight timeout = %v, want DeadlineExceeded", got.err)
			}
			h.set(func(h *fakeHost) { h.slow = false })
			if got := read(ctx, &c, h); !errors.Is(got.err, context.DeadlineExceeded) {
				t.Fatalf("read after flight timeout = %v, want DeadlineExceeded", got.err)
			}
			advance(30 * time.Second)
			read(ctx, &c, h).want(t, "recovered")
			if calls := h.calls.Load(); calls != 2 {
				t.Fatalf("RPCs after failure window = %d, want 2", calls)
			}
		})
	})

	// The list's own bound (listLaunchers' launcherSyncTimeout) and the fetch's timeout are equal timers; here the
	// waiter's fires first, as it may on a busy machine. It is the computer's timeout all the same (#22409).
	t.Run("the list's own timeout starts a failure window when the waiter's timer fires first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			released := make(chan struct{})
			h := &fakeHost{name: "recovered"}
			var first atomic.Bool
			h.fetch = func(ctx context.Context, refresh bool) (json.RawMessage, error) {
				if first.CompareAndSwap(false, true) {
					<-released // the fetch notices its own deadline only after the waiter gave up
					return nil, context.DeadlineExceeded
				}
				return json.RawMessage(`{"launchers":[{"name":"recovered"}]}`), nil
			}
			var c Cache
			advance := testClock(&c)
			ctx := context.Background()
			if got := readBounded(ctx, &c, h); !errors.Is(got.err, context.DeadlineExceeded) {
				t.Fatalf("timed out read err = %v, want DeadlineExceeded", got.err)
			}
			close(released)
			synctest.Wait()
			if got := read(ctx, &c, h); !errors.Is(got.err, context.DeadlineExceeded) {
				t.Fatalf("read inside the failure window = %v, want the remembered DeadlineExceeded", got)
			}
			if n := h.calls.Load(); n != 1 {
				t.Fatalf("the node was asked %d times inside the failure window, want 1", n)
			}
			advance(FailureTTL)
			read(ctx, &c, h).want(t, "recovered")
		})
	})

	t.Run("caller deadline does not start a failure window", func(t *testing.T) {
		h := &fakeHost{name: "ok-after-timeout", slow: true}
		var c Cache
		ctx := context.Background()
		readCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancel()

		if got := readBounded(readCtx, &c, h); !errors.Is(got.err, context.DeadlineExceeded) {
			t.Fatalf("timed out read err = %v, want DeadlineExceeded", got.err)
		}

		h.set(func(h *fakeHost) { h.slow = false })

		readBounded(ctx, &c, h).want(t, "ok-after-timeout")
		if calls := h.calls.Load(); calls != 2 {
			t.Fatalf("RPCs = %d, want 2", calls)
		}
	})

	t.Run("failed forced refresh does not cache error or poison subsequent retry", func(t *testing.T) {
		h := &fakeHost{name: "v1", failRefresh: true}
		var c Cache
		ctx := context.Background()

		if err := c.Read(ctx, h, "server", ReadIn("").WithRefresh(true), nil); err == nil {
			t.Fatal("failed refresh unexpectedly succeeded")
		}

		h.set(func(h *fakeHost) { h.failRefresh, h.name = false, "v2" })

		read(ctx, &c, h).want(t, "v2")
		if calls := h.calls.Load(); calls != 2 {
			t.Fatalf("RPCs = %d, want 2", calls)
		}
	})
}
