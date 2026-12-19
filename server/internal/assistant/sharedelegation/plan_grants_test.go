package sharedelegation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type fakePlanIssuer struct {
	called bool
	params assistantwire.ShareIssuePlanGrantsParams
	res    assistantwire.ShareIssuePlanGrantsResult
	err    error
}

func (f *fakePlanIssuer) IssueSharePlanGrants(_ context.Context, p assistantwire.ShareIssuePlanGrantsParams) (assistantwire.ShareIssuePlanGrantsResult, error) {
	f.called = true
	f.params = p
	return f.res, f.err
}

type fakeOriginReader struct {
	origin *db.TaskPlanShareOrigin
	err    error
}

func (f fakeOriginReader) TaskPlanShareOrigin(context.Context, string) (*db.TaskPlanShareOrigin, error) {
	return f.origin, f.err
}

func TestPlanGrantBookOneTimeExpiryAndDrop(t *testing.T) {
	var book PlanGrantBook
	exp := time.Now().Add(5 * time.Minute)
	book.Set("plan-1", 0, "todo_a", "tok-a", exp)
	// Write-once: overwrite attempt must not replace token.
	book.Set("plan-1", 0, "todo_a", "tok-other", exp)

	req, ok := book.Take("plan-1", 0, "todo_a")
	if !ok || req.Kind != devicewire.ShareDelegationPlanStart || req.Token != "tok-a" ||
		req.PlanID != "plan-1" || req.TaskIndex != 0 || req.TodoID != "todo_a" {
		t.Fatalf("Take #1 = %+v, %v", req, ok)
	}
	// Second Take fails (one-time consume).
	if _, ok := book.Take("plan-1", 0, "todo_a"); ok {
		t.Fatal("Take #2 succeeded on already-consumed grant")
	}

	// Expired grant is rejected.
	book.Set("plan-1", 1, "todo_exp", "tok-exp", time.Now().Add(-time.Second))
	if _, ok := book.Take("plan-1", 1, "todo_exp"); ok {
		t.Fatal("expired grant was returned")
	}

	// Drop removes unconsumed grant (e.g., before retry / on old node).
	book.Set("plan-1", 2, "todo_drop", "tok-drop", exp)
	book.Drop("plan-1", 2, "todo_drop")
	if _, ok := book.Take("plan-1", 2, "todo_drop"); ok {
		t.Fatal("dropped grant was returned")
	}
}

