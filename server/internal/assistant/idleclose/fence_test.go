package idleclose

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestCloseFenceAcquireReleaseWakesWaiters(t *testing.T) {
	b := &CloseFenceBook{}
	release := b.Acquire([]SessionKey{{"m", "s1"}})

	if !b.Active("m", "s1") {
		t.Fatal("fence should be active after acquire")
	}
	if ch := b.For("m", "s1"); ch == nil {
		t.Fatal("For should return the fence channel")
	}

	released := make(chan struct{})
	go func() {
		if err := b.Wait(context.Background(), "m", "s1"); err != nil {
			t.Errorf("Wait: %v", err)
		}
		close(released)
	}()

	select {
	case <-released:
		t.Fatal("Wait returned before release")
	case <-time.After(20 * time.Millisecond):
	}

	release()
	select {
	case <-released:
	case <-time.After(time.Second):
		t.Fatal("Wait did not return after release")
	}
	if b.Active("m", "s1") {
		t.Fatal("fence should be gone after release")
	}

	// Release is idempotent and must not close the channel twice.
	release()
}

func TestCloseFenceSharedChannelAcrossKeys(t *testing.T) {
	b := &CloseFenceBook{}
	release := b.Acquire([]SessionKey{{"m", "s1"}, {"m", "s2"}})
	defer release()

	ch1 := b.For("m", "s1")
	ch2 := b.For("m", "s2")
	if ch1 == nil || ch1 != ch2 {
		t.Fatalf("both keys must share one channel: %p %p", ch1, ch2)
	}
}

func TestCloseFenceEmptySessionIDIgnored(t *testing.T) {
	b := &CloseFenceBook{}
	release := b.Acquire([]SessionKey{{"m", ""}, {"m", "s1"}})
	defer release()

	if b.For("m", "") != nil {
		t.Fatal("empty session id must not be fenced")
	}
	if !b.Active("m", "s1") {
		t.Fatal("non-empty key should still be fenced")
	}
}

func TestCloseFenceEmptyMachineScansBySessionID(t *testing.T) {
	b := &CloseFenceBook{}
	release := b.Acquire([]SessionKey{{"m1", "s9"}})
	defer release()

	// An empty machine is the cross-machine fallback keyed only by session id.
	if ch := b.For("", "s9"); ch == nil {
		t.Fatal("empty-machine query should find the fence by session id")
	}
	// A concrete different machine must not match an exact key.
	if b.For("m2", "s9") != nil {
		t.Fatal("a different concrete machine must not match")
	}
	if ch := b.ForSessions([]SessionKey{{"", "s9"}}); ch == nil {
		t.Fatal("ForSessions empty-machine pair should scan by sid")
	}
	if ch := b.ForSessions([]SessionKey{{"m2", "s9"}}); ch != nil {
		t.Fatal("ForSessions exact other machine must not match")
	}
}

func TestCloseFenceWaitAlreadyClear(t *testing.T) {
	b := &CloseFenceBook{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := b.Wait(ctx, "m", "missing"); err != nil {
		t.Fatalf("Wait on clear fence: %v", err)
	}
}

func TestCloseFenceWaitCanceled(t *testing.T) {
	b := &CloseFenceBook{}
	release := b.Acquire([]SessionKey{{"m", "s1"}})
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := b.Wait(ctx, "m", "s1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait with canceled ctx = %v, want context.Canceled", err)
	}
}

func TestCloseFenceReleaseKeepsNewerFence(t *testing.T) {
	b := &CloseFenceBook{}
	releaseOld := b.Acquire([]SessionKey{{"m", "s1"}})
	releaseNew := b.Acquire([]SessionKey{{"m", "s1"}})

	// Releasing the stale first handle must not delete the newer fence.
	releaseOld()
	if !b.Active("m", "s1") {
		t.Fatal("stale release must not remove the newer fence")
	}
	releaseNew()
	if b.Active("m", "s1") {
		t.Fatal("newer release should remove the fence")
	}
}

func TestCloseFenceWaitSurvivesReplacedFence(t *testing.T) {
	b := &CloseFenceBook{}
	first := b.Acquire([]SessionKey{{"m", "s1"}})

	done := make(chan error, 1)
	go func() { done <- b.Wait(context.Background(), "m", "s1") }()

	// Replace the fence while the waiter is blocked, then release both.
	second := b.Acquire([]SessionKey{{"m", "s1"}})
	first()
	select {
	case err := <-done:
		t.Fatalf("Wait returned while second fence held: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	second()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Wait did not return after all fences released")
	}
}

func TestCloseFenceConcurrent(t *testing.T) {
	b := &CloseFenceBook{}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			sid := "s" + string(rune('a'+g%4))
			for i := 0; i < 200; i++ {
				key := SessionKey{"m", sid}
				rel := b.Acquire([]SessionKey{key})
				_ = b.For(key[0], key[1])
				_ = b.Active(key[0], key[1])
				rel()
			}
		}(g)
	}
	// Waiters exercise the re-query/select loop concurrently; the short timeout
	// bounds them whether or not they catch a fence.
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
			defer cancel()
			_ = b.Wait(ctx, "m", "s-a")
		}()
	}
	wg.Wait()
}
