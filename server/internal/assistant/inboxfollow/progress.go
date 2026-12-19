package inboxfollow

import (
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// TaskProgressKind identifies a non-terminal progress signal on a linked open task that warrants
// re-evaluating an explicit task-follow Inbox subscription. The zero TaskProgressKind is invalid
// and every method raises a defect on it.
type TaskProgressKind struct{ taskProgressKind uint8 }

const (
	taskProgressBlocked uint8 = iota + 1
	taskProgressNeedsOwner
)

// TaskProgressKindBlocked marks a task that became blocked, parked, timed out, or waiting on an external/dependency blocker.
func TaskProgressKindBlocked() TaskProgressKind {
	return TaskProgressKind{taskProgressKind: taskProgressBlocked}
}

// TaskProgressKindNeedsOwner marks a task waiting on the owner's decision or verification (needs_user / user_check / WaitUser).
func TaskProgressKindNeedsOwner() TaskProgressKind {
	return TaskProgressKind{taskProgressKind: taskProgressNeedsOwner}
}

// ParseTaskProgressKind decodes a non-terminal task progress signal token.
func ParseTaskProgressKind(raw string) (out outcome.Of[TaskProgressKind, Fail]) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "blocked":
		return out.Ok(TaskProgressKindBlocked())
	case "needs_owner":
		return out.Ok(TaskProgressKindNeedsOwner())
	default:
		return out.Err(invalidValue("inboxfollow.progress.invalid_kind", "progressKind"))
	}
}

// TaskProgressKindVisitor receives each non-terminal task progress kind.
type TaskProgressKindVisitor interface {
	VisitBlocked()
	VisitNeedsOwner()
}

// Accept visits the task progress kind.
func (k TaskProgressKind) Accept(v TaskProgressKindVisitor) {
	switch k.taskProgressKind {
	case taskProgressBlocked:
		v.VisitBlocked()
	case taskProgressNeedsOwner:
		v.VisitNeedsOwner()
	default:
		defect.Raise("inboxfollow.TaskProgressKind.Accept", "the zero TaskProgressKind")
	}
}

// IsBlocked reports whether k is a blocked/parked/timed-out progress signal.
func (k TaskProgressKind) IsBlocked() bool {
	if k.taskProgressKind == 0 {
		defect.Raise("inboxfollow.TaskProgressKind.IsBlocked", "the zero TaskProgressKind")
	}
	return k.taskProgressKind == taskProgressBlocked
}

// IsNeedsOwner reports whether k is a needs_user/user_check/WaitUser progress signal.
func (k TaskProgressKind) IsNeedsOwner() bool {
	if k.taskProgressKind == 0 {
		defect.Raise("inboxfollow.TaskProgressKind.IsNeedsOwner", "the zero TaskProgressKind")
	}
	return k.taskProgressKind == taskProgressNeedsOwner
}

// NewTaskProgressDedupKey builds a collision-free idempotency key for (taskID, kind, transition).
// Its prefix is distinct from terminal task event dedup keys so progress marks never mask terminal settlement.
func NewTaskProgressDedupKey(taskID FollowTaskID, kind TaskProgressKind, transition EventStamp) DedupKey {
	if taskID.followTaskID == "" {
		defect.Raise("inboxfollow.NewTaskProgressDedupKey", "the zero FollowTaskID")
	}
	kindToken := ""
	switch kind.taskProgressKind {
	case taskProgressBlocked:
		kindToken = "blocked"
	case taskProgressNeedsOwner:
		kindToken = "needs_owner"
	default:
		defect.Raise("inboxfollow.NewTaskProgressDedupKey", "the zero TaskProgressKind")
	}
	token := transition.eventStamp
	if token == "" {
		token = "0"
	}
	return DedupKey{
		dedupKey: "task_progress:" + strconv.Itoa(len(taskID.followTaskID)) + ":" + taskID.followTaskID + ":" + kindToken + ":" + token,
	}
}

// FollowBudget captures whether an Inbox follow-up still has automatic check budget remaining (Checks < 3).
// The zero FollowBudget is invalid and every method raises a defect on it.
type FollowBudget struct{ followBudget uint8 }

const (
	followBudgetAvailable uint8 = iota + 1
	followBudgetExhausted
)

// FollowBudgetAvailable marks a follow subscription with fewer than 3 checks used.
func FollowBudgetAvailable() FollowBudget { return FollowBudget{followBudget: followBudgetAvailable} }

// FollowBudgetExhausted marks a follow subscription that has reached the 3-check ceiling and must hand back to the owner.
func FollowBudgetExhausted() FollowBudget { return FollowBudget{followBudget: followBudgetExhausted} }

// FollowBudgetVisitor receives each follow-up budget state.
type FollowBudgetVisitor interface {
	VisitBudgetAvailable()
	VisitBudgetExhausted()
}

