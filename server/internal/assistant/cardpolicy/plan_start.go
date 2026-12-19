package cardpolicy

import "github.com/nwverse/persona/server/internal/assistantwire"

// PlanStartTask is the information a task contributes to its plan's Start card.
type PlanStartTask struct {
	skipped, readonly                               bool
	confirmOutbound                                 *bool
	sensitive, ownerStep, requestGate, continuation bool
}

// NewPlanStartTask records the owner approvals a task needs and whether it can contribute a start rule.
func NewPlanStartTask(skipped, readonly bool, confirmOutbound *bool, memoryTopics []string, ownerStep, requestGate string, continuation bool) PlanStartTask {
	return PlanStartTask{
		skipped: skipped, readonly: readonly, confirmOutbound: confirmOutbound,
		sensitive: len(memoryTopics) > 0, ownerStep: ownerStep != "", requestGate: requestGate != "", continuation: continuation,
	}
}

// PlanStartView explains why a plan is waiting and which tasks can offer a reusable Start.
// The caller filters out kinds the owner already trusts.
func PlanStartView(tasks []PlanStartTask, overlaps []assistantwire.PlanTaskOverlap, outbound bool) *assistantwire.PlanStartView {
	var legacy, ownerStep, requestGate, continuation bool
	for _, task := range tasks {
		if task.skipped {
			continue
		}
		legacy = legacy || task.confirmOutbound == nil
		outbound = outbound || task.sensitive || (task.confirmOutbound != nil && *task.confirmOutbound)
		ownerStep = ownerStep || task.ownerStep
		requestGate = requestGate || task.requestGate
		continuation = continuation || task.continuation
	}
	start := &assistantwire.PlanStartView{Reason: assistantwire.PlanStartReasonStartAuthorization, Overlaps: overlaps}
	switch {
	case outbound:
		start.Reason = assistantwire.PlanStartReasonOutboundConfirmation
	case ownerStep:
		start.Reason = assistantwire.PlanStartReasonOwnerStep
	case requestGate:
		start.Reason = assistantwire.PlanStartReasonRequestGate
	case continuation:
		start.Reason = assistantwire.PlanStartReasonContinuation
	case legacy:
		// Preserve the card's fallback for plans saved before the outbound decision.
		if len(overlaps) == 0 {
			return nil
		}
	default:
		covered := make(map[int]bool, len(overlaps))
		for _, ov := range overlaps {
			if ov.Certainty == assistantwire.PlanOverlapCertaintyConfirmed {
				covered[ov.TaskIndex] = true
			}
		}
		for i, task := range tasks {
			if !task.skipped && !task.readonly && !covered[i] {
				start.Remember = append(start.Remember, i)
			}
		}
	}
	return start
}
