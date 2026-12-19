package availability

import "time"

// The availability component's test hooks (#24055): what only the root's integration tests take of its book, which
// they read through the Service. Each goes when the last test that uses it moves into the component.

// WaitTimes is when the owner's message to machine's conversation session came and when the round it came in ended
// (zero while neither happened), which the root's tests wait on.
func (c *Component) WaitTimes(machine, session string) (at, ended time.Time) {
	b := &c.book
	b.mu.Lock()
	defer b.mu.Unlock()
	w := b.waits[[2]string{machine, session}]
	return w.at, w.ended
}

// WaitsOpen is how many of the owner's messages are still without a reply (AvailSeen looks at no session list while
// none is). The name is the component's own: a hook production code could name by accident can never be deleted.
func (c *Component) WaitsOpen() int32 { return c.book.waiting.Load() }