// Accept visits b's budget state.
func (b FollowBudget) Accept(v FollowBudgetVisitor) {
	switch b.followBudget {
	case followBudgetAvailable:
		v.VisitBudgetAvailable()
	case followBudgetExhausted:
		v.VisitBudgetExhausted()
	default:
		defect.Raise("inboxfollow.FollowBudget.Accept", "the zero FollowBudget")
	}
}

// IsExhausted reports whether automatic follow-up checks are exhausted.
func (b FollowBudget) IsExhausted() bool {
	if b.followBudget == 0 {
		defect.Raise("inboxfollow.FollowBudget.IsExhausted", "the zero FollowBudget")
	}
	return b.followBudget == followBudgetExhausted
}

// ExternalSyncNeed captures whether an Inbox item waiting on a task has a planned external follow-up step
// on a replyable channel (Follow.Next != "" && CanReply). The zero ExternalSyncNeed is invalid.
type ExternalSyncNeed struct{ externalSyncNeed uint8 }

const (
	externalSyncNone uint8 = iota + 1
	externalSyncWanted
)

// ExternalSyncNeedNone marks an item with no external status-update step owed while a task awaits the owner.
func ExternalSyncNeedNone() ExternalSyncNeed {
	return ExternalSyncNeed{externalSyncNeed: externalSyncNone}
}

// ExternalSyncNeedWanted marks an item with a planned follow-up step on a replyable thread that may warrant
// one constrained twin check to sync waiting status externally.
func ExternalSyncNeedWanted() ExternalSyncNeed {
	return ExternalSyncNeed{externalSyncNeed: externalSyncWanted}
}

// ExternalSyncNeedVisitor receives each external-sync state.
type ExternalSyncNeedVisitor interface {
	VisitExternalSyncNone()
	VisitExternalSyncWanted()
}

// Accept visits n's external-sync state.
func (n ExternalSyncNeed) Accept(v ExternalSyncNeedVisitor) {
	switch n.externalSyncNeed {
	case externalSyncNone:
		v.VisitExternalSyncNone()
	case externalSyncWanted:
		v.VisitExternalSyncWanted()
	default:
		defect.Raise("inboxfollow.ExternalSyncNeed.Accept", "the zero ExternalSyncNeed")
	}
}

// ProgressWakeCooldown captures whether a recent progress wake on the same linked task is still within its cooldown window.
// The zero ProgressWakeCooldown is invalid and every method raises a defect on it.
type ProgressWakeCooldown struct{ progressWakeCooldown uint8 }

const (
	progressWakeReady uint8 = iota + 1
	progressWakeCoolingDown
)

// ProgressWakeCooldownReady marks a task with no active progress-wake cooldown (or a deferred event awaiting coalescing).
func ProgressWakeCooldownReady() ProgressWakeCooldown {
	return ProgressWakeCooldown{progressWakeCooldown: progressWakeReady}
}

// ProgressWakeCooldownCoolingDown marks a task whose prior admitted progress wake occurred within the cooldown window.
func ProgressWakeCooldownCoolingDown() ProgressWakeCooldown {
	return ProgressWakeCooldown{progressWakeCooldown: progressWakeCoolingDown}
}

// ProgressWakeCooldownVisitor receives each progress-wake cooldown state.
type ProgressWakeCooldownVisitor interface {
	VisitWakeReady()
	VisitWakeCoolingDown()
}

// Accept visits c's cooldown state.
func (c ProgressWakeCooldown) Accept(v ProgressWakeCooldownVisitor) {
	switch c.progressWakeCooldown {
	case progressWakeReady:
		v.VisitWakeReady()
	case progressWakeCoolingDown:
		v.VisitWakeCoolingDown()
	default:
		defect.Raise("inboxfollow.ProgressWakeCooldown.Accept", "the zero ProgressWakeCooldown")
	}
}

// IsCoolingDown reports whether progress wakes for this task are currently in cooldown.
func (c ProgressWakeCooldown) IsCoolingDown() bool {
	if c.progressWakeCooldown == 0 {
		defect.Raise("inboxfollow.ProgressWakeCooldown.IsCoolingDown", "the zero ProgressWakeCooldown")
	}
	return c.progressWakeCooldown == progressWakeCoolingDown
}

// ProgressContext carries every pure domain fact needed to decide how an Inbox item responds to
// a non-terminal task progress transition. The zero ProgressContext is invalid; construct via NewProgressContextBuilder.
type ProgressContext struct {
	kind        TaskProgressKind
	eligibility ItemEligibility
	settlement  SettlementState
	waitLink    TaskWaitLink
	budget      FollowBudget
	syncNeed    ExternalSyncNeed
	twinState   TwinState
	cooldown    ProgressWakeCooldown
}

