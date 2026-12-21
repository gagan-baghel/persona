package searchindex

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The chat search index's test hooks (#7891): what only the root's integration tests take of the component, because
// they still run the index through the whole Service (search_index_test.go, search_deleted_test.go,
// background_pool_test.go, owner_agent_words_test.go, logical_renumber_test.go). Each goes when the last root test that
// uses it moves into this package (docs/server/architecture.md "The assistant root package"). The names are the
// component's own: a hook production code could name by accident can never be deleted.

// The types those tests name: a page of a conversation as its computer answers it, how far the index has read a
// conversation, a search's answer and what the index keeps in the database.
type (
	IndexPage   = searchPage
	IndexCursor = searchCursor
	IndexAnswer = searchAnswer
	IndexStore  = searchStore
)

// UseIndexFakes makes c read a conversation's pages through fetch and keep the index in store, instead of asking the
// computer and the database; a nil one leaves what c had.
func (c *Component) UseIndexFakes(fetch func(ctx context.Context, machine, session string, afterSeq int) (searchPage, error), store searchStore) {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	if fetch != nil {
		c.search.fetch = fetch
	}
	if store != nil {
		c.search.store = store
	}
}

// SweepIndex runs one sweep now, as Loop does, and says how soon the next one is due.
func (c *Component) SweepIndex(ctx context.Context) time.Duration { return c.searchSweep(ctx) }

// ReadIntoIndex reads conversation cs after cur into store, as a sweep does, and says how far it read and whether it
// reached the end.
func (c *Component) ReadIntoIndex(ctx context.Context, store searchStore, cs proto.Session, cur searchCursor, backfill bool) (searchCursor, bool, error) {
	next, done, err := c.searchRead(ctx, store, cs, cur, backfill)
	if errors.Is(err, errSearchYielded) || errors.Is(err, errSearchBudget) {
		return next, false, nil
	}
	return next, done, err
}

// AnswerQuery is the search for q with the route's default limit, before the answer's deletion check.
func (c *Component) AnswerQuery(ctx context.Context, q string) searchAnswer {
	return c.searchChats(ctx, q, searchLimit)
}

// IndexCursorAt is a cursor that has read history up to seq afterSeq.
func IndexCursorAt(history string, afterSeq int) searchCursor {
	return searchCursor{history: history, afterSeq: afterSeq}
}

// IndexHistory is the history cursor c has read.
func (c searchCursor) IndexHistory() string { return c.history }

// IndexAfterSeq is the last seq cursor c has read.
func (c searchCursor) IndexAfterSeq() int { return c.afterSeq }

// SetIndexCursor sets how far the index has read machine's conversation session.
func (c *Component) SetIndexCursor(machine, session string, cur searchCursor) {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	c.search.init()
	c.search.cursors[searchKey{machine, session}] = cur
}

// IndexCursorOf is how far the index has read machine's conversation session; false when it holds no cursor of it.
func (c *Component) IndexCursorOf(machine, session string) (searchCursor, bool) {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	cur, ok := c.search.cursors[searchKey{machine, session}]
	return cur, ok
}

// IndexCursorCount is how many conversations the index holds a cursor of.
func (c *Component) IndexCursorCount() int {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	return len(c.search.cursors)
}

// RetryIndexAt makes the next read of machine's conversation session, after a failed one, wait until at.
func (c *Component) RetryIndexAt(machine, session string, at time.Time) {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	c.search.init()
	c.search.retry[searchKey{machine, session}] = at
}

// ClearIndexRetries lets every conversation whose read failed be read again at the next sweep.
func (c *Component) ClearIndexRetries() {
	c.search.mu.Lock()
	defer c.search.mu.Unlock()
	clear(c.search.retry)
}

// IndexLockHeld says whether the index's lock is held right now, which a test asks from inside a call the index makes.
func (c *Component) IndexLockHeld() bool {
	if !c.search.mu.TryLock() {
		return true
	}
	c.search.mu.Unlock()
	return false
}

// DropIndexCursorIfFree forgets the cursor of machine's conversation session, as a deletion that races a sweep does,
// unless the index's lock is held right now; false when it was.
func (c *Component) DropIndexCursorIfFree(machine, session string) bool {
	if !c.search.mu.TryLock() {
		return false
	}
	delete(c.search.cursors, searchKey{machine, session})
	c.search.mu.Unlock()
	return true
}
