package histguard

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestPersistGateDeduplicatesKeyAndWakesOnRelease(t *testing.T) {
	var gate PersistGate[string]

	release, ok := gate.TryAcquire("m1/s1")
	if !ok || release == nil {
		t.Fatal("first TryAcquire failed")
	}
	if got := gate.Len(); got != 1 {
		t.Fatalf("Len() = %d, want 1", got)
	}

	// Duplicate key is rejected and records contention.
	if r2, ok := gate.TryAcquire("m1/s1"); ok || r2 != nil {
		t.Fatal("duplicate key TryAcquire succeeded")
	}

	var wakes atomic.Int32
	wake := func() { wakes.Add(1) }
	release(wake)
	release(wake) // idempotent: must not double-wake or double-release

	if got := gate.Len(); got != 0 {
		t.Fatalf("Len() after release = %d, want 0", got)
	}
	if got := wakes.Load(); got != 1 {
		t.Fatalf("wake count = %d, want 1", got)
	}

	// Re-acquiring after release succeeds and does not wake when uncontended.
	release2, ok := gate.TryAcquire("m1/s1")
	if !ok {
		t.Fatal("TryAcquire after release failed")
	}
	release2(wake)
	if got := wakes.Load(); got != 1 {
		t.Fatalf("uncontended release invoked wake: got %d, want 1", got)
	}
}

func TestPersistGateCapsConcurrentPersists(t *testing.T) {
	var gate PersistGate[string]

	r1, ok := gate.TryAcquire("m1/s1")
	if !ok {
		t.Fatal("slot 1 acquire failed")
	}
	r2, ok := gate.TryAcquire("m1/s2")
	if !ok {
		t.Fatal("slot 2 acquire failed")
	}
	if got := gate.Len(); got != DefaultMaxPersists {
		t.Fatalf("Len() = %d, want %d", got, DefaultMaxPersists)
	}

	// A third distinct conversation is deferred while both slots are active.
	if r3, ok := gate.TryAcquire("m1/s3"); ok || r3 != nil {
		t.Fatal("third distinct key bypassed concurrency cap")
	}

	var wakes atomic.Int32
	r1(func() { wakes.Add(1) })
	if got := wakes.Load(); got != 1 {
		t.Fatalf("expected wake after contended slot freed, got %d", got)
	}

	r3, ok := gate.TryAcquire("m1/s3")
	if !ok {
		t.Fatal("third key should acquire once a slot frees")
	}
	r2(func() { wakes.Add(1) })
	r3(func() { wakes.Add(1) })
	if got := gate.Len(); got != 0 {
		t.Fatalf("Len() after all releases = %d, want 0", got)
	}
}

func TestPersistGateConcurrentStress(t *testing.T) {
	var gate PersistGate[int]
	var active atomic.Int32
	var maxActive atomic.Int32
	var wg sync.WaitGroup

	for worker := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 200 {
				key := (id + i) % 5
				release, ok := gate.TryAcquire(key)
				if !ok {
					continue
				}
				cur := active.Add(1)
				for {
					prev := maxActive.Load()
					if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
						break
					}
				}
				active.Add(-1)
				release(nil)
			}
		}(worker)
	}
	wg.Wait()

	if got := maxActive.Load(); got > DefaultMaxPersists {
		t.Fatalf("observed %d concurrent persists, cap is %d", got, DefaultMaxPersists)
	}
	if got := gate.Len(); got != 0 {
		t.Fatalf("Len() after stress = %d, want 0", got)
	}
}
