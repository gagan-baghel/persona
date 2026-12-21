package runtimesdk

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestEventDedupRepeatedTTLReuseKeepsOrderBounded is the regression test for
// the expired-key path: seen() deleted entries but left the key in order, so
// reusing one key across many TTL cycles grew order without bound.
func TestEventDedupRepeatedTTLReuseKeepsOrderBounded(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	d := newEventDedup(time.Minute, 1024, func() time.Time { return cur })
	const key = "reused-event-key"

	for cycle := 0; cycle < 500; cycle++ {
		d.mark(key)

		d.mu.Lock()
		orderLen, entryLen := len(d.order), len(d.entries)
		d.mu.Unlock()
		if orderLen != 1 || entryLen != 1 {
			t.Fatalf("cycle %d after mark: order=%d entries=%d, want 1/1", cycle, orderLen, entryLen)
		}

		// Advance past the TTL: seen reports expiry and must remove both the
		// entry and its queue node.
		cur = cur.Add(2 * time.Minute)
		if d.seen(key) {
			t.Fatalf("cycle %d: key must be expired after TTL", cycle)
		}
		d.mu.Lock()
		orderLen, entryLen = len(d.order), len(d.entries)
		d.mu.Unlock()
		if orderLen != 0 || entryLen != 0 {
			t.Fatalf("cycle %d after expiry: order=%d entries=%d, want 0/0", cycle, orderLen, entryLen)
		}
	}

	// Re-marking within the TTL must not append a second queue node.
	d.mark(key)
	d.mark(key)
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.order) != 1 || len(d.entries) != 1 {
		t.Fatalf("duplicate in-TTL marks: order=%d entries=%d, want 1/1", len(d.order), len(d.entries))
	}
}

// TestEventDedupExpiryRemovesOnlyExpiredOrderNode checks the queue stays
// consistent when one of several keys expires.
func TestEventDedupExpiryRemovesOnlyExpiredOrderNode(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	d := newEventDedup(time.Minute, 1024, func() time.Time { return cur })

	d.mark("a")
	cur = cur.Add(30 * time.Second)
	d.mark("b")
	cur = cur.Add(31 * time.Second) // a is now past TTL (61s), b is fresh (31s)

	if d.seen("a") {
		t.Fatal("a should be expired")
	}
	if !d.seen("b") {
		t.Fatal("b should still be within TTL")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.order) != 1 || d.order[0] != "b" {
		t.Fatalf("order after a expiry = %#v, want [b]", d.order)
	}
	if _, ok := d.entries["a"]; ok {
		t.Fatal("a entry must be deleted")
	}
	if _, ok := d.entries["b"]; !ok {
		t.Fatal("b entry must remain")
	}
}

func TestSendDedupUnseenExpiresAfterTTL(t *testing.T) {
	cur := time.Unix(1_700_000_000, 0)
	d := newSendDedup(time.Minute, 10, func() time.Time { return cur })

	var calls int
	res, err := d.do(context.Background(), "m1", false, func(context.Context) (SendResult, error) {
		calls++
		return SendResult{OK: true, Queued: false}, nil
	})
	if err != nil || !res.OK || calls != 1 {
		t.Fatalf("initial send: res=%+v err=%v calls=%d", res, err, calls)
	}

	cur = cur.Add(2 * time.Minute)
	res, err = d.do(context.Background(), "m1", true, func(context.Context) (SendResult, error) {
		calls++
		return SendResult{OK: true, Queued: true}, nil
	})
	if err != nil || !res.OK || !res.Queued || calls != 2 {
		t.Fatalf("post-TTL send_unseen: res=%+v err=%v calls=%d, want Queued=true calls=2", res, err, calls)
	}
}

func TestSendDedupCapacityDoesNotEvictInFlight(t *testing.T) {
	d := newSendDedup(time.Minute, 2, time.Now)

	m1Started := make(chan struct{})
	allowM1 := make(chan struct{})
	var releaseOnce sync.Once
	releaseM1 := func() { releaseOnce.Do(func() { close(allowM1) }) }
	t.Cleanup(releaseM1)

	var m1Calls atomic.Int32
	g1Done := make(chan error, 1)
	go func() {
		_, err := d.do(context.Background(), "m1", false, func(context.Context) (SendResult, error) {
			m1Calls.Add(1)
			close(m1Started)
			<-allowM1
			return SendResult{OK: true}, nil
		})
		g1Done <- err
	}()
	<-m1Started

	// Insert two settled entries so total entries exceed max=2 while m1 is still in flight.
	for _, key := range []string{"m2", "m3"} {
		if _, err := d.do(context.Background(), key, false, func(context.Context) (SendResult, error) {
			return SendResult{OK: true}, nil
		}); err != nil {
			t.Fatalf("send %s: %v", key, err)
		}
	}

	// Duplicate m1 while original m1 is still running must coalesce instead of re-executing.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	g2Done := make(chan error, 1)
	go func() {
		_, err := d.do(ctx, "m1", false, func(context.Context) (SendResult, error) {
			m1Calls.Add(1)
			return SendResult{OK: true}, nil
		})
		g2Done <- err
	}()

	// Let both finish; check m1 still mapped before release.
	d.mu.Lock()
	_, m1Present := d.entries["m1"]
	d.mu.Unlock()
	if !m1Present {
		releaseM1()
		<-g1Done
		<-g2Done
		t.Fatalf("in-flight entry m1 was evicted before settling (calls=%d)", m1Calls.Load())
	}

	releaseM1()
	if err := <-g1Done; err != nil {
		t.Fatalf("g1 err: %v", err)
	}
	if err := <-g2Done; err != nil {
		t.Fatalf("g2 err: %v", err)
	}
	if got := m1Calls.Load(); got != 1 {
		t.Fatalf("m1 handler executed %d times, want 1", got)
	}

	d.mu.Lock()
	entryCount := len(d.entries)
	d.mu.Unlock()
	if entryCount > 2 {
		t.Fatalf("settled entry count = %d, want <= 2", entryCount)
	}
}

func TestSendDedupPanicEvictsEntryAndAllowsRetry(t *testing.T) {
	d := newSendDedup(time.Minute, 10, time.Now)

	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_, _ = d.do(context.Background(), "m-panic", false, func(context.Context) (SendResult, error) {
			panic("boom")
		})
	}()
	if !panicked {
		t.Fatal("expected panic from fn to propagate")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	res, err := d.do(ctx, "m-panic", false, func(context.Context) (SendResult, error) {
		return SendResult{OK: true}, nil
	})
	if err != nil || !res.OK {
		t.Fatalf("retry after panic: res=%+v err=%v, want OK=true nil", res, err)
	}
}