// ProgressContextFollowStep is the second stage of ProgressContextBuilder.
// The zero ProgressContextFollowStep is a skipped stage and Build refuses what it leaves out.
type ProgressContextFollowStep struct{ progressContextFollowStep ProgressContext }

// ProgressContextTwinStep is the third stage of ProgressContextBuilder.
// The zero ProgressContextTwinStep is a skipped stage and Build refuses what it leaves out.
type ProgressContextTwinStep struct{ progressContextTwinStep ProgressContext }

// ProgressContextBuilder finalizes a validated ProgressContext.
// The zero ProgressContextBuilder is a skipped stage and Build refuses what it leaves out.
type ProgressContextBuilder struct{ progressContextBuilder ProgressContext }

// NewProgressContextBuilder starts building a ProgressContext with signal kind, item eligibility, and dedup state.
func NewProgressContextBuilder(kind TaskProgressKind, eligibility ItemEligibility, settlement SettlementState) ProgressContextFollowStep {
	return ProgressContextFollowStep{
		progressContextFollowStep: ProgressContext{
			kind:        kind,
			eligibility: eligibility,
			settlement:  settlement,
		},
	}
}

// Follow supplies explicit task-follow match, remaining check budget, and external status-sync need.
func (s ProgressContextFollowStep) Follow(waitLink TaskWaitLink, budget FollowBudget, syncNeed ExternalSyncNeed) ProgressContextTwinStep {
	c := s.progressContextFollowStep
	c.waitLink, c.budget, c.syncNeed = waitLink, budget, syncNeed
	return ProgressContextTwinStep{progressContextTwinStep: c}
}

// Twin supplies AI twin session availability and per-task progress-wake cooldown state.
func (s ProgressContextTwinStep) Twin(twinState TwinState, cooldown ProgressWakeCooldown) ProgressContextBuilder {
	c := s.progressContextTwinStep
	c.twinState, c.cooldown = twinState, cooldown
	return ProgressContextBuilder{progressContextBuilder: c}
}

// Build validates and returns the ProgressContext.
func (b ProgressContextBuilder) Build() (out outcome.Of[ProgressContext, Fail]) {
	c := b.progressContextBuilder
	var parts []fail.Invalid
	parts = wrong(parts, c.kind != (TaskProgressKind{}), "inboxfollow.progress.no_kind", "kind")
	parts = wrong(parts, c.eligibility != (ItemEligibility{}), "inboxfollow.progress.no_eligibility", "eligibility")
	parts = wrong(parts, c.settlement != (SettlementState{}), "inboxfollow.progress.no_settlement", "settlement")
	parts = wrong(parts, c.waitLink != (TaskWaitLink{}), "inboxfollow.progress.no_wait_link", "waitLink")
	parts = wrong(parts, c.budget != (FollowBudget{}), "inboxfollow.progress.no_budget", "budget")
	parts = wrong(parts, c.syncNeed != (ExternalSyncNeed{}), "inboxfollow.progress.no_sync_need", "syncNeed")
	parts = wrong(parts, c.twinState != (TwinState{}), "inboxfollow.progress.no_twin_state", "twinState")
	parts = wrong(parts, c.cooldown != (ProgressWakeCooldown{}), "inboxfollow.progress.no_cooldown", "cooldown")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(c)
}

// ProgressDecision is the pure re-evaluation outcome for one Inbox item when a linked open task
// emits a non-terminal progress signal. The zero ProgressDecision is invalid.
type ProgressDecision struct{ progressDecision uint8 }

const (
	progressDecisionNoop uint8 = iota + 1
	progressDecisionDefer
	progressDecisionRecordChainOnly
	progressDecisionWakeTwinOnce
	progressDecisionSurfaceOwnerDue
	progressDecisionSurfaceFollowUpAsk
)

// ProgressDecisionNoop takes no action on the Inbox item.
func ProgressDecisionNoop() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionNoop}
}

// ProgressDecisionDefer skips an in-flight turn or pending policy check without stamping dedup.
func ProgressDecisionDefer() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionDefer}
}

// ProgressDecisionRecordChainOnly records a deduplicated chain note while keeping the item waiting (0 wake, 0 owner-due escalation).
func ProgressDecisionRecordChainOnly() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionRecordChainOnly}
}

// ProgressDecisionWakeTwinOnce records the chain note and queues one unified twin wake with sanitized progress context.
func ProgressDecisionWakeTwinOnce() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionWakeTwinOnce}
}

// ProgressDecisionSurfaceOwnerDue surfaces a blocked follow-up to the owner as check_due when the twin cannot run.
func ProgressDecisionSurfaceOwnerDue() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionSurfaceOwnerDue}
}

