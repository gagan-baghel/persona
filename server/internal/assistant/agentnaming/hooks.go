package agentnaming

import (
	"context"
	"errors"
	"sync"
	"time"
)

// The naming component's test hooks (#7891): what only the root's integration tests take of its book, which they
// seed and read through the Service. Each goes when the last test that uses it moves into the component. The names
// are the component's own: a hook production code could name by accident can never be deleted.

// LedgerRecord is the record the ledger keeps under key (Key) as the book holds it now: the store is not read.
func (c *Component) LedgerRecord(key string) Record {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.records[key]
}

// ReadLedger reads the ledger from the store unless the book holds it already; false when it could not be read.
func (c *Component) ReadLedger(ctx context.Context) bool {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	return c.agentNamesLocked(ctx)
}

// PutLedgerRecord writes r into the ledger under its machine and session, reading the ledger first.
func (c *Component) PutLedgerRecord(ctx context.Context, r Record) error {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.agentNamesLocked(ctx) {
		return errors.New("the naming ledger could not be read")
	}
	return c.putAgentNameLocked(ctx, Key(r.Machine, r.Session), r)
}

// NamingPasses are the naming jobs under way, which a test waits for before its store closes.
func (c *Component) NamingPasses() *sync.WaitGroup { return &c.agentNames.runs }

// SetPassDelay sets how long the background pass waits before it names the next sessions (zero: the production
// delay).
func (c *Component) SetPassDelay(d time.Duration) {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	b.interval = d
}

// PassesIdle says no background pass runs and none is queued, and gives the records the book holds under keys (Key)
// at that same moment: one hold of the lock, so the answer is never half from before a pass and half from after it.
func (c *Component) PassesIdle(keys ...string) (bool, []Record) {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	records := make([]Record, len(keys))
	for i, key := range keys {
		records[i] = b.records[key]
	}
	return !b.running && b.timer == nil, records
}

// StopPassTimer disarms a queued background pass, which a callback already firing sees as retired.
func (c *Component) StopPassTimer() {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
		b.timerSeq++
	}
}

// OnRequestJoined has f called whenever a requested name joins the shared model call (nil: nothing is called).
func (c *Component) OnRequestJoined(f func()) {
	b := &c.agentNames
	b.mu.Lock()
	defer b.mu.Unlock()
	b.requestJoined = f
}

// NamingLockHeld says the book's lock is held at this moment.
func (c *Component) NamingLockHeld() bool {
	if !c.agentNames.mu.TryLock() {
		return true
	}
	c.agentNames.mu.Unlock()
	return false
}

// SetNamingTimeout sets how long a requested name waits for the model, and returns what it was.
func SetNamingTimeout(d time.Duration) time.Duration {
	before := agentNamingTimeout
	agentNamingTimeout = d
	return before
}
