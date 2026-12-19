package inboxfollow

import (
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// RecoveryLinkState captures whether the Inbox item still holds an authoritative confirmed link
// to the recovered task without a rejected tombstone. The zero RecoveryLinkState is invalid.
type RecoveryLinkState struct{ recoveryLinkState uint8 }

const (
	recoveryLinkConfirmed uint8 = iota + 1
	recoveryLinkUnconfirmed
)

// RecoveryLinkStateConfirmed marks an item with an active confirmed link and no rejected tombstone.
func RecoveryLinkStateConfirmed() RecoveryLinkState {
	return RecoveryLinkState{recoveryLinkState: recoveryLinkConfirmed}
}

// RecoveryLinkStateUnconfirmed marks an item whose task link is suggested, rejected, missing, or unreadable.
func RecoveryLinkStateUnconfirmed() RecoveryLinkState {
	return RecoveryLinkState{recoveryLinkState: recoveryLinkUnconfirmed}
}

// RecoveryLinkStateVisitor receives each recovery link confirmation state.
type RecoveryLinkStateVisitor interface {
	VisitLinkConfirmed()
	VisitLinkUnconfirmed()
}

// Accept visits s's link confirmation state.
func (s RecoveryLinkState) Accept(v RecoveryLinkStateVisitor) {
	switch s.recoveryLinkState {
	case recoveryLinkConfirmed:
		v.VisitLinkConfirmed()
	case recoveryLinkUnconfirmed:
		v.VisitLinkUnconfirmed()
	default:
		defect.Raise("inboxfollow.RecoveryLinkState.Accept", "the zero RecoveryLinkState")
	}
}

// IsConfirmed reports whether the task link is confirmed without a rejected tombstone.
func (s RecoveryLinkState) IsConfirmed() bool {
	if s.recoveryLinkState == 0 {
		defect.Raise("inboxfollow.RecoveryLinkState.IsConfirmed", "the zero RecoveryLinkState")
	}
	return s.recoveryLinkState == recoveryLinkConfirmed
}

// RecoveryTaskHealth captures whether the linked open task is currently healthy (unblocked and not awaiting the owner).
// The zero RecoveryTaskHealth is invalid and every method raises a defect on it.
type RecoveryTaskHealth struct{ recoveryTaskHealth uint8 }

const (
	recoveryTaskHealthy uint8 = iota + 1
	recoveryTaskUnhealthy
)

// RecoveryTaskHealthHealthy marks an open eligible task free of blockers and owner waits.
func RecoveryTaskHealthHealthy() RecoveryTaskHealth {
	return RecoveryTaskHealth{recoveryTaskHealth: recoveryTaskHealthy}
}

// RecoveryTaskHealthUnhealthy marks a task that is closed, blocked, stalled on owner input, or ineligible.
func RecoveryTaskHealthUnhealthy() RecoveryTaskHealth {
	return RecoveryTaskHealth{recoveryTaskHealth: recoveryTaskUnhealthy}
}

// RecoveryTaskHealthVisitor receives each recovery task health state.
type RecoveryTaskHealthVisitor interface {
	VisitTaskHealthy()
	VisitTaskUnhealthy()
}

// Accept visits h's task health state.
func (h RecoveryTaskHealth) Accept(v RecoveryTaskHealthVisitor) {
	switch h.recoveryTaskHealth {
	case recoveryTaskHealthy:
		v.VisitTaskHealthy()
	case recoveryTaskUnhealthy:
		v.VisitTaskUnhealthy()
	default:
		defect.Raise("inboxfollow.RecoveryTaskHealth.Accept", "the zero RecoveryTaskHealth")
	}
}

// IsHealthy reports whether the linked task is currently healthy.
func (h RecoveryTaskHealth) IsHealthy() bool {
	if h.recoveryTaskHealth == 0 {
		defect.Raise("inboxfollow.RecoveryTaskHealth.IsHealthy", "the zero RecoveryTaskHealth")
	}
	return h.recoveryTaskHealth == recoveryTaskHealthy
}

// RecoveryProgressProof captures whether positive post-expiry recovery or durable active progress has been proven
// after the item entered follow_up_ask. The zero RecoveryProgressProof is invalid.
type RecoveryProgressProof struct{ recoveryProgressProof uint8 }

const (
	recoveryProgressProven uint8 = iota + 1
	recoveryProgressUnproven
)

// RecoveryProgressProofProven marks a real-time recovery transition or durable active progress after follow_up_ask began.
func RecoveryProgressProofProven() RecoveryProgressProof {
	return RecoveryProgressProof{recoveryProgressProof: recoveryProgressProven}
}

// RecoveryProgressProofUnproven marks an idle, abandoned, or stale task lacking post-expiry progress proof.
func RecoveryProgressProofUnproven() RecoveryProgressProof {
	return RecoveryProgressProof{recoveryProgressProof: recoveryProgressUnproven}
}

// RecoveryProgressProofVisitor receives each recovery progress proof state.
type RecoveryProgressProofVisitor interface {
	VisitProgressProven()
	VisitProgressUnproven()
}

// Accept visits p's progress proof state.
func (p RecoveryProgressProof) Accept(v RecoveryProgressProofVisitor) {
	switch p.recoveryProgressProof {
	case recoveryProgressProven:
		v.VisitProgressProven()
	case recoveryProgressUnproven:
		v.VisitProgressUnproven()
	default:
		defect.Raise("inboxfollow.RecoveryProgressProof.Accept", "the zero RecoveryProgressProof")
	}
}

// IsProven reports whether positive recovery or durable active progress has been proven.
func (p RecoveryProgressProof) IsProven() bool {
	if p.recoveryProgressProof == 0 {
		defect.Raise("inboxfollow.RecoveryProgressProof.IsProven", "the zero RecoveryProgressProof")
	}
	return p.recoveryProgressProof == recoveryProgressProven
}

// RecoveryContext carries every pure domain fact needed to decide whether an expired follow_up_ask Inbox item
// may safely self-heal back to waiting when its linked task recovers. The zero RecoveryContext is invalid;
// construct via NewRecoveryContextBuilder.
type RecoveryContext struct {
	eligibility   ItemEligibility
	waitLink      TaskWaitLink
	budget        FollowBudget
	linkState     RecoveryLinkState
	taskHealth    RecoveryTaskHealth
	progressProof RecoveryProgressProof
}

// RecoveryContextRecoveryStep is the second stage of RecoveryContextBuilder.
// The zero RecoveryContextRecoveryStep is a skipped stage and Build refuses what it leaves out.
type RecoveryContextRecoveryStep struct{ recoveryContextRecoveryStep RecoveryContext }

// RecoveryContextBuilder finalizes a validated RecoveryContext.
// The zero RecoveryContextBuilder is a skipped stage and Build refuses what it leaves out.
type RecoveryContextBuilder struct{ recoveryContextBuilder RecoveryContext }

// NewRecoveryContextBuilder starts building a RecoveryContext with item eligibility, explicit expired follow target,
// and follow check budget state.
func NewRecoveryContextBuilder(eligibility ItemEligibility, waitLink TaskWaitLink, budget FollowBudget) RecoveryContextRecoveryStep {
	return RecoveryContextRecoveryStep{
		recoveryContextRecoveryStep: RecoveryContext{
			eligibility: eligibility,
			waitLink:    waitLink,
			budget:      budget,
		},
	}
}

// Recovery supplies link confirmation, live task health, and positive post-expiry recovery/progress proof.
func (s RecoveryContextRecoveryStep) Recovery(linkState RecoveryLinkState, taskHealth RecoveryTaskHealth, progressProof RecoveryProgressProof) RecoveryContextBuilder {
	c := s.recoveryContextRecoveryStep
	c.linkState, c.taskHealth, c.progressProof = linkState, taskHealth, progressProof
	return RecoveryContextBuilder{recoveryContextBuilder: c}
}

// Build validates and returns the RecoveryContext.
func (b RecoveryContextBuilder) Build() (out outcome.Of[RecoveryContext, Fail]) {
	c := b.recoveryContextBuilder
	var parts []fail.Invalid
	parts = wrong(parts, c.eligibility != (ItemEligibility{}), "inboxfollow.recovery.no_eligibility", "eligibility")
	parts = wrong(parts, c.waitLink != (TaskWaitLink{}), "inboxfollow.recovery.no_wait_link", "waitLink")
	parts = wrong(parts, c.budget != (FollowBudget{}), "inboxfollow.recovery.no_budget", "budget")
	parts = wrong(parts, c.linkState != (RecoveryLinkState{}), "inboxfollow.recovery.no_link_state", "linkState")
	parts = wrong(parts, c.taskHealth != (RecoveryTaskHealth{}), "inboxfollow.recovery.no_task_health", "taskHealth")
	parts = wrong(parts, c.progressProof != (RecoveryProgressProof{}), "inboxfollow.recovery.no_progress_proof", "progressProof")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(c)
}

// RecoveryDecision is the pure self-heal outcome for an expired follow_up_ask Inbox item when its linked task recovers.
// The zero RecoveryDecision is invalid and every method raises a defect on it.
type RecoveryDecision struct{ recoveryDecision uint8 }

const (
	recoveryDecisionNoop uint8 = iota + 1
	recoveryDecisionSelfHealToWaiting
)

// RecoveryDecisionNoop leaves the Inbox item unchanged.
func RecoveryDecisionNoop() RecoveryDecision {
	return RecoveryDecision{recoveryDecision: recoveryDecisionNoop}
}

// RecoveryDecisionSelfHealToWaiting restores the expired follow_up_ask card back to waiting on the recovered task.
func RecoveryDecisionSelfHealToWaiting() RecoveryDecision {
	return RecoveryDecision{recoveryDecision: recoveryDecisionSelfHealToWaiting}
}

// RecoveryDecisionVisitor receives each possible task-recovery decision.
type RecoveryDecisionVisitor interface {
	VisitNoop()
	VisitSelfHealToWaiting()
}

// Accept visits d's concrete recovery decision.
func (d RecoveryDecision) Accept(v RecoveryDecisionVisitor) {
	switch d.recoveryDecision {
	case recoveryDecisionNoop:
		v.VisitNoop()
	case recoveryDecisionSelfHealToWaiting:
		v.VisitSelfHealToWaiting()
	default:
		defect.Raise("inboxfollow.RecoveryDecision.Accept", "the zero RecoveryDecision")
	}
}

// IsNoop reports whether d leaves the item unchanged.
func (d RecoveryDecision) IsNoop() bool {
	if d.recoveryDecision == 0 {
		defect.Raise("inboxfollow.RecoveryDecision.IsNoop", "the zero RecoveryDecision")
	}
	return d.recoveryDecision == recoveryDecisionNoop
}

// IsSelfHealToWaiting reports whether d restores the expired follow_up_ask item back to waiting.
func (d RecoveryDecision) IsSelfHealToWaiting() bool {
	if d.recoveryDecision == 0 {
		defect.Raise("inboxfollow.RecoveryDecision.IsSelfHealToWaiting", "the zero RecoveryDecision")
	}
	return d.recoveryDecision == recoveryDecisionSelfHealToWaiting
}

// DecideTaskRecovery deterministically decides whether an expired follow_up_ask Inbox item
// may safely self-heal back to waiting after its confirmed linked task recovers.
func DecideTaskRecovery(ctx RecoveryContext) RecoveryDecision {
	if ctx.eligibility == (ItemEligibility{}) || ctx.waitLink == (TaskWaitLink{}) ||
		ctx.budget == (FollowBudget{}) || ctx.linkState == (RecoveryLinkState{}) ||
		ctx.taskHealth == (RecoveryTaskHealth{}) || ctx.progressProof == (RecoveryProgressProof{}) {
		defect.Raise("inboxfollow.DecideTaskRecovery", "the zero RecoveryContext")
	}
	if ctx.eligibility != ItemEligibilityEligible() ||
		ctx.waitLink != TaskWaitLinkExplicit() ||
		!ctx.budget.IsExhausted() ||
		!ctx.linkState.IsConfirmed() ||
		!ctx.taskHealth.IsHealthy() ||
		!ctx.progressProof.IsProven() {
		return RecoveryDecisionNoop()
	}
	return RecoveryDecisionSelfHealToWaiting()
}
