package inboxsend

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestCheckDraftVersion(t *testing.T) {
	reply := NewDraftVersion(true, 3, "reply", false, 3, false)
	if v := CheckDraftVersion(reply); v.Stale() {
		t.Fatal("matching version must be current")
	}
	for _, tc := range []struct {
		name string
		d    DraftVersion
	}{
		{"missing card", NewDraftVersion(false, 0, "", false, 1, false)},
		{"wrong version", NewDraftVersion(true, 4, "reply", false, 3, false)},
		{"non reply kind", NewDraftVersion(true, 1, "agent", false, 1, false)},
		// Send-preparation callers that do not opt into handback keep rejecting it.
		{"handback rejected by default", NewDraftVersion(true, 1, "reply", true, 1, false)},
		{"strict unversioned rejected", NewDraftVersion(false, 0, "", false, 0, true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !CheckDraftVersion(tc.d).Stale() {
				t.Fatal("expected stale")
			}
		})
	}
	// The draft-generation fence historically accepted a matching Handback reply
	// card (only presence/kind/version were checked); the root opts in explicitly.
	handbackDraft := NewDraftVersion(true, 2, "reply", true, 2, false).WithHandbackAllowed()
	if v := CheckDraftVersion(handbackDraft); v.Stale() {
		t.Fatal("draft generation must preserve handback reply-card compatibility")
	}
	// The default strict send fence must still reject the same card.
	if !CheckDraftVersion(NewDraftVersion(true, 2, "reply", true, 2, false)).Stale() {
		t.Fatal("send preparation must still reject handback by default")
	}
	if v := CheckDraftVersion(NewDraftVersion(false, 0, "", false, 0, false)); v.Stale() {
		t.Fatal("plain unversioned draft allowed")
	}
	wb := NewDraftVersion(false, 0, "", false, 0, false).WithWorkbenchZero(false)
	if !CheckDraftVersion(wb).Stale() {
		t.Fatal("unverified workbench retry stale")
	}
	wb = NewDraftVersion(false, 0, "", false, 0, false).WithWorkbenchZero(true)
	if v := CheckDraftVersion(wb); !v.UnversionedOK() {
		t.Fatal("verified workbench retry allowed")
	}
}

func TestCheckMailTarget(t *testing.T) {
	uid := uint32(9)
	ver := "mail-v1"
	card := NewMailTarget(&uid, &ver)
	if !card.Matches(&uid, &ver) {
		t.Fatal("same refs must match")
	}
	other := uint32(10)
	if card.Matches(&other, nil) {
		t.Fatal("different uid must not match")
	}
	if card.Matches(nil, strPtr("mail-v2")) {
		t.Fatal("different version must not match")
	}
	empty := NewMailTarget(nil, nil)
	if empty.Matches(&uid, nil) {
		t.Fatal("supplied uid with no card target must fail")
	}
	if !card.Matches(nil, nil) {
		t.Fatal("absent refs must not constrain")
	}
	if !MailRefsPresent(&uid, nil) || MailRefsPresent(nil, nil) {
		t.Fatal("MailRefsPresent")
	}
}

func TestIsRepeat(t *testing.T) {
	if !IsRepeat(NewRepeatState("c1", "c1", true, false, false)) {
		t.Fatal("replied same client is a repeat")
	}
	st := NewRepeatState("c1", "c1", false, true, true)
	if !IsRepeat(st) {
		t.Fatal("kept-open same client while open is a repeat")
	}
	if IsRepeat(NewRepeatState("c1", "c1", false, true, false)) {
		t.Fatal("kept-open after the item closed is not a standing repeat")
	}
	if IsRepeat(NewRepeatState("c1", "c2", true, false, false)) {
		t.Fatal("different client id is not a repeat")
	}
}

func TestDoubt(t *testing.T) {
	for _, err := range []error{rpc.ErrDropped, context.DeadlineExceeded,
		&rpc.Error{Code: assistantwire.CodeAssistantInDoubt}, &rpc.Error{Code: "delivery_unknown"}} {
		if !Doubt(err) {
			t.Fatalf("%v must be doubt", err)
		}
	}
	if Doubt(errors.New("plain failure")) {
		t.Fatal("plain error is not doubt")
	}
}

type sentinel struct{ msg string }

func (e *sentinel) Error() string { return e.msg }

func TestCodeOfAndFailures(t *testing.T) {
	cannot := &sentinel{"cannot"}
	target := &sentinel{"target"}
	mismatch := &sentinel{"mismatch"}
	s := NewSentinels(cannot, target, mismatch)
	if CodeOf(cannot, s) != CodeCannotReply {
		t.Fatal("cannot reply code")
	}
	if CodeOf(target, s) != CodeReplyTargetChanged {
		t.Fatal("target code")
	}
	if CodeOf(mismatch, s) != CodeApprovedPayloadMismatch {
		t.Fatal("mismatch code")
	}
	re := &rpc.Error{Code: assistantwire.CodeInboxSendRateLimited}
	if CodeOf(re, s) != assistantwire.CodeInboxSendRateLimited {
		t.Fatal("rpc code passthrough")
	}
	f, ok := Failures[assistantwire.CodeInboxSendRateLimited]
	if !ok || !f.Retryable() || f.Status() != 429 {
		t.Fatal("rate limit table entry")
	}
}

func TestFinishOutcome(t *testing.T) {
	stale := &sentinel{"stale"}
	policy := &sentinel{"policy"}
	s := NewOutcomeSentinels(stale, nil, nil, policy, &sentinel{"no"}, nil, nil, nil)
	rpcFailure := func(code string) (Failure, bool) {
		f, ok := Failures[code]
		return f, ok
	}
	o := FinishOutcome(stale, s, rpcFailure)
	if o.Status() != AttemptFailed || o.Code() != "suggestion_stale" {
		t.Fatalf("stale outcome %+v", o)
	}
	o = FinishOutcome(policy, s, rpcFailure)
	if o.Code() != assistantwire.CodeInboxReplyPolicyBlocked {
		t.Fatalf("policy outcome code=%q want %q", o.Code(), assistantwire.CodeInboxReplyPolicyBlocked)
	}
	o = FinishOutcome(&rpc.Error{Code: assistantwire.CodeInboxSendRateLimited}, s, rpcFailure)
	if o.Status() != AttemptFailed || !o.Retryable() {
		t.Fatalf("rate-limit outcome %+v", o)
	}
	if o = FinishOutcome(nil, s, rpcFailure); o.Status() != AttemptSent {
		t.Fatalf("nil error must be sent, got %+v", o)
	}
	o = FinishOutcome(errors.New("unknown transport"), s, rpcFailure)
	if o.Status() != AttemptUnknown || o.Code() != CodeAssistantInDoubt {
		t.Fatalf("unknown error must stay in doubt, got %+v", o)
	}
}

func strPtr(s string) *string { return &s }
