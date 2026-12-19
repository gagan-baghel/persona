package staleread

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

const fresh, stale = time.Minute, 10 * time.Minute

var policy = NewPolicy(fresh, stale, 5*time.Second)

func counted(reads *atomic.Int32, v string, err error) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		reads.Add(1)
		return v, err
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	tick, deadline := time.NewTicker(5*time.Millisecond), time.After(5*time.Second)
	defer tick.Stop()
	for !ok() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal(what)
		}
	}
}

func TestFreshIsAnsweredWithoutARead(t *testing.T) {
	var c Cache[string]
	var reads atomic.Int32
	c.PutAt("k", "kept", time.Now())
	if v, err := c.Get(context.Background(), policy, "k", "k", false, nil, counted(&reads, "new", nil)); v != "kept" || err != nil {
		t.Fatalf("Get = %q, %v; want the fresh result", v, err)
	}
	if reads.Load() != 0 {
		t.Fatal("a fresh result started a read")
	}
}

func TestStaleIsAnsweredAtOnceAndRefreshed(t *testing.T) {
	var c Cache[string]
	var reads atomic.Int32
	c.PutAt("k", "old", time.Now().Add(-2*time.Minute))
	release := make(chan struct{})
	read := func(context.Context) (string, error) {
		reads.Add(1)
		<-release
		return "new", nil
	}
	type answer struct {
		v   string
		err error
	}
	got := make(chan answer, 1)
	go func() {
		v, err := c.Get(context.Background(), policy, "k", "k", false, nil, read)
		got <- answer{v, err}
	}()
	select {
	case a := <-got:
		if a.v != "old" || a.err != nil {
			t.Fatalf("Get = %q, %v; want the stale result at once", a.v, a.err)
		}
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("a stale result waited for the read instead of being answered at once")
	}
	close(release)
	eventually(t, "the background read did not replace the stale result", func() bool {
		v, age, _ := c.Recall("k")
		return v == "new" && age < fresh
	})
	if reads.Load() != 1 {
		t.Fatalf("reads = %d, want 1", reads.Load())
	}
}

func TestTooOldForcedOrUnmatchedWaitsForARead(t *testing.T) {
	var reads atomic.Int32
	for _, tc := range []struct {
		name  string
		age   time.Duration
		force bool
		match func(string) bool
	}{
		{"too old", stale, false, nil},
		{"forced", 0, true, nil},
		{"unmatched", 0, false, func(string) bool { return false }},
	} {
		var c Cache[string]
		c.PutAt("k", "old", time.Now().Add(-tc.age))
		if v, err := c.Get(context.Background(), policy, "k", "k", tc.force, tc.match, counted(&reads, "new", nil)); v != "new" || err != nil {
			t.Fatalf("%s: Get = %q, %v; want a read", tc.name, v, err)
		}
	}
}

func TestAReadOutlivesTheCallerThatGaveUp(t *testing.T) {
	var c Cache[string]
	started, release := make(chan struct{}), make(chan struct{})
	var readCtx atomic.Value
	read := func(ctx context.Context) (string, error) {
		readCtx.Store(ctx)
		close(started)
		<-release
		return "done", ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan error, 1)
	go func() {
		_, err := c.Get(ctx, policy, "k", "k", false, nil, read)
		got <- err
	}()
	<-started
	cancel()
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Fatalf("the caller that gave up got %v, want context.Canceled", err)
	}
	close(release)
	eventually(t, "the read was not remembered after its caller gave up", func() bool {
		v, _, ok := c.Recall("k")
		return ok && v == "done"
	})
	if _, bounded := readCtx.Load().(context.Context).Deadline(); !bounded {
		t.Fatal("the read had no Timeout bound")
	}
}

func TestAFailedReadIsNotRemembered(t *testing.T) {
	var c Cache[string]
	var reads atomic.Int32
	c.PutAt("k", "old", time.Now().Add(-stale))
	if _, err := c.Get(context.Background(), policy, "k", "k", false, nil, counted(&reads, "", errors.New("offline"))); err == nil {
		t.Fatal("a failed read returned no error")
	}
	if v, _, _ := c.Recall("k"); v != "old" {
		t.Fatalf("remembered %q after a failed read, want the old result kept", v)
	}
}

func TestOneReadPerFlightKey(t *testing.T) {
	var c Cache[string]
	var reads atomic.Int32
	release := make(chan struct{})
	read := func(context.Context) (string, error) {
		reads.Add(1)
		<-release
		return "v", nil
	}
	done := make(chan struct{}, 3)
	for range 3 {
		go func() {
			_, _ = c.Get(context.Background(), policy, "k", "k", false, nil, read)
			done <- struct{}{}
		}()
	}
	eventually(t, "no read started", func() bool { return reads.Load() == 1 })
	close(release)
	for range 3 {
		<-done
	}
	if reads.Load() != 1 {
		t.Fatalf("reads = %d, want 1 for one flight key", reads.Load())
	}
}