func TestIssuePlanGrantsOriginPropagationAndFailClosed(t *testing.T) {
	items := []assistantwire.SharePlanStartItem{{TaskIndex: 0, TodoID: "todo_1"}}
	ctx := assistantwire.WithSharePlanStartProof(context.Background(), "proof-1")

	t.Run("origin lookup error fails closed without calling hub", func(t *testing.T) {
		issuer := &fakePlanIssuer{}
		var book PlanGrantBook
		reason := IssuePlanGrants(ctx, issuer, fakeOriginReader{err: errors.New("db down")}, &book, "plan-1", items)
		if issuer.called || reason != "origin_lookup_error" {
			t.Fatalf("expected fail-closed without hub call: called=%v reason=%q", issuer.called, reason)
		}
		if _, ok := book.Take("plan-1", 0, "todo_1"); ok {
			t.Fatal("must not record grant when origin lookup failed")
		}
	})

	t.Run("recorded origin forwarded to center hub and issued grants stored", func(t *testing.T) {
		exp := time.Now().Add(5 * time.Minute)
		issuer := &fakePlanIssuer{res: assistantwire.ShareIssuePlanGrantsResult{
			Issued: true,
			Grants: []assistantwire.ShareIssuedPlanGrant{{TaskIndex: 0, TodoID: "todo_1", Token: "grant-tok-1", ExpiresAt: exp}},
		}}
		var book PlanGrantBook
		reason := IssuePlanGrants(ctx, issuer, fakeOriginReader{
			origin: &db.TaskPlanShareOrigin{PlanID: "plan-1", Issuer: "hub-1", OwnerSubject: "sub-a"},
		}, &book, "plan-1", items)
		if reason != "" || !issuer.called || issuer.params.OriginIssuer != "hub-1" || issuer.params.OriginOwnerSubject != "sub-a" {
			t.Fatalf("unexpected issuer params: reason=%q called=%v params=%+v", reason, issuer.called, issuer.params)
		}
		req, ok := book.Take("plan-1", 0, "todo_1")
		if !ok || req.Token != "grant-tok-1" || req.Kind != devicewire.ShareDelegationPlanStart {
			t.Fatalf("expected stored grant, got %+v, %v", req, ok)
		}
	})

	t.Run("unattended plan with no origin still requests Step 2 grants", func(t *testing.T) {
		exp := time.Now().Add(5 * time.Minute)
		issuer := &fakePlanIssuer{res: assistantwire.ShareIssuePlanGrantsResult{
			Issued: true,
			Grants: []assistantwire.ShareIssuedPlanGrant{{TaskIndex: 0, TodoID: "todo_1", Token: "grant-unattended", ExpiresAt: exp}},
		}}
		var book PlanGrantBook
		reason := IssuePlanGrants(ctx, issuer, fakeOriginReader{origin: nil}, &book, "plan-u", items)
		if reason != "" || !issuer.called || issuer.params.OriginIssuer != "" || issuer.params.OriginOwnerSubject != "" {
			t.Fatalf("unexpected unattended params: reason=%q params=%+v", reason, issuer.params)
		}
		req, ok := book.Take("plan-u", 0, "todo_1")
		if !ok || req.Token != "grant-unattended" {
			t.Fatalf("expected unattended plan grant, got %+v, %v", req, ok)
		}
	})

	t.Run("cross-owner origin_mismatch stores no grant", func(t *testing.T) {
		issuer := &fakePlanIssuer{res: assistantwire.ShareIssuePlanGrantsResult{Issued: false, Reason: "origin_mismatch"}}
		var book PlanGrantBook
		reason := IssuePlanGrants(ctx, issuer, fakeOriginReader{
			origin: &db.TaskPlanShareOrigin{PlanID: "plan-1", Issuer: "hub-1", OwnerSubject: "sub-a"},
		}, &book, "plan-1", items)
		if reason != "origin_mismatch" {
			t.Fatalf("reason = %q, want origin_mismatch", reason)
		}
		if _, ok := book.Take("plan-1", 0, "todo_1"); ok {
			t.Fatal("origin_mismatch must not store any grant")
		}
	})
}

func TestConsumeTaskDelegationOneTimeNoRetryNoFallback(t *testing.T) {
	var book PlanGrantBook
	exp := time.Now().Add(5 * time.Minute)
	book.Set("plan-1", 0, "todo_1", "tok-1", exp)

	// Retry drops grant and returns false (never falls back).
	var shareDel *devicewire.ShareDelegationRequest
	if _, ok := ConsumeTaskDelegation(&shareDel, &book, "plan-1", 0, "todo_1", true, false, true); ok {
		t.Fatal("retry must not consume plan grant")
	}
	if _, ok := book.Take("plan-1", 0, "todo_1"); ok {
		t.Fatal("retry must drop leftover grant")
	}

	// Old node drops grant and returns false.
	book.Set("plan-1", 1, "todo_old", "tok-old", exp)
	if _, ok := ConsumeTaskDelegation(&shareDel, &book, "plan-1", 1, "todo_old", false, false, false); ok {
		t.Fatal("old node without todo_creation_id.v1 must not consume plan grant")
	}
	if _, ok := book.Take("plan-1", 1, "todo_old"); ok {
		t.Fatal("old node must drop grant")
	}

	// First dispatch on new node consumes plan grant once; inner retry gets nothing (no fallback).
	book.Set("plan-1", 2, "todo_2", "tok-2", exp)
	got, ok := ConsumeTaskDelegation(&shareDel, &book, "plan-1", 2, "todo_2", false, false, true)
	if !ok || got.Kind != devicewire.ShareDelegationPlanStart || got.Token != "tok-2" || got.TodoID != wireids.TodoID("todo_2") {
		t.Fatalf("first dispatch = %+v, %v", got, ok)
	}
	if _, ok := ConsumeTaskDelegation(&shareDel, &book, "plan-1", 2, "todo_2", false, false, true); ok {
		t.Fatal("second dispatch (inner retry) must not get grant or fall back")
	}
}
