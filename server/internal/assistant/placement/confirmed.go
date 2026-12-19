package placement

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

const confirmedCacheLimit = 4096

// SaveStore persists a serialized placement decision row.
type SaveStore interface {
	PutPlacement(ctx context.Context, row db.PlacementRow) error
}

// ConfirmStore promotes an unconfirmed placement row once a session_id is observed.
type ConfirmStore interface {
	ConfirmPendingPlacement(ctx context.Context, taskID, machine, sessionID string) (bool, error)
}

type confirmedKey struct {
	todoID    string
	machine   string
	sessionID string
}

// ConfirmedCache remembers (todoID, machine, sessionID) triples whose pending
// placement confirmation has already settled, avoiding repeated database
// lookups and row locks on every session-list poll. A new pending placement
// for todoID invalidates its entries.
type ConfirmedCache struct {
	mu      sync.RWMutex
	entries map[confirmedKey]struct{}
	byTodo  map[string][]confirmedKey
}

// Has reports whether (todoID, machine, sessionID) is already settled.
func (c *ConfirmedCache) Has(todoID, machine, sessionID string) bool {
	if c == nil || todoID == "" || machine == "" || sessionID == "" {
		return false
	}
	c.mu.RLock()
	_, ok := c.entries[confirmedKey{todoID: todoID, machine: machine, sessionID: sessionID}]
	c.mu.RUnlock()
	return ok
}

// Mark records (todoID, machine, sessionID) as settled.
func (c *ConfirmedCache) Mark(todoID, machine, sessionID string) {
	if c == nil || todoID == "" || machine == "" || sessionID == "" {
		return
	}
	key := confirmedKey{todoID: todoID, machine: machine, sessionID: sessionID}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; ok {
		return
	}
	if len(c.entries) >= confirmedCacheLimit {
		clear(c.entries)
		clear(c.byTodo)
	}
	if c.entries == nil {
		c.entries = make(map[confirmedKey]struct{})
		c.byTodo = make(map[string][]confirmedKey)
	}
	c.entries[key] = struct{}{}
	c.byTodo[todoID] = append(c.byTodo[todoID], key)
}

// InvalidateTodo clears any settled entries for todoID.
func (c *ConfirmedCache) InvalidateTodo(todoID string) {
	if c == nil || todoID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	keys, ok := c.byTodo[todoID]
	if !ok {
		return
	}
	for _, key := range keys {
		delete(c.entries, key)
	}
	delete(c.byTodo, todoID)
}

// InvalidateIfPending clears settled entries for todoID when pending is true.
func (c *ConfirmedCache) InvalidateIfPending(todoID string, pending bool) {
	if pending {
		c.InvalidateTodo(todoID)
	}
}

// SaveRecord marshals decision, invalidates cached confirmations when pending is
// true, and persists row to store with a bounded write timeout.
func (c *ConfirmedCache) SaveRecord(ctx context.Context, store SaveStore, pending bool, row db.PlacementRow, decision any, logf func(string, ...any)) {
	if pending && row.TaskID != "" {
		c.InvalidateTodo(row.TaskID)
	}
	if store == nil {
		return
	}
	raw, err := json.Marshal(decision)
	if err == nil {
		write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		row.Decision = raw
		err = store.PutPlacement(write, row)
	}
	if err != nil && logf != nil {
		logf("placement %s: save: %v", row.ID, err)
	}
}

// Confirm promotes an unconfirmed placement at most once per (todoID, machine,
// sessionID) until InvalidateTodo(todoID) is called. confirmPlan returns
// (handled, err): handled=true means the plan task was promoted and persisted,
// so the store fallback is skipped. Any non-nil error leaves the triple
// uncached so a later call can retry.
func (c *ConfirmedCache) Confirm(
	ctx context.Context,
	todoID, machine, sessionID string,
	confirmPlan func(context.Context) (handled bool, err error),
	store any,
	logf func(string, ...any),
) {
	if todoID == "" || machine == "" || sessionID == "" || c.Has(todoID, machine, sessionID) {
		return
	}
	write, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	handled, planErr := confirmPlan(write)
	if handled {
		if planErr == nil {
			c.Mark(todoID, machine, sessionID)
		}
		return
	}
	if cs, ok := store.(ConfirmStore); ok {
		if _, err := cs.ConfirmPendingPlacement(write, todoID, machine, sessionID); err != nil {
			if logf != nil {
				logf("placement confirm %s: %v", todoID, err)
			}
			return
		}
	}
	if planErr == nil {
		c.Mark(todoID, machine, sessionID)
	}
}
