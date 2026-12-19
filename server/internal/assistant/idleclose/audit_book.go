package idleclose

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// AuditMaxEntries bounds both the durable audit history and the in-memory pending outbox.
const AuditMaxEntries = 500

// PendingAudit is one audit entry waiting to be durably finalized or mirrored to the plugin audit log. Its JSON shape
// is the persisted sessions.idle_archive_audit_pending wire format and must stay byte-compatible with older stores.
// The exported name is an alias so the domain-layer rule sees an unexported record (the same pattern as
// approvaldurable.JournalEntry); composite literals and JSON work through the alias.
type PendingAudit = pendingAudit

type pendingAudit struct {
	Entry      assistantwire.IdleArchiveAuditEntry `json:"entry"`
	MirrorOnly bool                                `json:"mirror_only,omitempty"`
}

// AuditQueue is the in-memory pending-outbox and active-attempt state for idle archive audits. It is deliberately
// lock-free: the root audit book's mutex serializes every call (the same lock that guards the loaded history), so the
// index/upsert/track rules stay pure and easy to test.
type AuditQueue struct {
	pending        []pendingAudit
	activeAttempts map[assistantwire.IdleArchiveAuditID]struct{}
}

// PendingIndex returns the index of the pending item with id, or -1.
func (q *AuditQueue) PendingIndex(id assistantwire.IdleArchiveAuditID) int {
	for i := range q.pending {
		if q.pending[i].Entry.ID == id {
			return i
		}
	}
	return -1
}

// Upsert inserts item or replaces the item with the same id. When the outbox is already at its bound, the oldest item
// is evicted first, matching the root's historical FIFO cap.
func (q *AuditQueue) Upsert(item PendingAudit) {
	if idx := q.PendingIndex(item.Entry.ID); idx >= 0 {
		q.pending[idx] = item
		return
	}
	if len(q.pending) >= AuditMaxEntries {
		q.pending = append(q.pending[1:], item)
		return
	}
	q.pending = append(q.pending, item)
}

// Pending returns the live pending slice. The caller holds the audit mutex; callers that need a stable snapshot clone
// it.
func (q *AuditQueue) Pending() []PendingAudit { return q.pending }

// SetPending replaces the pending slice after an in-place compaction.
func (q *AuditQueue) SetPending(pending []PendingAudit) { q.pending = pending }

// TrackAttempt marks a close attempt as active so recovery does not reconcile it while the close is in flight.
func (q *AuditQueue) TrackAttempt(id assistantwire.IdleArchiveAuditID) {
	if q.activeAttempts == nil {
		q.activeAttempts = map[assistantwire.IdleArchiveAuditID]struct{}{}
	}
	q.activeAttempts[id] = struct{}{}
}

// UntrackAttempt removes an active close attempt.
func (q *AuditQueue) UntrackAttempt(id assistantwire.IdleArchiveAuditID) {
	delete(q.activeAttempts, id)
}

// ActiveAttempt reports whether id is currently an in-flight close attempt.
func (q *AuditQueue) ActiveAttempt(id assistantwire.IdleArchiveAuditID) bool {
	_, ok := q.activeAttempts[id]
	return ok
}

// MergeAuditEntries folds the persisted base history, the pending finalizations and an optional upsert into the newest
// AuditMaxEntries entries. Pending and upsert entries replace same-id base rows; a new id is prepended, evicting the
// oldest tail when the bound is exceeded.
func MergeAuditEntries(base []assistantwire.IdleArchiveAuditEntry, pending []assistantwire.IdleArchiveAuditEntry, upsert *assistantwire.IdleArchiveAuditEntry) []assistantwire.IdleArchiveAuditEntry {
	next := make([]assistantwire.IdleArchiveAuditEntry, 0, min(len(base)+len(pending)+1, AuditMaxEntries))
	next = append(next, base...)
	apply := func(e assistantwire.IdleArchiveAuditEntry) {
		for i := range next {
			if next[i].ID == e.ID {
				next[i] = e
				return
			}
		}
		if len(next) >= AuditMaxEntries {
			next = append([]assistantwire.IdleArchiveAuditEntry{e}, next[:AuditMaxEntries-1]...)
		} else {
			next = append([]assistantwire.IdleArchiveAuditEntry{e}, next...)
		}
	}
	for _, p := range pending {
		apply(p)
	}
	if upsert != nil {
		apply(*upsert)
	}
	if len(next) > AuditMaxEntries {
		next = next[:AuditMaxEntries]
	}
	return next
}

// AuditEntrySameOutcome reports whether two audit entries carry the same durable outcome identity: id, outcome, close
// outcome and refusal code. It is used to settle mirrored outbox rows without re-mirroring an unchanged result.
func AuditEntrySameOutcome(a, b assistantwire.IdleArchiveAuditEntry) bool {
	return a.ID == b.ID && a.Outcome == b.Outcome && a.CloseOutcome == b.CloseOutcome && a.RefusalCode == b.RefusalCode
}
