package durablehistory

import "time"

// The root package's history tests set and read the book through these; they go as those tests move here.

// UseClock makes c read the time from now (nil: the clock).
func UseClock(c *Component, now func() time.Time) {
	c.history.mu.Lock()
	c.history.now = now
	c.history.mu.Unlock()
}

// WithBookLocked runs fn with c's book locked, so a test moves the time its clock reads without a race.
func WithBookLocked(c *Component, fn func()) {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	fn()
}

// Retrying says whether a failed store of machine's conversation session waits for its retry.
func Retrying(c *Component, machine, session string) bool {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	_, ok := c.history.retry[searchKey{machine, session}]
	return ok
}

// MarkProbed records that the sweep asked the source of machine's conversation session at at.
func MarkProbed(c *Component, machine, session string, at time.Time) {
	c.history.mu.Lock()
	defer c.history.mu.Unlock()
	if c.history.probed == nil {
		c.history.probed = map[searchKey]time.Time{}
	}
	c.history.probed[searchKey{machine, session}] = at
}

// BoundDurableReads bounds c's durable reads made for a waiting reader by d instead of the default.
func BoundDurableReads(c *Component, d time.Duration) {
	c.history.mu.Lock()
	c.history.durableRead = d
	c.history.mu.Unlock()
}

// OnStored tells done how each background store of a page a reader fetched ends.
func OnStored(c *Component, done func(error)) {
	c.history.mu.Lock()
	c.history.remembered = func(_ searchKey, err error) { done(err) }
	c.history.mu.Unlock()
}

// Storing is how many page stores are in flight.
func Storing(c *Component) int { return c.history.persisting.Len() }
