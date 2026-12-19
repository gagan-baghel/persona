package sharedelegation

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const planGrantBookMaxEntries = 512

type planGrantKey struct {
	planID    string
	taskIndex int
	todoID    string
}

type planGrantEntry struct {
	token     string
	expiresAt time.Time
}

// PlanGrantBook keeps Step 2 one-time plan-card Start grants strictly in memory.
// Restarting the manager drops all entries; expired or missing grants fail closed
// to unbound sessions and never fall back to Step 1 candidates.
type PlanGrantBook struct {
	mu      sync.Mutex
	entries map[planGrantKey]planGrantEntry
}

// Set stores a one-time grant for (planID, taskIndex, todoID). Entries are write-once.
func (b *PlanGrantBook) Set(planID string, taskIndex int, todoID, token string, expiresAt time.Time) {
	if b == nil || planID == "" || taskIndex < 0 || todoID == "" || token == "" {
		return
	}
	now := time.Now()
	if !expiresAt.After(now) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.entries == nil {
		b.entries = map[planGrantKey]planGrantEntry{}
	}
	for k, e := range b.entries {
		if !e.expiresAt.After(now) {
			delete(b.entries, k)
		}
	}
	key := planGrantKey{planID: planID, taskIndex: taskIndex, todoID: todoID}
	if _, exists := b.entries[key]; exists {
		return
	}
	if len(b.entries) >= planGrantBookMaxEntries {
		var oldestKey planGrantKey
		var oldestAt time.Time
		first := true
		for k, e := range b.entries {
			if first || e.expiresAt.Before(oldestAt) {
				oldestKey, oldestAt, first = k, e.expiresAt, false
			}
		}
		if !first {
			delete(b.entries, oldestKey)
		}
	}
	b.entries[key] = planGrantEntry{token: token, expiresAt: expiresAt}
}

// Take atomically pops and returns a live Step 2 delegation request for the item.
func (b *PlanGrantBook) Take(planID string, taskIndex int, todoID string) (devicewire.ShareDelegationRequest, bool) {
	if b == nil || planID == "" || taskIndex < 0 || todoID == "" {
		return devicewire.ShareDelegationRequest{}, false
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	key := planGrantKey{planID: planID, taskIndex: taskIndex, todoID: todoID}
	e, ok := b.entries[key]
	if !ok {
		return devicewire.ShareDelegationRequest{}, false
	}
	delete(b.entries, key)
	if !e.expiresAt.After(now) {
		return devicewire.ShareDelegationRequest{}, false
	}
	return devicewire.ShareDelegationRequest{
		Kind:      devicewire.ShareDelegationPlanStart,
		Token:     e.token,
		PlanID:    devicewire.SharePlanID(planID),
		TaskIndex: taskIndex,
		TodoID:    wireids.TodoID(todoID),
	}, true
}

// Drop deletes any unconsumed grant for the item (used on retry, failure, or old nodes).
func (b *PlanGrantBook) Drop(planID string, taskIndex int, todoID string) {
	if b == nil || planID == "" || taskIndex < 0 || todoID == "" {
		return
	}
	b.mu.Lock()
	delete(b.entries, planGrantKey{planID: planID, taskIndex: taskIndex, todoID: todoID})
	b.mu.Unlock()
}

// PlanGrantIssuer requests one-time Step 2 grants from the center hub.
type PlanGrantIssuer interface {
	IssueSharePlanGrants(context.Context, assistantwire.ShareIssuePlanGrantsParams) (assistantwire.ShareIssuePlanGrantsResult, error)
}

// PlanOriginReader loads the recorded plan originator from the manager database.
type PlanOriginReader interface {
	TaskPlanShareOrigin(ctx context.Context, planID string) (*db.TaskPlanShareOrigin, error)
}

// IssuePlanGrants consumes the request-scoped SharePlanStartProof on the center hub
// and records the returned short-lived item grants in memory. If reading the recorded
// plan origin fails, it fails closed without calling the hub.
func IssuePlanGrants(ctx context.Context, issuer PlanGrantIssuer, origins PlanOriginReader, book *PlanGrantBook, planID string, items []assistantwire.SharePlanStartItem) string {
	proof := assistantwire.SharePlanStartProofOf(ctx)
	if proof == "" || issuer == nil || origins == nil || book == nil || planID == "" || len(items) == 0 {
		return ""
	}
	origin, err := origins.TaskPlanShareOrigin(ctx, planID)
	if err != nil {
		return "origin_lookup_error"
	}
	params := assistantwire.ShareIssuePlanGrantsParams{
		Proof:  proof,
		PlanID: devicewire.SharePlanID(planID),
		Items:  items,
	}
	if origin != nil {
		params.OriginIssuer = origin.Issuer
		params.OriginOwnerSubject = origin.OwnerSubject
	}
	bctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	res, err := issuer.IssueSharePlanGrants(bctx, params)
	if err != nil {
		return "hub_error"
	}
	if !res.Issued {
		return res.Reason
	}
	for _, g := range res.Grants {
		book.Set(planID, g.TaskIndex, string(g.TodoID), g.Token, g.ExpiresAt)
	}
	return ""
}

// ConsumeTaskDelegation selects the delegation request for a single node dispatch.
// Retries, reconnect replays, and un-upgraded nodes always drop any plan grant
// and never obtain ownership or fall back to Step 1 candidates.
func ConsumeTaskDelegation(shareDel **devicewire.ShareDelegationRequest, grants *PlanGrantBook, planID string, taskIndex int, todoID string, retry, reconnectReplay, supportsTodoCap bool) (devicewire.ShareDelegationRequest, bool) {
	if retry || reconnectReplay || !supportsTodoCap {
		grants.Drop(planID, taskIndex, todoID)
		return devicewire.ShareDelegationRequest{}, false
	}
	if shareDel != nil && *shareDel != nil {
		req := **shareDel
		if req.Kind == devicewire.ShareDelegationPlanStart {
			*shareDel = nil
		}
		return req, true
	}
	return grants.Take(planID, taskIndex, todoID)
}
