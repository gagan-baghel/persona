package db

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPreparedApprovalsAtMostOnceClaimAndLifecycle(t *testing.T) {
	ctx := context.Background()
	d, err := Open(ctx, migratedDatabase(t, ManagerSet), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	created := time.Now().UTC().Truncate(time.Microsecond)
	expires := created.Add(24 * time.Hour)
	envelope := []byte(`{"version":1,"family":"extmgr.connector","tool_name":"mail_send","canonical_args":{"subject":"Hi"}}`)

	if err := d.SavePreparedApproval(ctx, "ix_claim_once", created, expires, "extmgr.connector", "mail_send", "mac", "s1", "tok-1", envelope); err != nil {
		t.Fatalf("SavePreparedApproval: %v", err)
	}

	// Concurrent claims must allow at most one winner.
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, _, err := d.ClaimPreparedApprovalExecution(ctx, "ix_claim_once", created, created.Add(time.Minute))
			if err != nil {
				t.Errorf("ClaimPreparedApprovalExecution: %v", err)
				return
			}
			if claimed {
				winners.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := winners.Load(); got != 1 {
		t.Fatalf("concurrent claim winners = %d, want 1", got)
	}

	// Executing row shows up in startup interrupted-execution scan.
	var executingIDs []string
	if err := d.ScanPreparedApprovalsByState(ctx, PreparedApprovalExecuting, func(id string, _, _ time.Time, _ []byte) error {
		executingIDs = append(executingIDs, id)
		return nil
	}); err != nil {
		t.Fatalf("ScanPreparedApprovalsByState: %v", err)
	}
	if len(executingIDs) != 1 || executingIDs[0] != "ix_claim_once" {
		t.Fatalf("executing scan = %v, want [ix_claim_once]", executingIDs)
	}

	// Second claim sees executing and fails closed.
	claimed, state, err := d.ClaimPreparedApprovalExecution(ctx, "ix_claim_once", created, created.Add(2*time.Minute))
	if err != nil || claimed || state != PreparedApprovalExecuting {
		t.Fatalf("second claim = (claimed=%v, state=%q, err=%v), want (false, executing, nil)", claimed, state, err)
	}

	// Transition to failed (uncertain) is terminal; subsequent finishes do not overwrite it.
	if err := d.FinishPreparedApproval(ctx, "ix_claim_once", created, PreparedApprovalFailed); err != nil {
		t.Fatalf("FinishPreparedApproval(failed): %v", err)
	}
	if err := d.FinishPreparedApproval(ctx, "ix_claim_once", created, PreparedApprovalCompleted); err != nil {
		t.Fatalf("FinishPreparedApproval(completed): %v", err)
	}
	gotState, _, _, _, found, err := d.GetPreparedApproval(ctx, "ix_claim_once")
	if err != nil || !found || gotState != PreparedApprovalFailed {
		t.Fatalf("state after terminal finish = (%q, found=%v, err=%v), want failed", gotState, found, err)
	}

	// Expired pending row cannot be claimed.
	expCreated := created.Add(time.Second)
	expDeadline := expCreated.Add(time.Minute)
	if err := d.SavePreparedApproval(ctx, "ix_expired", expCreated, expDeadline, "assistant.setting", "persona_settings", "mac", "s1", "tok-2", envelope); err != nil {
		t.Fatalf("SavePreparedApproval(expired): %v", err)
	}
	claimed, state, err = d.ClaimPreparedApprovalExecution(ctx, "ix_expired", expCreated, expDeadline.Add(time.Second))
	if err != nil || claimed || state != PreparedApprovalPending {
		t.Fatalf("expired claim = (claimed=%v, state=%q, err=%v), want (false, pending, nil)", claimed, state, err)
	}

	// Expiry extension persists updated deadline and envelope.
	newDeadline := expCreated.Add(24 * time.Hour)
	if err := d.UpdatePreparedApprovalExpiry(ctx, "ix_expired", expCreated, newDeadline, envelope); err != nil {
		t.Fatalf("UpdatePreparedApprovalExpiry: %v", err)
	}
	_, _, gotExpires, _, found, err := d.GetPreparedApproval(ctx, "ix_expired")
	if err != nil || !found || !gotExpires.Equal(newDeadline) {
		t.Fatalf("updated expires = (%v, found=%v, err=%v), want %v", gotExpires, found, err, newDeadline)
	}
}
