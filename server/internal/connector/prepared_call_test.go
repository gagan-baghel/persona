package connector

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPrepareCallApplyOnceAndRecheckDeny(t *testing.T) {
	c := newPolicyFake()
	r, sent := registryWith(t, c, nil)

	prep, immediate := r.PrepareCall(context.Background(), exNote, json.RawMessage(`{"list":"inbox","text":"hello"}`))
	if immediate != nil || prep == nil {
		t.Fatalf("PrepareCall = %+v, %+v; want PreparedAction", prep, immediate)
	}
	if c.runs() != 0 {
		t.Fatalf("PrepareCall ran action before Apply: %d", c.runs())
	}

	res, err := prep.Apply(context.Background(), "ix_1")
	if err != nil || res.IsError {
		t.Fatalf("Apply = %+v, %v", res, err)
	}
	if c.runs() != 1 || len(*sent) != 1 {
		t.Fatalf("runs=%d sent=%d, want 1/1", c.runs(), len(*sent))
	}

	// Second Apply must refuse with ErrAlreadyApplied and not execute again.
	if _, err := prep.Apply(context.Background(), "ix_1"); !errors.Is(err, ErrAlreadyApplied) {
		t.Fatalf("duplicate Apply err = %v, want ErrAlreadyApplied", err)
	}
	if c.runs() != 1 {
		t.Fatalf("duplicate Apply executed action: runs=%d", c.runs())
	}

	// Adding a Deny rule between PrepareCall and Apply must block execution.
	prep2, immediate2 := r.PrepareCall(context.Background(), exNote, json.RawMessage(`{"list":"inbox","text":"blocked"}`))
	if immediate2 != nil || prep2 == nil {
		t.Fatalf("second PrepareCall = %+v, %+v", prep2, immediate2)
	}
	r.mu.Lock()
	r.rules = append(r.rules, Rule{Connector: "example", Action: exNote, Decision: Deny})
	r.mu.Unlock()
	res2, err2 := prep2.Apply(context.Background(), "ix_2")
	if !errors.Is(err2, ErrPrecheckFailed) || !res2.IsError || res2.ErrorKind != proto.ToolErrorDeclined {
		t.Fatalf("Apply after Deny = %+v, %v; want ErrPrecheckFailed/ToolErrorDeclined", res2, err2)
	}
	if c.runs() != 1 {
		t.Fatalf("Apply ran after Deny rule: runs=%d", c.runs())
	}
}

func TestPrepareCallBatchDetachReleasesWaitersAndLateApplyGrantsBatch(t *testing.T) {
	now := pinBatchClock(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	waitFor := countWaiters(t)
	c := newPolicyFake()
	r, _ := registryWith(t, c, nil)
	ctx := ownerIn("conv-batch")
	args := json.RawMessage(`{"list":"todo","text":"first"}`)

	prep, immediate := r.PrepareCall(ctx, exNote, args)
	if immediate != nil || prep == nil || prep.batch == nil {
		t.Fatalf("first PrepareCall = %+v, %+v; want batch PreparedAction", prep, immediate)
	}

	// Sibling call waits on the open batch card.
	siblingDone := make(chan proto.ToolResult, 1)
	go func() {
		_, res := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"second"}`))
		if res == nil {
			t.Error("expected detached sibling to return unanswered result without opening a duplicate card")
			return
		}
		siblingDone <- *res
	}()
	waitFor(1)

	// Detaching after 75s must unblock the sibling call cleanly without hanging for 24h.
	prep.Detach()
	select {
	case res := <-siblingDone:
		if !res.IsError || res.ErrorKind != proto.ToolErrorUnanswered {
			t.Fatalf("sibling after detach = %+v, want ToolErrorUnanswered", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sibling call remained blocked after Detach")
	}

	// Late owner approval executes the first call and opens the 10-minute batch grant.
	*now = now.Add(2 * time.Hour)
	if res, err := prep.Apply(ctx, "ix_batch_late"); err != nil || res.IsError {
		t.Fatalf("late batch Apply = %+v, %v", res, err)
	}
	// A subsequent write within the 10-minute batch TTL goes through without another card.
	prep3, immediate3 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"third"}`))
	if prep3 != nil || immediate3 == nil || immediate3.IsError {
		t.Fatalf("post-late-approval batch write = prep=%+v immediate=%+v; want immediate success", prep3, immediate3)
	}
	if c.runs() != 2 {
		t.Fatalf("runs = %d, want 2 (first + third)", c.runs())
	}
}

