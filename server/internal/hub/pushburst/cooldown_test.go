package pushburst

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeylessKeyHasNoDelimiterCollisions(t *testing.T) {
	base := KeylessKey("assistant", "m1", "s1", "Done", "all green")
	if KeylessKey("assistant", "m1", "s1", "Done", "all green") != base {
		t.Fatal("same input produced a different key")
	}
	for i, varied := range []CooldownKey{
		KeylessKey("other", "m1", "s1", "Done", "all green"),
		KeylessKey("assistant", "m9", "s1", "Done", "all green"),
		KeylessKey("assistant", "m1", "s9", "Done", "all green"),
		KeylessKey("assistant", "m1", "s1", "Done!", "all green"),
		KeylessKey("assistant", "m1", "s1", "Done", "all red"),
	} {
		if varied == base {
			t.Fatalf("variation %d reused the base key", i)
		}
	}
	nulA := KeylessKey("assistant", "m1", "s1", "a\x00b", "c")
	nulB := KeylessKey("assistant", "m1", "s1", "a", "b\x00c")
	if nulA == nulB {
		t.Fatal("embedded NUL moved the title/body boundary without changing the key")
	}
	slashA := KeylessKey("assistant", "m1", "x/y", "title", "body")
	slashB := KeylessKey("assistant", "m1/x", "y", "title", "body")
	if slashA == slashB {
		t.Fatal("a slash moved the machine/session boundary without changing the key")
	}
}

func TestCooldownReleaseChecksToken(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	var b CooldownBook
	key := KeylessKey("assistant", "m1", "s1", "title", "body")
	first, ok := b.Reserve(now, key)
	if !ok {
		t.Fatal("first reservation was refused")
	}
	b.Settle(first, false)
	failedRetry, ok := b.Reserve(now, key)
	if !ok {
		t.Fatal("failed attempt did not release its reservation")
	}

	now = now.Add(KeylessCooldown)
	newer, ok := b.Reserve(now, key)
	if !ok {
		t.Fatal("expired reservation was not replaceable")
	}
	b.Release(failedRetry)
	if _, ok := b.Reserve(now, key); ok {
		t.Fatal("stale release deleted the newer token")
	}
	b.Settle(newer, false)
}

func cooldownSize(b *CooldownBook) (entries, queued int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.at), len(b.queue)
}

func cooldownContains(b *CooldownBook, key CooldownKey) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.at[key] != nil
}

func TestCooldownCapacityAndExpiry(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	var b CooldownBook
	key := func(i int) CooldownKey {
		return KeylessKey("assistant", "m1", fmt.Sprintf("s-%d", i), "title", "body")
	}
	for i := range MaxCooldownEntries {
		if _, ok := b.Reserve(now, key(i)); !ok {
			t.Fatalf("reservation %d was refused below the cap", i)
		}
		now = now.Add(time.Nanosecond)
	}
	if entries, queued := cooldownSize(&b); entries != MaxCooldownEntries || queued != entries {
		t.Fatalf("at cap: map=%d heap=%d, want %d in both", entries, queued, MaxCooldownEntries)
	}

	extra := key(MaxCooldownEntries)
	if _, ok := b.Reserve(now, extra); !ok {
		t.Fatal("reservation above the cap was refused instead of evicting the oldest")
	}
	if entries, queued := cooldownSize(&b); entries != MaxCooldownEntries || queued != entries {
		t.Fatalf("above cap: map=%d heap=%d, want hard cap %d", entries, queued, MaxCooldownEntries)
	}
	if cooldownContains(&b, key(0)) || !cooldownContains(&b, key(1)) || !cooldownContains(&b, extra) {
		t.Fatal("capacity eviction did not remove exactly the oldest timestamp")
	}

	now = now.Add(KeylessCooldown)
	fresh := key(MaxCooldownEntries + 1)
	if _, ok := b.Reserve(now, fresh); !ok {
		t.Fatal("fresh reservation after expiry was refused")
	}
	if entries, queued := cooldownSize(&b); entries != 1 || queued != 1 || !cooldownContains(&b, fresh) {
		t.Fatalf("after expiry: map=%d heap=%d, want only the fresh entry", entries, queued)
	}
}

func TestCooldownExpiryKeepsLiveEntries(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	var b CooldownBook
	oldKey := KeylessKey("assistant", "m1", "old", "title", "body")
	liveKey := KeylessKey("assistant", "m1", "live", "title", "body")
	if _, ok := b.Reserve(now, oldKey); !ok {
		t.Fatal("old reservation refused")
	}
	now = now.Add(time.Minute)
	if _, ok := b.Reserve(now, liveKey); !ok {
		t.Fatal("live reservation refused")
	}
	now = now.Add(9 * time.Minute)
	newKey := KeylessKey("assistant", "m1", "new", "title", "body")
	if _, ok := b.Reserve(now, newKey); !ok {
		t.Fatal("new reservation refused")
	}
	if cooldownContains(&b, oldKey) || !cooldownContains(&b, liveKey) || !cooldownContains(&b, newKey) {
		t.Fatal("expiry did not preserve exactly the live and new entries")
	}
	if _, ok := b.Reserve(now, liveKey); ok {
		t.Fatal("unexpired entry stopped cooling down after an expiry sweep")
	}
}

func TestCooldownConcurrentReservationAllowsOne(t *testing.T) {
	now := time.Date(2026, 11, 14, 10, 0, 0, 0, time.UTC)
	var b CooldownBook
	key := KeylessKey("assistant", "m1", "s1", "title", "body")
	const workers = 64
	start := make(chan struct{})
	reservations := make(chan CooldownReservation, workers)
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if reservation, ok := b.Reserve(now, key); ok {
				allowed.Add(1)
				reservations <- reservation
			}
		}()
	}
	close(start)
	wg.Wait()
	close(reservations)
	if got := allowed.Load(); got != 1 {
		t.Fatalf("%d concurrent reservations succeeded, want exactly 1", got)
	}
	for reservation := range reservations {
		b.Settle(reservation, true)
	}
	if _, ok := b.Reserve(now, key); ok {
		t.Fatal("the delivered concurrent reservation did not retain the cooldown")
	}
}
