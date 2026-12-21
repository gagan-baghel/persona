package reworkescalation

// ResolveTarget turns a planner result and the tier's ordered candidate list into the concrete next target:
// (action, candidateIndex, effort). candidateIndex is the candidate to start, -1/unchanged for retry/stay; effort is
// set for an effort+ step. Returning scalars keeps this package free of exported records (the domain guard holds a
// new application/library package to zero exported-field records).
//
// currentIndex is the candidate the reworked round ran on; candidateEfforts[i] is that candidate's advertised effort
// levels (nil/empty = unknown or none); candidateCount is len(candidates).
func ResolveTarget(p plan, currentIndex, candidateCount int, candidateEfforts [][]string, currentEffort string) (action string, candidateIndex int, effort string) {
	switch p.Action {
	case TopOwner:
		return TopOwner, currentIndex, ""
	case ActionNext:
		next := currentIndex + 1
		if next < 0 || next >= candidateCount {
			// The planner maps no-next to retry/owner already; stay safe here too.
			return ActionRetry, currentIndex, ""
		}
		return ActionNext, next, ""
	case ActionEffortUp:
		effort = p.Effort
		if effort == "" && currentIndex >= 0 && currentIndex < len(candidateEfforts) {
			if e, ok := NextEffort(currentEffort, candidateEfforts[currentIndex]); ok {
				effort = e
			}
		}
		if effort == "" {
			// Effort could not be raised (no levels / already max): nothing concrete to change; stay.
			return ActionStay, currentIndex, ""
		}
		return ActionEffortUp, currentIndex, effort
	case ActionStay:
		return ActionStay, currentIndex, ""
	default: // retry and any unknown: same candidate with the feedback
		return ActionRetry, currentIndex, ""
	}
}
