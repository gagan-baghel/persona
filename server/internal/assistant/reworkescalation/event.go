package reworkescalation

// ReworkEscalatedEvent is the work-event kind recorded whenever the ladder moves a rework to another candidate or
// effort (session_work_events, retained 30 days).
const ReworkEscalatedEvent = "rework_escalated"

// EventDetail builds the work-event detail for a rework_escalated row the executor emits when the ladder changes
// how the task is continued. It is a pure map so the root records it through its existing WorkEvent sink; keeping the
// keys here ties the statistics read (rework_stats.go) to one vocabulary.
func EventDetail(todo, tier string, round int, fromModel, fromEffort, action, toModel, toEffort, reason string) map[string]any {
	d := map[string]any{
		"todo":   todo,
		"tier":   tier,
		"round":  round,
		"action": action,
		"reason": reason,
	}
	if fromModel != "" {
		d["from_model"] = fromModel
	}
	if fromEffort != "" {
		d["from_effort"] = fromEffort
	}
	if toModel != "" {
		d["to_model"] = toModel
	}
	if toEffort != "" {
		d["to_effort"] = toEffort
	}
	return d
}
