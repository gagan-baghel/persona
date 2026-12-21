package inboxsend

import (
	"errors"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// RepeatState is the immutable slice of an item and the per-item send record needed
// to decide whether a retried request is the same send that already went out.
type RepeatState struct {
	recordClientID  string
	requestClientID string
	itemReplied     bool
	keptOpen        bool
	itemOpen        bool
}

// NewRepeatState captures the repeat inputs.
func NewRepeatState(recordClientID, requestClientID string, itemReplied, keptOpen, itemOpen bool) RepeatState {
	return RepeatState{
		recordClientID: recordClientID, requestClientID: requestClientID,
		itemReplied: itemReplied, keptOpen: keptOpen, itemOpen: itemOpen,
	}
}

// IsRepeat reports whether the current request is a repeat of a send that already
// went out and still stands: same client id and the item filed replied, or the reply
// kept it open and it is still open. Without the open check a retry after new
// messages arrived would send again (#1828).
func IsRepeat(s RepeatState) bool {
	return s.recordClientID == s.requestClientID &&
		(s.itemReplied || s.keptOpen && s.itemOpen)
}

// Attempt result states for a retained reply attempt (plain wire strings so the new
// package introduces no named-primitive ratchet).
const (
	AttemptSending = "sending"
	AttemptFailed  = "failed"
	AttemptUnknown = "unknown"
	AttemptSent    = "sent"
)

// Outcome is the typed classification of a finished send for attempt retention.
type Outcome struct {
	status    string
	code      string
	retryable bool
}

// Status is the attempt status to persist.
func (o Outcome) Status() string { return o.status }

// Code is the failure/doubt code to persist.
func (o Outcome) Code() string { return o.code }

// Retryable reports whether the failed attempt may be retried as it is.
func (o Outcome) Retryable() bool { return o.retryable }

// OutcomeSentinels are the root refusal errors FinishOutcome maps to attempt codes.
type OutcomeSentinels struct {
	stale             error
	targetChanged     error
	mailTargetChanged error
	policyBlocked     error
	cannotReply       error
	invalidSender     error
	senderChanged     error
	approvedMismatch  error
}

// NewOutcomeSentinels captures the root error values for outcome classification.
func NewOutcomeSentinels(stale, targetChanged, mailTargetChanged, policyBlocked, cannotReply, invalidSender, senderChanged, approvedMismatch error) OutcomeSentinels {
	return OutcomeSentinels{
		stale: stale, targetChanged: targetChanged, mailTargetChanged: mailTargetChanged,
		policyBlocked: policyBlocked, cannotReply: cannotReply, invalidSender: invalidSender,
		senderChanged: senderChanged, approvedMismatch: approvedMismatch,
	}
}

// FinishOutcome maps a send error to the attempt record the root persists. The root
// supplies the coded Failure lookup for *rpc.Error codes so this package owns
// precedence and status mapping without importing the root.
func FinishOutcome(err error, s OutcomeSentinels, rpcFailure func(code string) (Failure, bool)) Outcome {
	if err == nil {
		return Outcome{status: AttemptSent}
	}
	switch {
	case errors.Is(err, s.stale):
		return Outcome{status: AttemptFailed, code: "suggestion_stale"}
	case errors.Is(err, s.targetChanged):
		return Outcome{status: AttemptFailed, code: CodeReplyTargetChanged}
	case errors.Is(err, s.mailTargetChanged):
		return Outcome{status: AttemptFailed, code: "mail_reply_target_changed"}
	case errors.Is(err, s.policyBlocked):
		return Outcome{status: AttemptFailed, code: assistantwire.CodeInboxReplyPolicyBlocked}
	case errors.Is(err, s.cannotReply):
		return Outcome{status: AttemptFailed, code: CodeCannotReply}
	case errors.Is(err, s.invalidSender):
		return Outcome{status: AttemptFailed, code: "invalid_sender_selection", retryable: true}
	case errors.Is(err, s.senderChanged):
		return Outcome{status: AttemptFailed, code: "outbound_sender_changed", retryable: true}
	case errors.Is(err, s.approvedMismatch):
		return Outcome{status: AttemptFailed, code: CodeApprovedPayloadMismatch}
	}
	if Doubt(err) {
		return Outcome{status: AttemptUnknown, code: CodeAssistantInDoubt}
	}
	code := CodeOf(err, NewSentinels(s.cannotReply, s.targetChanged, s.approvedMismatch))
	if code != "" && rpcFailure != nil {
		if f, ok := rpcFailure(code); ok {
			return Outcome{status: AttemptFailed, code: code, retryable: f.retryable}
		}
	}
	// An unclassified transport/unknown outcome stays in doubt so a retry cannot
	// duplicate a send that may have reached the source.
	return Outcome{status: AttemptUnknown, code: CodeAssistantInDoubt}
}
