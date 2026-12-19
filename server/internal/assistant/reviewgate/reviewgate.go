// Package reviewgate checks evidence for read-only results consumed within a space.
// The caller enforces ledger authority, group delivery, owner decisions and work settlement.
//
//persona:layer library
package reviewgate

import "strings"

// CanCloseSpaceConsumedReadonly reports whether a bare accepted may close the task through the space
// dispatcher-self-consumption path. The arguments are the trusted facts the root review flow gathered:
// reviewerIsOrigin says the calling conversation is the task's Origin; reviewerInSpace says that origin is a
// space track conversation; readonly says the started plan assignment is read-only; hasReviewEvidence says the
// accepted review records a non-empty reason or note. Work-settlement and owner-gate checks are enforced by the
// surrounding review flow.
func CanCloseSpaceConsumedReadonly(reviewerIsOrigin, reviewerInSpace, readonly, hasReviewEvidence bool) bool {
	return reviewerIsOrigin && reviewerInSpace && readonly && hasReviewEvidence
}

// CanCloseSpaceReadonlyResult checks the original dispatcher's evidence:
// the reviewing conversation is a non-empty space track, it is the task's Origin, the assignment is read-only, and
// the conclusion carries a non-empty reason or note as the verified evidence. Main and ordinary chats fail the space
// part and keep the visible-result delivery proof in the root flow (#15566/#17728).
func CanCloseSpaceReadonlyResult(space string, inSpace, reviewerIsOrigin, readonly bool, reason, note string) bool {
	if !inSpace || strings.TrimSpace(space) == "" {
		return false
	}
	hasEvidence := strings.TrimSpace(reason) != "" || strings.TrimSpace(note) != ""
	return CanCloseSpaceConsumedReadonly(reviewerIsOrigin, true, readonly, hasEvidence)
}

// CanCloseSpaceGovernedReadonlyResult preserves the dispatcher's gate and extends it to the
// active space supervisor only while it supervises this task from the same known space.
// Adoption never overrides an explicit request to deliver the result to the owner.
func CanCloseSpaceGovernedReadonlyResult(
	reviewerSpace string, reviewerInSpace, reviewerIsOrigin bool,
	reviewerIsSpaceSupervisor, reviewerSupervisesTask bool,
	originSpace string, originSpaceKnown, readonly, explicitHumanAudience bool,
	reason, note string,
) bool {
	space := strings.TrimSpace(reviewerSpace)
	if !reviewerInSpace || space == "" || !readonly {
		return false
	}
	if strings.TrimSpace(reason) == "" && strings.TrimSpace(note) == "" {
		return false
	}
	if reviewerIsOrigin {
		return true
	}
	return !explicitHumanAudience && reviewerIsSpaceSupervisor && reviewerSupervisesTask &&
		originSpaceKnown && strings.TrimSpace(originSpace) == space
}
