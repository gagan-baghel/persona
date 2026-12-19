package devicelist_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/devicelist"
)

func TestDevicesListCacheWindow(t *testing.T) {
	now := time.Now()
	c := devicelist.New[string](func() time.Time { return now })
	ctx := devicelist.WithCachedDevices(t.Context())
	value := "first"
	reads := 0
	fetch := func(context.Context) (string, error) {
		reads++
		return value, nil
	}
	require := func(want string, calls int) {
		t.Helper()
		got, err := c.Read(ctx, fetch)
		if err != nil || got != want || reads != calls {
			t.Fatalf("read = %q, %v after %d calls; want %q after %d calls", got, err, reads, want, calls)
		}
	}
	require("first", 1)
	value = "second"
	now = now.Add(3*time.Second - time.Millisecond)
	require("first", 1)
	now = now.Add(time.Millisecond)
	require("second", 2)
}

func TestDevicesListCacheSharesFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := devicelist.New[string](time.Now)
		cached := devicelist.WithCachedDevices(t.Context())
		ctx, cancel := context.WithCancel(cached)
		defer cancel()
		gate := make(chan struct{})
		var reads atomic.Int32
		fetch := func(ctx context.Context) (string, error) {
			reads.Add(1)
			select {
			case <-gate:
				return "shared", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		first := make(chan error, 1)
		go func() {
			_, err := c.Read(ctx, fetch)
			first <- err
		}()
		synctest.Wait()
		const callers = 8
		results := make(chan string, callers+1)
		read := func(ctx context.Context) {
			reply, err := c.Read(ctx, fetch)
			if err != nil {
				t.Errorf("read failed: %v", err)
			}
			results <- reply
		}
		for range callers {
			go read(cached)
		}
		synctest.Wait()
		if got := reads.Load(); got != 1 {
			t.Errorf("blocked display reads = %d; want 1", got)
		}
		go read(t.Context())
		synctest.Wait()
		if got := reads.Load(); got != 2 {
			t.Errorf("a live read must start its own call; got %d reads, want 2", got)
		}
		cancel()
		synctest.Wait()
		select {
		case err := <-first:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("canceled caller got %v", err)
			}
		default:
			t.Error("canceled caller is still waiting for the source")
		}
		close(gate)
		for range callers + 1 {
			if got := <-results; got != "shared" {
				t.Errorf("waiting caller got %q", got)
			}
		}
		if got := reads.Load(); got != 2 {
			t.Errorf("reads after release = %d; want 2", got)
		}
	})
}

func TestDevicesListCacheLiveReadsRefill(t *testing.T) {
	c := devicelist.New[string](time.Now)
	ctx := t.Context()
	cached := devicelist.WithCachedDevices(ctx)
	live, optedIn := devicelist.LiveContext(cached)
	if !optedIn {
		t.Fatal("the view did not opt into cached reads")
	}
	var reads int
	value := "first"
	fetch := func(context.Context) (string, error) {
		reads++
		return value, nil
	}
	for _, step := range []struct {
		ctx   context.Context
		value string
		want  string
	}{
		{cached, "first", "first"},
		{cached, "second", "first"},
		{ctx, "second", "second"},
		{live, "latest", "latest"},
		{cached, "unused", "latest"},
	} {
		value = step.value
		if got, err := c.Read(step.ctx, fetch); err != nil || got != step.want {
			t.Fatalf("read = %q, %v; want %q", got, err, step.want)
		}
	}
	if reads != 3 {
		t.Fatalf("source reads = %d; want 3", reads)
	}
}

func TestDevicesListCacheFlightAfterInvalidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := devicelist.New[bool](time.Now)
		gate := make(chan struct{})
		var reads atomic.Int32
		fetch := func(context.Context) (bool, error) {
			if reads.Add(1) == 1 {
				<-gate
				return true, nil
			}
			return false, nil
		}
		ctx := devicelist.WithCachedDevices(t.Context())
		first := make(chan struct{})
		go func() {
			defer close(first)
			_, _ = c.Read(ctx, fetch)
		}()
		synctest.Wait()
		c.Invalidate()
		second := make(chan bool, 1)
		go func() {
			online, _ := c.Read(ctx, fetch)
			second <- online
		}()
		synctest.Wait()
		if got := reads.Load(); got != 2 {
			t.Errorf("reads after invalidation = %d; want a separate flight", got)
		}
		close(gate)
		<-first
		if online := <-second; online {
			t.Error("second caller got the older result")
		}
		if online, err := c.Read(ctx, fetch); online || err != nil || reads.Load() != 2 {
			t.Fatalf("late reply evicted the newer result: online = %v, error = %v after %d reads", online, err, reads.Load())
		}
	})
}