// ProgressDecisionSurfaceFollowUpAsk hands a blocked follow-up back to the owner as follow_up_ask after Checks >= 3.
func ProgressDecisionSurfaceFollowUpAsk() ProgressDecision {
	return ProgressDecision{progressDecision: progressDecisionSurfaceFollowUpAsk}
}

// ProgressDecisionVisitor receives each possible non-terminal progress decision.
type ProgressDecisionVisitor interface {
	VisitNoop()
	VisitDefer()
	VisitRecordChainOnly()
	VisitWakeTwinOnce()
	VisitSurfaceOwnerDue()
	VisitSurfaceFollowUpAsk()
}

// Accept visits d's concrete decision.
func (d ProgressDecision) Accept(v ProgressDecisionVisitor) {
	switch d.progressDecision {
	case progressDecisionNoop:
		v.VisitNoop()
	case progressDecisionDefer:
		v.VisitDefer()
	case progressDecisionRecordChainOnly:
		v.VisitRecordChainOnly()
	case progressDecisionWakeTwinOnce:
		v.VisitWakeTwinOnce()
	case progressDecisionSurfaceOwnerDue:
		v.VisitSurfaceOwnerDue()
	case progressDecisionSurfaceFollowUpAsk:
		v.VisitSurfaceFollowUpAsk()
	default:
		defect.Raise("inboxfollow.ProgressDecision.Accept", "the zero ProgressDecision")
	}
}

// IsNoop reports whether d takes no action.
func (d ProgressDecision) IsNoop() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsNoop", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionNoop
}

// IsDefer reports whether d defers without stamping dedup.
func (d ProgressDecision) IsDefer() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsDefer", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionDefer
}

// IsRecordChainOnly reports whether d writes only the deduplicated chain entry with zero wakes.
func (d ProgressDecision) IsRecordChainOnly() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsRecordChainOnly", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionRecordChainOnly
}

// IsWakeTwinOnce reports whether d queues one unified twin wake.
func (d ProgressDecision) IsWakeTwinOnce() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsWakeTwinOnce", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionWakeTwinOnce
}

// IsSurfaceOwnerDue reports whether d downgrades to owner check_due.
func (d ProgressDecision) IsSurfaceOwnerDue() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsSurfaceOwnerDue", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionSurfaceOwnerDue
}

// IsSurfaceFollowUpAsk reports whether d hands back to the owner as follow_up_ask after Checks >= 3.
func (d ProgressDecision) IsSurfaceFollowUpAsk() bool {
	if d.progressDecision == 0 {
		defect.Raise("inboxfollow.ProgressDecision.IsSurfaceFollowUpAsk", "the zero ProgressDecision")
	}
	return d.progressDecision == progressDecisionSurfaceFollowUpAsk
}

// DecideTaskProgressSignal deterministically chooses how an explicitly subscribed waiting Inbox item
// reacts to a non-terminal blocked or needs_owner task transition.
func DecideTaskProgressSignal(ctx ProgressContext) ProgressDecision {
	if ctx.kind == (TaskProgressKind{}) || ctx.eligibility == (ItemEligibility{}) ||
		ctx.settlement == (SettlementState{}) || ctx.waitLink == (TaskWaitLink{}) ||
		ctx.budget == (FollowBudget{}) || ctx.syncNeed == (ExternalSyncNeed{}) ||
		ctx.twinState == (TwinState{}) || ctx.cooldown == (ProgressWakeCooldown{}) {
		defect.Raise("inboxfollow.DecideTaskProgressSignal", "the zero ProgressContext")
	}
	if ctx.eligibility == ItemEligibilityBlocked() || ctx.waitLink != TaskWaitLinkExplicit() {
		return ProgressDecisionNoop()
	}
	if ctx.eligibility == ItemEligibilityInFlight() {
		return ProgressDecisionDefer()
	}
	if ctx.settlement == SettlementStateDuplicateEvent() {
		return ProgressDecisionNoop()
	}
	if ctx.kind.IsNeedsOwner() {
		if ctx.syncNeed == ExternalSyncNeedWanted() && !ctx.budget.IsExhausted() && !ctx.cooldown.IsCoolingDown() {
			switch ctx.twinState {
			case TwinStateReady():
				return ProgressDecisionWakeTwinOnce()
			case TwinStatePending():
				return ProgressDecisionDefer()
			}
		}
		return ProgressDecisionRecordChainOnly()
	}
	if ctx.budget.IsExhausted() {
		return ProgressDecisionSurfaceFollowUpAsk()
	}
	if ctx.cooldown.IsCoolingDown() {
		return ProgressDecisionRecordChainOnly()
	}
	switch ctx.twinState {
	case TwinStateReady():
		return ProgressDecisionWakeTwinOnce()
	case TwinStatePending():
		return ProgressDecisionDefer()
	default:
		return ProgressDecisionSurfaceOwnerDue()
	}
}