func TestRegistryApplyApprovedRechecksPolicyAndStatus(t *testing.T) {
	ctx := context.Background()
	c := newPolicyFake()
	r, sent := registryWith(t, c, nil)

	args := json.RawMessage(`{"list":"inbox","text":"hello"}`)
	res, err := r.ApplyApproved(ctx, "example", exNote, args, LetThrough{Kind: ThroughCard, Summary: "Add hello"})
	if err != nil || res.IsError {
		t.Fatalf("ApplyApproved = (%+v, %v), want success", res, err)
	}
	if c.runs() != 1 || len(*sent) != 1 || (*sent)[0].Through.Kind != ThroughCard {
		t.Fatalf("runs=%d sent=%+v, want 1 run and 1 card ledger entry", c.runs(), *sent)
	}

	// Deny rule added before confirmation must fail precheck and never write.
	r.mu.Lock()
	r.rules = []Rule{{Connector: "example", Action: exNote, Decision: Deny}}
	r.mu.Unlock()
	if _, err := r.ApplyApproved(ctx, "example", exNote, args, LetThrough{Kind: ThroughCard}); !errors.Is(err, ErrPrecheckFailed) {
		t.Fatalf("ApplyApproved under Deny rule err = %v, want ErrPrecheckFailed", err)
	}
	if c.runs() != 1 {
		t.Fatalf("runs after Deny rule = %d, want 1", c.runs())
	}

	// Disabled connector must fail precheck and never write.
	r.mu.Lock()
	r.rules = nil
	r.mu.Unlock()
	if err := r.SetEnabled("example", false); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ApplyApproved(ctx, "example", exNote, args, LetThrough{Kind: ThroughCard}); !errors.Is(err, ErrPrecheckFailed) {
		t.Fatalf("ApplyApproved while disabled err = %v, want ErrPrecheckFailed", err)
	}
	if c.runs() != 1 {
		t.Fatalf("runs while disabled = %d, want 1", c.runs())
	}
}

// A connector's card says how to draw its text (#24196): Markdown when its Describe says so, literal otherwise, an
// unknown value included, so a client never meets a format the contract does not name.
func TestPrepareCallCarriesTheCardFormat(t *testing.T) {
	for _, tc := range []struct{ format, want string }{{"", ""}, {"markdown", "markdown"}, {"html", ""}} {
		c := newPolicyFake()
		c.format = tc.format
		r, _ := registryWith(t, c, nil)
		prep, immediate := r.PrepareCall(context.Background(), exNote, json.RawMessage(`{"list":"inbox","text":"**hello**"}`))
		if immediate != nil || prep == nil {
			t.Fatalf("format %q: PrepareCall = %+v, %+v", tc.format, prep, immediate)
		}
		if got := prep.Format(); got != tc.want {
			t.Errorf("format %q: card format %q, want %q", tc.format, got, tc.want)
		}
		prep.Discard()
	}
}

func TestDetachedPreparedActionDiscardDoesNotCorruptNewerBatch(t *testing.T) {
	pinBatchClock(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	waitFor := countWaiters(t)
	c := newPolicyFake()
	r, sent := registryWith(t, c, nil)
	ctx := ownerIn("conv-batch-discard")

	prep1, immediate1 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"first"}`))
	if immediate1 != nil || prep1 == nil {
		t.Fatalf("first PrepareCall = %+v, %+v; want PreparedAction", prep1, immediate1)
	}
	prep1.Detach()

	prep2, immediate2 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"second"}`))
	if immediate2 != nil || prep2 == nil {
		t.Fatalf("second PrepareCall = %+v, %+v; want PreparedAction", prep2, immediate2)
	}

	siblingDone := make(chan proto.ToolResult, 1)
	go func() {
		_, res := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"sibling"}`))
		if res == nil {
			t.Error("expected sibling write to resolve via batch, got new card")
			return
		}
		siblingDone <- *res
	}()
	waitFor(1)

	// Discarding the older detached card must not refuse or delete prep2's live pending batch.
	prep1.Discard()

	if res, err := prep2.Apply(ctx, "ix_card_2"); err != nil || res.IsError {
		t.Fatalf("prep2.Apply = %+v, %v", res, err)
	}
	select {
	case res := <-siblingDone:
		if res.IsError {
			t.Fatalf("sibling waiting on prep2 failed after stale prep1.Discard: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sibling remained blocked after prep2.Apply")
	}
	if c.runs() != 2 || len(*sent) != 2 {
		t.Fatalf("runs=%d sent=%d, want 2/2", c.runs(), len(*sent))
	}
	if (*sent)[1].Through.Kind != ThroughBatch || (*sent)[1].Through.Card != "ix_card_2" {
		t.Fatalf("sibling through = %+v, want ThroughBatch for ix_card_2", (*sent)[1].Through)
	}
}

func TestDetachedPreparedActionRepeatedDetachDoesNotDetachNewerBatch(t *testing.T) {
	pinBatchClock(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	waitFor := countWaiters(t)
	c := newPolicyFake()
	r, _ := registryWith(t, c, nil)
	ctx := ownerIn("conv-batch-detach-twice")

	prep1, _ := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"first"}`))
	prep1.Detach()

	prep2, immediate2 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"second"}`))
	if immediate2 != nil || prep2 == nil {
		t.Fatalf("second PrepareCall = %+v, %+v; want PreparedAction", prep2, immediate2)
	}

	siblingDone := make(chan proto.ToolResult, 1)
	go func() {
		_, res := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"sibling"}`))
		if res == nil {
			t.Error("expected sibling write to resolve via batch, got new card")
			return
		}
		siblingDone <- *res
	}()
	waitFor(1)

	// Repeating Detach on prep1 must not detach prep2's pending batch.
	prep1.Detach()

	if res, err := prep2.Apply(ctx, "ix_card_2"); err != nil || res.IsError {
		t.Fatalf("prep2.Apply = %+v, %v", res, err)
	}
	select {
	case res := <-siblingDone:
		if res.IsError {
			t.Fatalf("sibling waiting on prep2 failed after repeated prep1.Detach: %+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sibling remained blocked after prep2.Apply")
	}
	if c.runs() != 2 {
		t.Fatalf("runs = %d, want 2", c.runs())
	}
}

