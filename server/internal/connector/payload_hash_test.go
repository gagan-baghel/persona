package connector

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func TestPreparedActionPayloadHashFailClosedAndBufferIsolation(t *testing.T) {
	c := newPolicyFake()
	r, sent := registryWith(t, c, nil)

	// 1. Mutating caller's input buffer or Input() copy after PrepareCall must not alter frozen payload.
	callerBuf := []byte(`{"list":"inbox","text":"approved body"}`)
	prep, immediate := r.PrepareCall(context.Background(), exNote, callerBuf)
	if immediate != nil || prep == nil {
		t.Fatalf("PrepareCall = %+v, %+v; want PreparedAction", prep, immediate)
	}
	if len(prep.ApprovedPayloadHash()) != 64 {
		t.Fatalf("ApprovedPayloadHash = %q, want 64 hex chars", prep.ApprovedPayloadHash())
	}
	copy(callerBuf, []byte(`{"list":"inbox","text":"tampered!!!!"}`))
	returnedCopy := prep.Input()
	copy(returnedCopy, []byte(`{"list":"inbox","text":"mutated!!!!!"}`))

	res, err := prep.Apply(context.Background(), "ix_ok")
	if err != nil || res.IsError {
		t.Fatalf("Apply after caller buffer mutation failed: res=%+v err=%v", res, err)
	}
	if c.runs() != 1 || len(*sent) != 1 || (*sent)[0].Text != "approved body" {
		t.Fatalf("sent text drifted: runs=%d sent=%+v", c.runs(), *sent)
	}

	// 2. Internal drift between frozen input and approvedPayloadHash must fail closed with zero Write() calls.
	prepDrift, immediate2 := r.PrepareCall(context.Background(), exNote, json.RawMessage(`{"list":"inbox","text":"original"}`))
	if immediate2 != nil || prepDrift == nil {
		t.Fatalf("second PrepareCall = %+v, %+v", prepDrift, immediate2)
	}
	prepDrift.input = json.RawMessage(`{"list":"inbox","text":"silently mutated"}`)

	res2, err2 := prepDrift.Apply(context.Background(), "ix_drift")
	if !errors.Is(err2, ErrPrecheckFailed) || !errors.Is(err2, visiblewrite.ErrPayloadHashMismatch) || !res2.IsError {
		t.Fatalf("drifted Apply = (%+v, %v), want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", res2, err2)
	}
	if c.runs() != 1 {
		t.Fatalf("drifted Apply executed connector Write: runs=%d", c.runs())
	}

	// 3. Missing/empty approvedPayloadHash must fail closed.
	prepEmptyHash, _ := r.PrepareCall(context.Background(), exNote, json.RawMessage(`{"list":"inbox","text":"empty hash"}`))
	prepEmptyHash.approvedPayloadHash = ""
	if _, err := prepEmptyHash.Apply(context.Background(), "ix_empty"); !errors.Is(err, ErrPrecheckFailed) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("empty hash Apply err = %v, want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", err)
	}
	if c.runs() != 1 {
		t.Fatalf("empty hash Apply executed connector Write: runs=%d", c.runs())
	}
}

func TestRegistryApplyApprovedVerifiedEnforcesPayloadHash(t *testing.T) {
	ctx := context.Background()
	c := newPolicyFake()
	r, _ := registryWith(t, c, nil)

	approvedArgs := json.RawMessage(`{"list":"inbox","text":"hello"}`)
	approvedHash := PayloadHash("example", exNote, approvedArgs)

	// Reordered JSON keys with identical logical content must match and succeed.
	reorderedArgs := json.RawMessage(`{ "text": "hello", "list": "inbox" }`)
	res, err := r.ApplyApprovedVerified(ctx, "example", exNote, reorderedArgs, approvedHash, LetThrough{Kind: ThroughCard})
	if err != nil || res.IsError {
		t.Fatalf("ApplyApprovedVerified on equivalent args failed: (%+v, %v)", res, err)
	}
	if c.runs() != 1 {
		t.Fatalf("runs = %d, want 1", c.runs())
	}

	// Tampered args must fail closed without invoking Write().
	tamperedArgs := json.RawMessage(`{"list":"inbox","text":"hello tampered"}`)
	if _, err := r.ApplyApprovedVerified(ctx, "example", exNote, tamperedArgs, approvedHash, LetThrough{Kind: ThroughCard}); !errors.Is(err, ErrPrecheckFailed) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("ApplyApprovedVerified on tampered args err = %v, want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", err)
	}
	// Empty hash must fail closed without invoking Write().
	if _, err := r.ApplyApprovedVerified(ctx, "example", exNote, approvedArgs, "", LetThrough{Kind: ThroughCard}); !errors.Is(err, ErrPrecheckFailed) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("ApplyApprovedVerified on empty hash err = %v, want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", err)
	}
	if c.runs() != 1 {
		t.Fatalf("failed ApplyApprovedVerified calls executed connector Write: runs=%d", c.runs())
	}
}

func TestApplyDelegatedAlwaysAllowVerifiedFailClosed(t *testing.T) {
	ctx := context.Background()
	c := newPolicyFake()
	r, _ := registryWith(t, c, nil)

	approvedArgs := json.RawMessage(`{"list":"inbox","text":"hello delegated"}`)
	approvedHash := PayloadHash("example", exNote, approvedArgs)
	always, ok := DelegatedAlwaysAllow(AutoAllowConversation, AutoAllowWhileConversation)
	if !ok {
		t.Fatal("DelegatedAlwaysAllow failed")
	}

	// Tampered args and empty hash MUST fail closed before Describe or Write.
	if _, err := r.ApplyDelegatedAlwaysAllowVerified(ctx, "example", exNote, json.RawMessage(`{"list":"inbox","text":"tampered"}`), approvedHash, always); !errors.Is(err, ErrPrecheckFailed) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("tampered delegated args err = %v, want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", err)
	}
	if _, err := r.ApplyDelegatedAlwaysAllowVerified(ctx, "example", exNote, approvedArgs, "", always); !errors.Is(err, ErrPrecheckFailed) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
		t.Fatalf("empty hash delegated args err = %v, want ErrPrecheckFailed wrapping ErrPayloadHashMismatch", err)
	}
	if c.runs() != 0 {
		t.Fatalf("rejected delegated calls executed connector Write: runs=%d", c.runs())
	}

	// Matching hash runs once cleanly with merged always_allow payload.
	res, err := r.ApplyDelegatedAlwaysAllowVerified(ctx, "example", exNote, approvedArgs, approvedHash, always)
	if err != nil || res.IsError {
		t.Fatalf("valid ApplyDelegatedAlwaysAllowVerified failed: res=%+v err=%v", res, err)
	}
	if c.runs() != 1 {
		t.Fatalf("runs = %d, want 1", c.runs())
	}
}
