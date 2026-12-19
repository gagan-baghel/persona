package inboxfollow

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// ItemEligibility captures whether an Inbox item meets the base preconditions for task terminal re-evaluation.
// The zero ItemEligibility is invalid and every method raises a defect on it.
type ItemEligibility struct{ itemEligibility uint8 }

const (
	eligibilityEligible uint8 = iota + 1
	eligibilityOtherOpenTask
	eligibilityBlocked
	eligibilityInFlight
)

// ItemEligibilityEligible marks an open, visible, non-externally-routed item with no current suggestion,
// no other open confirmed task, no accepted-PR feedback hold, and no active in-flight turn.
func ItemEligibilityEligible() ItemEligibility {
	return ItemEligibility{itemEligibility: eligibilityEligible}
}

// ItemEligibilityOtherOpenTask marks an otherwise eligible item that still has another open confirmed
// sibling task; this blocks deterministic zero-LLM archiving (Path A) without muting explicit subscriptions.
func ItemEligibilityOtherOpenTask() ItemEligibility {
	return ItemEligibility{itemEligibility: eligibilityOtherOpenTask}
}

// ItemEligibilityBlocked marks an item excluded by visibility, closed state, external routing, pending suggestion,
// or accepted-PR feedback tracking.
func ItemEligibilityBlocked() ItemEligibility {
	return ItemEligibility{itemEligibility: eligibilityBlocked}
}

// ItemEligibilityInFlight marks an item whose twin turn or child Agent is actively running; evaluation defers
// without recording a dedup stamp so the next pass settles it without tearing down the live turn.
func ItemEligibilityInFlight() ItemEligibility {
	return ItemEligibility{itemEligibility: eligibilityInFlight}
}

// ReplyObligation captures whether the Inbox item still owes an external reply or promised follow-up step.
// The zero ReplyObligation is invalid and every method raises a defect on it.
type ReplyObligation struct{ replyObligation uint8 }

const (
	replyObligationNone uint8 = iota + 1
	replyObligationOwed
)

// ReplyObligationNone marks an item that deterministically owes no external reply or follow-up promise.
func ReplyObligationNone() ReplyObligation {
	return ReplyObligation{replyObligation: replyObligationNone}
}

// ReplyObligationOwed marks an item that still owes an external reply or an explicit task-follow next step.
func ReplyObligationOwed() ReplyObligation {
	return ReplyObligation{replyObligation: replyObligationOwed}
}

// TaskWaitLink captures whether the item's Follow explicitly targets the terminal task.
// The zero TaskWaitLink is invalid and every method raises a defect on it.
type TaskWaitLink struct{ taskWaitLink uint8 }

const (
	taskWaitExplicit uint8 = iota + 1
	taskWaitImplicit
)

// TaskWaitLinkExplicit marks an item whose Follow explicitly subscribes to this task (target_kind="task", task_id=taskID).
func TaskWaitLinkExplicit() TaskWaitLink { return TaskWaitLink{taskWaitLink: taskWaitExplicit} }

// TaskWaitLinkImplicit marks an item associated through a confirmed link without an explicit task follow on this task.
func TaskWaitLinkImplicit() TaskWaitLink { return TaskWaitLink{taskWaitLink: taskWaitImplicit} }

// TwinState captures whether an AI twin session exists for the item and is currently allowed to wake.
// The zero TwinState is invalid and every method raises a defect on it.
type TwinState struct{ twinState uint8 }

const (
	twinStateReady uint8 = iota + 1
	twinStatePending
	twinStateSessionUnavailable
	twinStateAbsent
)

// TwinStateReady marks an item with an active twin session when the AI twin is enabled and permitted by policy.
func TwinStateReady() TwinState { return TwinState{twinState: twinStateReady} }

// TwinStatePending marks an item with an active twin session whose authorization check (e.g. reply-policy
// classification or transient visibility read) is still pending; evaluation defers without stamping dedup.
func TwinStatePending() TwinState { return TwinState{twinState: twinStatePending} }

// TwinStateSessionUnavailable marks an item that has a twin session, but the twin is disabled or policy-blocked.
func TwinStateSessionUnavailable() TwinState {
	return TwinState{twinState: twinStateSessionUnavailable}
}

// TwinStateAbsent marks an item with no twin processing session.
func TwinStateAbsent() TwinState { return TwinState{twinState: twinStateAbsent} }

// SettlementState captures prior settlement and event-level idempotency state for the item.
// The zero SettlementState is invalid and every method raises a defect on it.
type SettlementState struct{ settlementState uint8 }

const (
	settlementFresh uint8 = iota + 1
	settlementAlreadySettled
	settlementDuplicateEvent
)

// SettlementStateFresh marks an item that has neither settled this task before nor processed this event dedup key.
func SettlementStateFresh() SettlementState { return SettlementState{settlementState: settlementFresh} }

