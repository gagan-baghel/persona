package sessioncache

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Review thread r4979538295: an explicit from_seq=0 replay must fence older read tickets even when the cache has
// no entry (or the entry was evicted). The replay still seeds the new entry normally; a nil from_seq keeps the
// historical default seeding semantics and does not fence.
func TestReviewFromZeroReplayWithoutEntryFencesOldTicket(t *testing.T) {
	for _, evicted := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-entry", true: "evicted"}[evicted], func(t *testing.T) {
			var c Cache
			k := keyOf("m", "s")
			session := Session{listed: true, rev: 1}

			if evicted {
				c.Store(k, session, Query{}, latestPage("h1", false, assistantItem(1, "one")))
				ticket := c.BeginRead(k)
				c.mu.Lock()
				c.deleteLocked(k) // ordinary eviction removes the entry but keeps the fence record
				c.mu.Unlock()
				if !c.TicketValid(k, ticket) {
					t.Fatal("precondition: ticket should still be valid after a plain eviction")
				}
				replayFromZeroFences(t, &c, k, session, ticket)
				return
			}

			ticket := c.BeginRead(k)
			replayFromZeroFences(t, &c, k, session, ticket)
		})
	}
}

func replayFromZeroFences(t *testing.T, c *Cache, k Key, session Session, ticket Ticket) {
	t.Helper()
	// Explicit from_seq=0 full replay after the old read began, with no live entry to reset.
	c.ApplyPushFrame(k, session, Span{history: "h2", fromSeq: ptr(0), toSeq: ptr(2)},
		false, false, nil, []proto.Item{assistantItem(1, "one"), assistantItem(2, "two")})

	if c.TicketValid(k, ticket) {
		t.Fatal("explicit from_seq=0 replay must invalidate the old ticket even without an entry")
	}
	late := latestPage("h1", false, assistantItem(1, "late"))
	if c.StoreRead(k, ticket, session, Query{}, late) {
		t.Fatal("old StoreRead must be blocked by the from_seq=0 fence")
	}
	if p, ok := c.StaleRead(k, session, Query{}, ticket); ok {
		t.Fatalf("old StaleRead must be blocked by the from_seq=0 fence, got %d items", len(p.Items()))
	}
	// Normal seeding is preserved: the replay frame is now cached.
	got, ok := c.Lookup(k, session, Query{})
	if !ok {
		t.Fatal("the from_seq=0 replay must still seed the cache entry")
	}
	if got.History() != "h2" || len(got.Items()) != 2 {
		t.Fatalf("replay seed wrong: history=%q items=%d", got.History(), len(got.Items()))
	}
}

// A nil from_seq on an empty cache is the ordinary initial seed and must not fence a pre-existing ticket.
func TestReviewNilFromZeroDefaultSeedDoesNotFence(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	ticket := c.BeginRead(k)

	c.ApplyPushFrame(k, session, Span{history: "h1", toSeq: ptr(2)},
		false, false, nil, []proto.Item{assistantItem(1, "one"), assistantItem(2, "two")})

	if !c.TicketValid(k, ticket) {
		t.Fatal("a default (nil from_seq) seed must preserve the existing ticket semantics")
	}
	if _, ok := c.Lookup(k, session, Query{}); !ok {
		t.Fatal("default seed must populate the cache")
	}
}