func TestDetachedPreparedActionLateApplyDoesNotHijackNewerPendingBatch(t *testing.T) {
	pinBatchClock(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	waitFor := countWaiters(t)
	c := newPolicyFake()
	r, _ := registryWith(t, c, nil)
	ctx := ownerIn("conv-batch-late-apply")

	prep1, _ := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"first"}`))
	prep1.Detach()

	prep2, immediate2 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"second"}`))
	if immediate2 != nil || prep2 == nil {
		t.Fatalf("second PrepareCall = %+v, %+v; want PreparedAction", prep2, immediate2)
	}

	siblingDone := make(chan proto.ToolResult, 1)
	go func() {
		_, res := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"sibling"}`))
		if res == nil {
			t.Error("expected sibling write to fail when prep2 is declined")
			return
		}
		siblingDone <- *res
	}()
	waitFor(1)

	// Approving the detached card executes prep1, but must not settle or hijack prep2's pending batch.
	if res, err := prep1.Apply(ctx, "ix_card_1"); err != nil || res.IsError {
		t.Fatalf("prep1.Apply = %+v, %v", res, err)
	}
	// Declining prep2 must still decline the sibling that waited on prep2.
	prep2.Discard()

	select {
	case res := <-siblingDone:
		if !res.IsError || res.ErrorKind != proto.ToolErrorDeclined {
			t.Fatalf("sibling after prep2.Discard = %+v, want ToolErrorDeclined", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("sibling remained blocked after prep2.Discard")
	}
	if c.runs() != 1 {
		t.Fatalf("runs = %d, want 1 (only prep1)", c.runs())
	}
	// Subsequent write must ask for a new card rather than inheriting a hijacked batch.
	prep3, immediate3 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"after-decline"}`))
	if immediate3 != nil || prep3 == nil {
		t.Fatalf("PrepareCall after prep2 decline = %+v, %+v; want new card", prep3, immediate3)
	}
	prep3.Discard()
}

func TestDetachedPreparedActionLateApplyReplacesExpiredBatchGrant(t *testing.T) {
	now := pinBatchClock(t, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	c := newPolicyFake()
	r, sent := registryWith(t, c, nil)
	ctx := ownerIn("conv-batch-expired")

	prep1, _ := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"first"}`))
	prep1.Detach()

	*now = now.Add(time.Minute)
	prep2, immediate2 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"second"}`))
	if immediate2 != nil || prep2 == nil {
		t.Fatalf("second PrepareCall = %+v, %+v; want PreparedAction", prep2, immediate2)
	}
	if res, err := prep2.Apply(ctx, "ix_card_2"); err != nil || res.IsError {
		t.Fatalf("prep2.Apply = %+v, %v", res, err)
	}

	// Advance past prep2's TTL without calling take(); the expired entry stays in the map.
	*now = now.Add(2 * time.Hour)
	if res, err := prep1.Apply(ctx, "ix_card_1_late"); err != nil || res.IsError {
		t.Fatalf("prep1.Apply = %+v, %v", res, err)
	}

	// A write right after prep1's late approval should use prep1's fresh batch grant.
	*now = now.Add(time.Minute)
	prep3, immediate3 := r.PrepareCall(ctx, exNote, json.RawMessage(`{"list":"todo","text":"third"}`))
	if prep3 != nil || immediate3 == nil || immediate3.IsError {
		t.Fatalf("PrepareCall after late approval = prep=%+v immediate=%+v; want immediate batch success", prep3, immediate3)
	}
	if c.runs() != 3 || len(*sent) != 3 {
		t.Fatalf("runs=%d sent=%d, want 3/3", c.runs(), len(*sent))
	}
	if (*sent)[2].Through.Kind != ThroughBatch || (*sent)[2].Through.Card != "ix_card_1_late" {
		t.Fatalf("third write through = %+v, want ThroughBatch for ix_card_1_late", (*sent)[2].Through)
	}
}
