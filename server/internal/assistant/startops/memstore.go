package startops

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// DefaultMaxMemoryEntries caps the in-memory receipt table.
const DefaultMaxMemoryEntries = 4096

// MemStore implements Store for tests, including deterministic slot switches.
type MemStore struct {
	mu      sync.Mutex
	now     func() time.Time
	maxSize int
	ops     map[proto.StartOpID]db.AssistantStartOp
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
		ops:     make(map[proto.StartOpID]db.AssistantStartOp),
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

func cloneOp(op db.AssistantStartOp) *db.AssistantStartOp {
	cp := op
	if op.Result != nil {
		cp.Result = append([]byte(nil), op.Result...)
	}
	return &cp
}

func isUnfinished(op db.AssistantStartOp) bool {
	return op.State == db.AssistantStartOpPending ||
		(op.State == db.AssistantStartOpUnknown && !op.RecoveredAt.IsZero() && len(op.Result) == 0)
}

// BeginAssistantStartOp atomically claims op.OpID.
func (m *MemStore) BeginAssistantStartOp(_ context.Context, op db.AssistantStartOp) (*db.AssistantStartOp, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ops == nil {
		m.ops = make(map[proto.StartOpID]db.AssistantStartOp)
	}
	if existing, ok := m.ops[op.OpID]; ok {
		return cloneOp(existing), false, nil
	}
	m.evictLocked()
	now := m.nowTime()
	stored := db.AssistantStartOp{
		OpID:      op.OpID,
		Caller:    op.Caller,
		Digest:    op.Digest,
		State:     db.AssistantStartOpPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	m.ops[op.OpID] = stored
	return cloneOp(stored), true, nil
}

// AssistantStartOp returns the stored receipt or nil when absent.
func (m *MemStore) AssistantStartOp(_ context.Context, opID proto.StartOpID) (*db.AssistantStartOp, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opID]
	if !ok {
		return nil, nil
	}
	if op.State != db.AssistantStartOpUnknown || len(op.Result) > 0 {
		op.RecoveredAt = time.Time{}
	}
	return cloneOp(op), nil
}

// BindAssistantStartTarget mirrors the database's conditional write.
func (m *MemStore) BindAssistantStartTarget(_ context.Context, opID proto.StartOpID, machine wireids.MachineID) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op := m.ops[opID]
	if op.State != db.AssistantStartOpPending || op.TargetMachineID != "" || machine == "" {
		return false, nil
	}
	op.TargetMachineID, op.UpdatedAt = machine, m.nowTime()
	m.ops[opID] = op
	return true, nil
}

// FinishAssistantStartOp writes a final or unknown outcome once over an unfinished receipt.
func (m *MemStore) FinishAssistantStartOp(_ context.Context, opID proto.StartOpID, state db.AssistantStartOpState, result []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opID]
	if !ok || !isUnfinished(op) {
		return nil
	}
	op.State = state
	if len(result) > 0 {
		op.Result = append([]byte(nil), result...)
	} else {
		op.Result = nil
	}
	op.RecoveredAt = time.Time{}
	op.UpdatedAt = m.nowTime()
	m.ops[opID] = op
	return nil
}

// ForgetAssistantStartOp deletes an unfinished receipt so a retry can claim and run again.
func (m *MemStore) ForgetAssistantStartOp(_ context.Context, opID proto.StartOpID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opID]
	if !ok || !isUnfinished(op) {
		return nil
	}
	delete(m.ops, opID)
	return nil
}

// ReconcileAssistantStartOp upgrades an unknown receipt to done once the node confirms the conversation started.
func (m *MemStore) ReconcileAssistantStartOp(_ context.Context, opID proto.StartOpID, machine wireids.MachineID, result []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opID]
	if !ok || op.State != db.AssistantStartOpUnknown || machine == "" || op.TargetMachineID != machine {
		return nil
	}
	op.State = db.AssistantStartOpDone
	if len(result) > 0 {
		op.Result = append([]byte(nil), result...)
	} else {
		op.Result = nil
	}
	op.RecoveredAt = time.Time{}
	op.UpdatedAt = m.nowTime()
	m.ops[opID] = op
	return nil
}

// DeleteExpiredAssistantStartOp deletes one non-pending receipt created at or before the cutoff.
func (m *MemStore) DeleteExpiredAssistantStartOp(_ context.Context, opID proto.StartOpID, before time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	op, ok := m.ops[opID]
	if !ok || op.State == db.AssistantStartOpPending || op.CreatedAt.After(before.UTC()) {
		return false, nil
	}
	delete(m.ops, opID)
	return true, nil
}

// RecoverAssistantStartOps marks every pending receipt as unknown with recovered_at = now.
func (m *MemStore) RecoverAssistantStartOps(_ context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.nowTime()
	for k, op := range m.ops {
		if op.State != db.AssistantStartOpPending {
			continue
		}
		op.State = db.AssistantStartOpUnknown
		op.RecoveredAt = now
		op.UpdatedAt = now
		m.ops[k] = op
	}
	return nil
}

// CleanupAssistantStartOps removes non-pending receipts created at or before the retention cutoff.
func (m *MemStore) CleanupAssistantStartOps(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := before.UTC()
	for k, op := range m.ops {
		if op.State != db.AssistantStartOpPending && !op.CreatedAt.After(cutoff) {
			delete(m.ops, k)
		}
	}
	return nil
}

func (m *MemStore) evictLocked() {
	limit := m.limit()
	for len(m.ops) >= limit {
		var oldestKey proto.StartOpID
		var oldestAt time.Time
		found := false
		for k, op := range m.ops {
			if op.State == db.AssistantStartOpPending {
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
