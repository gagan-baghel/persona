package attentionmode

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The attention mode's test hooks (#7891): what only the root's tests take of the component, because those tests
// still run it through the whole Service (the fake hub's profile, the low-distraction switch and phone_notify). Each
// goes when the last root test that uses it moves into this package (docs/server/architecture.md "The assistant root
// package"). The component's own code and tests keep its unexported names; a hook production code could name by
// accident can never be deleted.

// UseModeClock makes the mode read now instead of the wall clock, and forgets the cached mode.
func (c *Component) UseModeClock(now func() time.Time) {
	c.clock.mu.Lock()
	c.clock.now = now
	c.clock.cached = nil
	c.clock.mu.Unlock()
}

// PutMode stores a as the mode, as the PUT route does once it has checked what the user set.
func (c *Component) PutMode(ctx context.Context, a assistantwire.Attention) error {
	return c.putAttention(ctx, a)
}

// StoredMode is the mode as stored, its end not applied.
func (c *Component) StoredMode(ctx context.Context) assistantwire.Attention {
	return c.attentionStored(ctx)
}

// EndIfDue is one turn of Loop: a stored mode whose time is over goes back to normal, and the answer is when the one
// in force ends (zero: none in force).
func (c *Component) EndIfDue(ctx context.Context) time.Time { return c.attentionDue(ctx) }