// SettlementStateAlreadySettled marks an item previously auto-filed by this task and later reopened by the owner.
func SettlementStateAlreadySettled() SettlementState {
	return SettlementState{settlementState: settlementAlreadySettled}
}

// SettlementStateDuplicateEvent marks an item whose persisted LastTaskEventKey already matches this terminal event.
func SettlementStateDuplicateEvent() SettlementState {
	return SettlementState{settlementState: settlementDuplicateEvent}
}

// TerminalContext carries every pure domain fact needed to decide how an Inbox item responds to a task terminal event.
// The zero TerminalContext is invalid; construct via NewTerminalContextBuilder.
type TerminalContext struct {
	eventKind       TaskEventKind
	eligibility     ItemEligibility
	settlement      SettlementState
	replyObligation ReplyObligation
	waitLink        TaskWaitLink
	twinState       TwinState
}

// TerminalContextWorkStep is the second stage of TerminalContextBuilder.
// The zero TerminalContextWorkStep is a skipped stage and Build refuses what it leaves out.
type TerminalContextWorkStep struct{ terminalContextWorkStep TerminalContext }

// TerminalContextBuilder finalizes a validated TerminalContext.
// The zero TerminalContextBuilder is a skipped stage and Build refuses what it leaves out.
type TerminalContextBuilder struct{ terminalContextBuilder TerminalContext }

// NewTerminalContextBuilder starts building a TerminalContext with event kind, eligibility, and settlement state.
func NewTerminalContextBuilder(eventKind TaskEventKind, eligibility ItemEligibility, settlement SettlementState) TerminalContextWorkStep {
	return TerminalContextWorkStep{
		terminalContextWorkStep: TerminalContext{
			eventKind:   eventKind,
			eligibility: eligibility,
			settlement:  settlement,
		},
	}
}

// Work supplies reply obligation, explicit task-follow match, and AI twin availability.
func (s TerminalContextWorkStep) Work(replyObligation ReplyObligation, waitLink TaskWaitLink, twinState TwinState) TerminalContextBuilder {
	c := s.terminalContextWorkStep
	c.replyObligation, c.waitLink, c.twinState = replyObligation, waitLink, twinState
	return TerminalContextBuilder{terminalContextBuilder: c}
}

// Build validates and returns the TerminalContext.
func (b TerminalContextBuilder) Build() (out outcome.Of[TerminalContext, Fail]) {
	c := b.terminalContextBuilder
	var parts []fail.Invalid
	parts = wrong(parts, c.eventKind != (TaskEventKind{}), "inboxfollow.context.no_event", "event")
	parts = wrong(parts, c.eligibility != (ItemEligibility{}), "inboxfollow.context.no_eligibility", "eligibility")
	parts = wrong(parts, c.settlement != (SettlementState{}), "inboxfollow.context.no_settlement", "settlement")
	parts = wrong(parts, c.replyObligation != (ReplyObligation{}), "inboxfollow.context.no_reply_obligation", "replyObligation")
	parts = wrong(parts, c.waitLink != (TaskWaitLink{}), "inboxfollow.context.no_wait_link", "waitLink")
	parts = wrong(parts, c.twinState != (TwinState{}), "inboxfollow.context.no_twin_state", "twinState")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(c)
}

// TerminalDecision is the pure re-evaluation outcome for one Inbox item when a confirmed linked task reaches a terminal state.
// The zero TerminalDecision is invalid and every method raises a defect on it.
type TerminalDecision struct{ terminalDecision uint8 }

const (
	decisionNoop uint8 = iota + 1
	decisionDefer
	decisionArchiveDeterministic
	decisionWakeTwinOnce
	decisionSurfaceOwnerDue
)

// TerminalDecisionNoop takes no action on the Inbox item.
func TerminalDecisionNoop() TerminalDecision { return TerminalDecision{terminalDecision: decisionNoop} }

// TerminalDecisionDefer skips the live in-flight turn without stamping dedup so a later pass evaluates it once idle.
func TerminalDecisionDefer() TerminalDecision {
	return TerminalDecision{terminalDecision: decisionDefer}
}

// TerminalDecisionArchiveDeterministic closes the item directly (0 LLM) and gracefully shuts down any idle twin session.
func TerminalDecisionArchiveDeterministic() TerminalDecision {
	return TerminalDecision{terminalDecision: decisionArchiveDeterministic}
}

// TerminalDecisionWakeTwinOnce wakes the item's AI twin once with sanitized task context through unified wake/concurrency gates.
func TerminalDecisionWakeTwinOnce() TerminalDecision {
	return TerminalDecision{terminalDecision: decisionWakeTwinOnce}
}

// TerminalDecisionSurfaceOwnerDue surfaces the item to the owner as NowCheckDue when a wake is needed but the twin cannot run.
func TerminalDecisionSurfaceOwnerDue() TerminalDecision {
	return TerminalDecision{terminalDecision: decisionSurfaceOwnerDue}
}

