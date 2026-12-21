package sessioncache

import (
	"fmt"
	"testing"
)

// Review thread r4979538333: the bounded invalidation map must not resurrect an old ticket when its fence record
// is evicted by overflow. The test takes a ticket, invalidates the key, forces the cap with fresh records so the
// key is the actually-evicted oldest record, then proves the old ticket cannot StoreRead or StaleRead write back,
// while a ticket minted after the overflow still writes and reads.
func TestReviewFenceOverflowDoesNotResurrectOldTicket(t *testing.T) {
	var c Cache
	k0 := Key{machineID: "m", sessionID: "s0"}
	session := Session{listed: true, rev: 1}

	old := c.BeginRead(k0) // epoch 0, global 0, minted before the invalidation
	c.bumpFenceLocked(k0)  // k0 now has fence epoch 1

	// Force hard-cap eviction with recent records (the TTL sweep cannot reclaim them).
	for i := 0; i < maxFenceKeys+2; i++ {
		c.bumpFenceLocked(Key{machineID: "m", sessionID: fmt.Sprintf("overflow-%d", i)})
	}

	c.mu.Lock()
	_, k0FencePresent := c.fences[k0]
	gen := c.generation
	c.mu.Unlock()
	if k0FencePresent {
		t.Fatal("precondition failed: k0 (oldest) should have been evicted by the cap")
	}
	t.Logf("overflow evicted k0; cache generation=%d fences=%d", gen, len(c.fences))

	// The evicted fence must not make the pre-invalidation ticket valid again.
	if c.TicketValid(k0, old) {
		t.Fatal("old ticket is valid after its fence record was evicted (resurrected)")
	}

	// The stale late write must be rejected and must not populate the cache.
	stale := latestPage("h-old", false, assistantItem(1, "stale"))
	if c.StoreRead(k0, old, session, Query{}, stale) {
		t.Fatal("old ticket StoreRead committed after fence overflow")
	}
	if _, ok := c.Lookup(k0, session, Query{}); ok {
		t.Fatal("rejected old StoreRead must not leave a stale entry")
	}

	// A fresh ticket after the overflow can write the current page.
	fresh := c.BeginRead(k0)
	current := latestPage("h-new", false, assistantItem(2, "current"))
	if !c.StoreRead(k0, fresh, session, Query{}, current) {
		t.Fatal("a ticket minted after overflow must still commit")
	}
	if got, ok := c.Lookup(k0, session, Query{}); !ok || got.History() != "h-new" {
		t.Fatalf("fresh ticket write must be readable: ok=%v got=%+v", ok, got)
	}

	// With a live entry now present, the old ticket's offline stale fallback must still be refused (not an empty-cache pass).
	if p, ok := c.StaleRead(k0, session, Query{}, old); ok {
		t.Fatalf("old ticket StaleRead must be rejected after overflow, got %d items", len(p.Items()))
	}
	// The fresh ticket remains usable for reads.
	if p, ok := c.StaleRead(k0, session, Query{}, fresh); ok && len(p.Items()) == 0 {
		t.Fatal("fresh ticket stale read returned an empty page")
	}
}

// After an overflow generation bump, tickets minted afterwards remain valid for their current fence.
func TestReviewFenceOverflowNewTicketsStillWork(t *testing.T) {
	var c Cache
	for i := 0; i < maxFenceKeys+2; i++ {
		c.bumpFenceLocked(Key{machineID: "m", sessionID: fmt.Sprintf("k%d", i)})
	}
	k := Key{machineID: "m", sessionID: "k100"}
	ticket := c.BeginRead(k)
	if !c.TicketValid(k, ticket) {
		t.Fatal("a ticket minted after the overflow generation bump must be valid")
	}
}
