package undelivered

import (
	"context"
	"time"
)

// The kept messages' test hooks (#7891): what only the root's integration tests take of the book, because they still
// keep, send and look for a message through the whole Service. Each goes when the last root test that uses it moves
// into this package (docs/server/architecture.md "The assistant root package"). The names are the component's own: a
// hook production code could name by accident can never be deleted.

// RunKeptPass is one pass of Loop at now: each conversation's oldest due message is tried, and the next ones while
// they go in.
func (c *Component) RunKeptPass(ctx context.Context, now time.Time) { c.undeliveredPass(ctx, now) }

// SendKeptOf sends conversation id's waiting messages in order until one does not go in, as a pass does for a due
// conversation, and returns the machine of the last one tried.
func (c *Component) SendKeptOf(ctx context.Context, id string) string {
	return c.undeliveredSend(ctx, id)
}

// UpdateKeptHeld changes kept message mid of conversation sid and saves it; the book's lock is held.
func (c *Component) UpdateKeptHeld(sid, mid string, f func(*KeptMessage)) error {
	return c.updateKeptLocked(sid, mid, f)
}

// ChangeKept changes kept message mid of conversation sid under the book's lock and saves it.
func (c *Component) ChangeKept(sid, mid string, f func(*KeptMessage)) error {
	c.undelivered.mu.Lock()
	defer c.undelivered.mu.Unlock()
	return c.updateKeptLocked(sid, mid, f)
}

// KeptCountOf is how many messages conversation id has kept.
func (c *Component) KeptCountOf(id string) int { return c.undeliveredCount(id) }

// DropKeptOf takes message id of conversation sid off the list and saves the list.
func (c *Component) DropKeptOf(sid, id string) bool { return c.undeliveredDrop(sid, id) }

// DeliverKeptNow makes one try of kept message k, as a pass does, and says whether its outcome is in doubt.
func (c *Component) DeliverKeptNow(ctx context.Context, k KeptMessage) (doubt bool, err error) {
	doubt, _, err = c.deliverKept(ctx, k)
	return doubt, err
}

// KeptSignedOutErr is the error a try of a message from a signed-out device ends with.
func (c *Component) KeptSignedOutErr() error { return errKeptSignedOut }

// KeptCompactionWait is the wait before the next try of a message its compacting conversation refused.
func (c *Component) KeptCompactionWait() time.Duration { return undeliveredCompactionFallback }

// RecordRevocationOnly records that device credential id was signed out, without failing the messages kept from it
// (CredentialRevoked does both).
func (c *Component) RecordRevocationOnly(id string) {
	c.undelivered.mu.Lock()
	defer c.undelivered.mu.Unlock()
	c.undelivered.recordRevocationLocked(id)
}

// TryInDoubt says whether k's latest try may have gone in and nobody said to send it again, so it is only looked for.
func (k KeptMessage) TryInDoubt() bool { return k.inDoubt() }