// TerminalDecisionVisitor receives each possible re-evaluation outcome.
type TerminalDecisionVisitor interface {
	VisitNoop()
	VisitDefer()
	VisitArchiveDeterministic()
	VisitWakeTwinOnce()
	VisitSurfaceOwnerDue()
}

// Accept visits d's concrete outcome.
func (d TerminalDecision) Accept(v TerminalDecisionVisitor) {
	switch d.terminalDecision {
	case decisionNoop:
		v.VisitNoop()
	case decisionDefer:
		v.VisitDefer()
	case decisionArchiveDeterministic:
		v.VisitArchiveDeterministic()
	case decisionWakeTwinOnce:
		v.VisitWakeTwinOnce()
	case decisionSurfaceOwnerDue:
		v.VisitSurfaceOwnerDue()
	default:
		defect.Raise("inboxfollow.TerminalDecision.Accept", "the zero TerminalDecision")
	}
}

// IsNoop reports whether d is Noop.
func (d TerminalDecision) IsNoop() bool {
	if d.terminalDecision == 0 {
		defect.Raise("inboxfollow.TerminalDecision.IsNoop", "the zero TerminalDecision")
	}
	return d.terminalDecision == decisionNoop
}

// IsDefer reports whether d defers because a turn or Agent is currently in flight.
func (d TerminalDecision) IsDefer() bool {
	if d.terminalDecision == 0 {
		defect.Raise("inboxfollow.TerminalDecision.IsDefer", "the zero TerminalDecision")
	}
	return d.terminalDecision == decisionDefer
}

// IsArchiveDeterministic reports whether d archives the item with zero LLM calls (Path A).
func (d TerminalDecision) IsArchiveDeterministic() bool {
	if d.terminalDecision == 0 {
		defect.Raise("inboxfollow.TerminalDecision.IsArchiveDeterministic", "the zero TerminalDecision")
	}
	return d.terminalDecision == decisionArchiveDeterministic
}

// IsWakeTwinOnce reports whether d wakes the AI twin once (Path B).
func (d TerminalDecision) IsWakeTwinOnce() bool {
	if d.terminalDecision == 0 {
		defect.Raise("inboxfollow.TerminalDecision.IsWakeTwinOnce", "the zero TerminalDecision")
	}
	return d.terminalDecision == decisionWakeTwinOnce
}

// IsSurfaceOwnerDue reports whether d surfaces the item as check_due to the owner (Path C).
func (d TerminalDecision) IsSurfaceOwnerDue() bool {
	if d.terminalDecision == 0 {
		defect.Raise("inboxfollow.TerminalDecision.IsSurfaceOwnerDue", "the zero TerminalDecision")
	}
	return d.terminalDecision == decisionSurfaceOwnerDue
}

// DecideTaskTerminalOutcome deterministically chooses Path A (ArchiveDeterministic),
// Path B (WakeTwinOnce), Path C (SurfaceOwnerDue), Defer (in-flight turn), or Noop.
func DecideTaskTerminalOutcome(ctx TerminalContext) TerminalDecision {
	if ctx.eventKind == (TaskEventKind{}) || ctx.eligibility == (ItemEligibility{}) ||
		ctx.settlement == (SettlementState{}) || ctx.replyObligation == (ReplyObligation{}) ||
		ctx.waitLink == (TaskWaitLink{}) || ctx.twinState == (TwinState{}) {
		defect.Raise("inboxfollow.DecideTaskTerminalOutcome", "the zero TerminalContext")
	}
	if ctx.eligibility == ItemEligibilityBlocked() {
		return TerminalDecisionNoop()
	}
	if ctx.eligibility == ItemEligibilityInFlight() {
		return TerminalDecisionDefer()
	}
	if ctx.settlement == SettlementStateDuplicateEvent() {
		return TerminalDecisionNoop()
	}
	if ctx.eventKind.IsDone() {
		if ctx.replyObligation == ReplyObligationNone() {
			if ctx.eligibility == ItemEligibilityOtherOpenTask() || ctx.settlement == SettlementStateAlreadySettled() {
				if ctx.waitLink == TaskWaitLinkExplicit() {
					return decideTaskNotify(ctx.twinState)
				}
				return TerminalDecisionNoop()
			}
			return TerminalDecisionArchiveDeterministic()
		}
		return decideTaskNotify(ctx.twinState)
	}
	// cancelled / failed_start MUST NEVER archive deterministically.
	if ctx.waitLink != TaskWaitLinkExplicit() && ctx.twinState == TwinStateAbsent() {
		return TerminalDecisionNoop()
	}
	return decideTaskNotify(ctx.twinState)
}

func decideTaskNotify(twinState TwinState) TerminalDecision {
	switch twinState {
	case TwinStateReady():
		return TerminalDecisionWakeTwinOnce()
	case TwinStatePending():
		return TerminalDecisionDefer()
	default:
		return TerminalDecisionSurfaceOwnerDue()
	}
}
