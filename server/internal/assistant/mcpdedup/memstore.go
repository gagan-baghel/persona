package mcpdedup

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// DefaultMaxMemoryEntries caps the fallback in-memory receipt table when no Postgres store is attached.
const DefaultMaxMemoryEntries = 4096

type opKey struct {
	machine string
	session string
	opID    string
}

// MemStore is an in-memory implementation of Store used as the fallback when a manager runs without a Postgres
// database (unit tests) and for deterministic restart/recovery tests. All fields are unexported.
type MemStore struct {
	mu      sync.Mutex
	now     func() time.Time
	maxSize int
	ops     map[opKey]db.MCPCallOp
}

// NewMemStore returns an initialized MemStore using now (or time.Now when nil) and maxSize (or
// DefaultMaxMemoryEntries when <= 0).
func NewMemStore(now func() time.Time, maxSize int) *MemStore {
	if now == nil {
		now = time.Now
	}
	if maxSize <= 0 {
		maxSize = DefaultMaxMemoryEntries
	}
	return &MemStore{
		now:     now,
		maxSize: maxSize,
		ops:     make(map[opKey]db.MCPCallOp),
	}
}

func (m *MemStore) nowTime() time.Time {
	if m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func (m *MemStore) limit() int {
	if m.maxSize > 0 {
		return m.maxSize
	}
	return DefaultMaxMemoryEntries
}

func cloneOp(op db.MCPCallOp) *db.MCPCallOp {
	cp := op
	if op.Result != nil {
		cp.Result = append(json.RawMessage(nil), op.Result...)
	}
	if op.RecoveredAt != nil {
		t := *op.RecoveredAt
		cp.RecoveredAt = &t
	}
	return &cp
}

func isUnfinished(op db.MCPCallOp) bool {
	return op.State == db.MCPCallOpPending ||
		(op.State == db.MCPCallOpUnknown && op.RecoveredAt != nil && len(op.Result) == 0)
}

// BeginMCPCallOp atomically claims (MachineID, SessionID, OpID).
func (m *MemStore) BeginMCPCallOp(_ context.Context, op db.MCPCallOp) (*db.MCPCallOp, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ops == nil {
		m.ops = make(map[opKey]db.MCPCallOp)
	}
	key := opKey{machine: op.MachineID, session: op.SessionID, opID: op.OpID}
	if existing, ok := m.ops[key]; ok {
		return cloneOp(existing), false, nil
	}
	m.evictLocked()
	now := m.nowTime()
	stored := db.MCPCallOp{
		MachineID: op.MachineID,
		SessionID: op.SessionID,
		OpID:      op.OpID,
		Digest:    op.Digest,
		State:     db.MCPCallOpPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.ops[key] = stored
	return cloneOp(stored), true, nil
}

// MCPCallOp returns the stored receipt or nil when absent.
func (m *MemStore) MCPCallOp(_ context.Context, machineID, sessionID, opID string) (*db.MCPCallOp, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opKey{machine: machineID, session: sessionID, opID: opID}]
	if !ok {
		return nil, nil
	}
	if op.State != db.MCPCallOpUnknown || len(op.Result) > 0 {
		op.RecoveredAt = nil
	}
	return cloneOp(op), nil
}

// FinishMCPCallOp writes a final or unknown outcome once over an unfinished receipt.
func (m *MemStore) FinishMCPCallOp(_ context.Context, machineID, sessionID, opID, state string, result json.RawMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := opKey{machine: machineID, session: sessionID, opID: opID}
	op, ok := m.ops[key]
	if !ok || !isUnfinished(op) {
		return nil
	}
	op.State = state
	if len(result) > 0 {
		op.Result = append(json.RawMessage(nil), result...)
	} else {
		op.Result = nil
	}
	op.RecoveredAt = nil
	op.UpdatedAt = m.nowTime()
	m.ops[key] = op
	return nil
}

// ForgetMCPCallOp deletes an unfinished receipt so a retry can claim and run again.
func (m *MemStore) ForgetMCPCallOp(_ context.Context, machineID, sessionID, opID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := opKey{machine: machineID, session: sessionID, opID: opID}
	op, ok := m.ops[key]
	if ok && isUnfinished(op) {
		delete(m.ops, key)
	}
	return nil
}

// DeleteExpiredMCPCallOp deletes one non-pending receipt created at or before the cutoff.
func (m *MemStore) DeleteExpiredMCPCallOp(_ context.Context, machineID, sessionID, opID string, before time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := opKey{machine: machineID, session: sessionID, opID: opID}
	op, ok := m.ops[key]
	if !ok || op.State == db.MCPCallOpPending || op.CreatedAt.After(before.UTC()) {
		return false, nil
	}
	delete(m.ops, key)
	return true, nil
}

// RecoverMCPCallOps marks every pending receipt as unknown with recovered_at = now.
func (m *MemStore) RecoverMCPCallOps(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.nowTime()
	for key, op := range m.ops {
		if op.State != db.MCPCallOpPending {
			continue
		}
		t := now
		op.State = db.MCPCallOpUnknown
		op.RecoveredAt = &t
		op.UpdatedAt = now
		m.ops[key] = op
	}
	return nil
}

// CleanupMCPCallOps removes non-pending receipts created at or before the retention cutoff.
func (m *MemStore) CleanupMCPCallOps(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := before.UTC()
	for key, op := range m.ops {
		if op.State != db.MCPCallOpPending && !op.CreatedAt.After(cutoff) {
			delete(m.ops, key)
		}
	}
	return nil
}

func (m *MemStore) evictLocked() {
	limit := m.limit()
	for len(m.ops) >= limit {
		var oldestKey opKey
		var oldestAt time.Time
		found := false
		for k, op := range m.ops {
			if op.State == db.MCPCallOpPending {
				continue
			}
			if !found || op.CreatedAt.Before(oldestAt) {
				oldestKey, oldestAt, found = k, op.CreatedAt, true
			}
		}
		if !found {
			return
		}
		delete(m.ops, oldestKey)
	}
}
