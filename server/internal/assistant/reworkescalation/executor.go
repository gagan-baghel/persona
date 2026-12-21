package reworkescalation

import "context"

// Host is what the executor needs from the assistant root, expressed with basic types and maps so this package
// declares no exported records (the domain guard holds a new application/library package to zero). The root
// implements it with the existing continuation/handoff, dispatch and work-event primitives; the policy package never
// imports the root.
type Host interface {
	// ReworkDispatch reads the task's latest active dispatch (model_routing): tier, launcher, model, effort,
	// candidate position, candidate count and the candidate's advertised effort levels.
	ReworkDispatch(ctx context.Context, todoID string) (tier, launcher, model, effort string, candidate, of int, levels []string, ok bool)
	// ReworkContinuation stops the predecessor and starts a new Agent on the same to-do with the requested
	// candidate/effort, carrying the rework feedback as the handoff prompt. nextIndex is the strict ordered
	// candidate position for action=next (-1 otherwise). A non-nil error means the continuation could not run
	// (offline, unresolved approval, permission guard); the caller then falls back to the ordinary rework send.
	ReworkContinuation(ctx context.Context, todoID, machine, launcher, model, effort, tier, prompt, action string, nextIndex, round int) (targetModel, targetEffort string, err error)
	// ReworkEmit records the rework_escalated work event.
	ReworkEmit(ctx context.Context, detail map[string]any)
	// ReworkHandToOwner raises the owner decision for the top-action=owner case.
	ReworkHandToOwner(ctx context.Context, todoID, reason string) error
}

// Execute runs the ladder decision for one rework round. It returns the action taken and whether the ladder itself
// executed a continuation/owner hand-off. When the switch is off or the action is retry/stay, executed is false and
// the caller keeps the historical send/resume path. A non-nil error means execution was attempted and failed; the
// caller must fall back to the ordinary rework delivery.
func Execute(ctx context.Context, h Host, cfg Config, in input, todoID, machine, reworkText string) (action string, executed bool, err error) {
	plan := PlanForRound(cfg, in)
	action = plan.Action
	if !cfg.Enabled() || action == ActionStay || action == ActionRetry {
		return action, false, nil
	}
	switch action {
	case TopOwner:
		if e := h.ReworkHandToOwner(ctx, todoID, "rework ladder reached its top"); e != nil {
			return action, false, e
		}
		return action, true, nil
	case ActionEffortUp, ActionNext:
		tier, launcher, model, effort, candidate, of, levels, ok := h.ReworkDispatch(ctx, todoID)
		if !ok {
			return action, false, nil
		}
		resolvedAction, idx, nextEffort := ResolveTarget(plan, candidate, of, [][]string{levels}, effort)
		if resolvedAction == ActionStay {
			return ActionStay, false, nil
		}
		if resolvedAction == ActionRetry && action == ActionNext && candidate >= of-1 {
			// No next candidate: the planner maps this to retry-top/owner; let the ordinary send handle retry.
			return ActionRetry, false, nil
		}
		toModel, toEffort, e := h.ReworkContinuation(ctx, todoID, machine, launcher, model, nextEffort, tier, reworkText,
			resolvedAction, idx, plan.Count)
		if e != nil {
			return action, false, e
		}
		h.ReworkEmit(ctx, EventDetail(todoID, tier, plan.Count, model, effort, resolvedAction, toModel, toEffort, "rework_escalation"))
		return resolvedAction, true, nil
	default:
		return action, false, nil
	}
}
