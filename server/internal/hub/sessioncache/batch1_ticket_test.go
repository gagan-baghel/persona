package sessioncache

import (
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// These tests cover the per-session read-invalidation ticket (hub-late-read). A ticket is minted before a remote
// read; every clear / rewind / delete / structural history switch invalidates older tickets, and that invalidation
// survives the entry being deleted or evicted.

func TestReadTicketLateWriteAfterClearIsRejected(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}

	// H1 read starts before the clear.
	t1 := c.BeginRead(k)

	// The clear lands while H1 is in flight and removes the entry + bumps the fence.
	c.Invalidate(k.machineID, k.sessionID)

	// A fresh H2 read after the clear starts and commits.
	t2 := c.BeginRead(k)
	h2 := latestPage("h2", false, assistantItem(2, "new"))
	if !c.StoreRead(k, t2, session, Query{}, h2) {
		t.Fatal("post-clear read ticket must commit")
	}

	// The stale H1 answer arrives late and must not replace H2.
	h1 := latestPage("h1", false, assistantItem(1, "old"))
	if c.StoreRead(k, t1, session, Query{}, h1) {
		t.Fatal("late write-back after clear must be rejected by the ticket")
	}
	got, ok := c.Lookup(k, session, Query{})
	if !ok {
		t.Fatal("H2 entry must remain cached")
	}
	if got.History() != "h2" || len(got.Items()) != 1 || got.Items()[0].Text != "new" {
		t.Fatalf("late H1 write polluted the cache: %+v", got)
	}
}

func TestReadTicketInvalidationSurvivesEviction(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	c.Store(k, session, Query{}, latestPage("h1", false, assistantItem(1, "one")))

	t1 := c.BeginRead(k)
	c.Invalidate(k.machineID, k.sessionID) // fence bumped, entry deleted

	// A later entry is inserted and then evicted by the ordinary LRU path; the fence must survive.
	c.insertLocked(&entry{key: k, history: "h2", rev: 1, items: []proto.Item{assistantItem(2, "two")}, coveredTo: 2})
	c.mu.Lock()
	c.deleteLocked(k)
	c.mu.Unlock()

	if c.TicketValid(k, t1) {
		t.Fatal("ticket must stay invalid after the entry is deleted/evicted")
	}
	h1 := latestPage("h1", false, assistantItem(1, "old"))
	if c.StoreRead(k, t1, session, Query{}, h1) {
		t.Fatal("eviction must not resurrect an invalidated ticket")
	}
}

func TestReadTicketOfflineStaleFallbackAfterClearServesNothing(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	seed := latestPage("h1", false, userItem(1, "secret-before-clear"), assistantItem(2, "secret-answer"))
	c.Store(k, session, Query{}, seed)

	// The remote read begins, then the node disconnects and the user clears the session.
	ticket := c.BeginRead(k)
	c.Invalidate(k.machineID, k.sessionID)

	// The error path's offline fallback must not hand back the cleared content.
	if p, ok := c.StaleRead(k, session, Query{}, ticket); ok {
		t.Fatalf("stale fallback after clear must be refused, got %d items", len(p.Items()))
	}
}

func TestReadTicketOfflineStaleWithoutInvalidationStillServes(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	seed := latestPage("h1", false, userItem(1, "q"), assistantItem(2, "a"))
	c.Store(k, session, Query{}, seed)

	ticket := c.BeginRead(k)
	// No clear / rewrite: the machine just went offline. The ticket remains valid.
	p, ok := c.StaleRead(k, session, Query{}, ticket)
	if !ok || !p.Stale() || len(p.Items()) != 2 {
		t.Fatalf("ordinary offline stale fallback must still work: %+v ok=%v", p, ok)
	}
}

func TestReadTicketStructuralSwitchInvalidatesOldTicket(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	c.Store(k, session, Query{}, latestPage("h1", false, assistantItem(1, "one")))

	old := c.BeginRead(k)
	// A push on a new history generation is a structural switch.
	c.ApplyPush(k, session, NewSpan("h2", nil, ptr(2), nil), false, []proto.Item{assistantItem(2, "two")})

	late := latestPage("h1", false, assistantItem(1, "late-old"))
	if c.StoreRead(k, old, session, Query{}, late) {
		t.Fatal("an old ticket must not commit after a structural history switch")
	}
}

func TestReadTicketConcurrentInvalidateAndWriteRace(t *testing.T) {
	var c Cache
	k := keyOf("m", "s")
	session := Session{listed: true, rev: 1}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				tk := c.BeginRead(k)
				if i%2 == 0 {
					c.Invalidate(k.machineID, k.sessionID)
				}
				page := latestPage("h", false, assistantItem(i%50+1, "x"))
				_ = c.StoreRead(k, tk, session, Query{}, page)
				_, _ = c.StaleRead(k, session, Query{}, tk)
			}
		}(g)
	}
	wg.Wait()
}
