package runtimesdk

import (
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
