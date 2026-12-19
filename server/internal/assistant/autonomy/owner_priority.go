package autonomy

import (
	"cmp"
	"strings"
	"time"
)

// OwnerRequestBoosted reports whether a to-do qualifies for system-level owner-requested priority elevation:
// the opt-in setting is enabled, the to-do carries hub-verified owner_requested provenance, and the owner has
// not explicitly overridden or demoted its priority.
func OwnerRequestBoosted(enabled, ownerRequested, priorityOverride bool) bool {
	return enabled && ownerRequested && !priorityOverride
}

func ownerBoostRank(enabled, ownerRequested, priorityOverride bool) int {
	if OwnerRequestBoosted(enabled, ownerRequested, priorityOverride) {
		return 0
	}
	return 1
}

// CompareBacklogPriority orders ready backlog items for supervisor backlog hints and autopull candidate selection.
// When boostEnabled is false, ordering is identical to the legacy priority -> created_at -> id comparator.
// When boostEnabled is true, verified non-overridden owner-requested items rank strictly ahead of non-owner items,
// preserving manual priority (high < normal < low), creation timestamp ascending, and ID tie-breaks within each tier.
func CompareBacklogPriority(
	boostEnabled bool,
	aOwnerReq, aOverride bool, aPriority string, aCreated time.Time, aID string,
	bOwnerReq, bOverride bool, bPriority string, bCreated time.Time, bID string,
) int {
	return cmp.Or(
		ownerBoostRank(boostEnabled, aOwnerReq, aOverride)-ownerBoostRank(boostEnabled, bOwnerReq, bOverride),
		TodoPriorityRank(aPriority)-TodoPriorityRank(bPriority),
		aCreated.Compare(bCreated),
		strings.Compare(aID, bID),
	)
}

// CompareAdmissionQueueEntry orders competing admission-queue retry entries.
// When boostEnabled is true, verified non-overridden owner-requested tasks retry first, followed by manual priority,
// FIFO QueuedAt ascending, plan creation time, plan ID, task index, and todo ID.
func CompareAdmissionQueueEntry(
	boostEnabled bool,
	aOwnerReq, aOverride bool, aPriority string, aQueuedAt, aPlanCreated time.Time, aPlanID string, aIndex int, aTodoID string,
	bOwnerReq, bOverride bool, bPriority string, bQueuedAt, bPlanCreated time.Time, bPlanID string, bIndex int, bTodoID string,
) int {
	if boostEnabled {
		if c := cmp.Or(
			ownerBoostRank(true, aOwnerReq, aOverride)-ownerBoostRank(true, bOwnerReq, bOverride),
			TodoPriorityRank(aPriority)-TodoPriorityRank(bPriority),
		); c != 0 {
			return c
		}
	}
	return cmp.Or(
		aQueuedAt.Compare(bQueuedAt),
		aPlanCreated.Compare(bPlanCreated),
		strings.Compare(aPlanID, bPlanID),
		cmp.Compare(aIndex, bIndex),
		strings.Compare(aTodoID, bTodoID),
	)
}

// ComparePlacementEntry orders competing pending-placement tasks for fallback sweeps and GET /placement/pending.
// When boostEnabled is true, verified non-overridden owner-requested tasks rank ahead of non-owner tasks, followed by
// manual priority, FIFO QueuedAt ascending, batch index, plan ID, and todo ID.
func ComparePlacementEntry(
	boostEnabled bool,
	aOwnerReq, aOverride bool, aPriority string, aQueuedAt time.Time, aBatchIdx int, aPlanID, aTodoID string,
	bOwnerReq, bOverride bool, bPriority string, bQueuedAt time.Time, bBatchIdx int, bPlanID, bTodoID string,
) int {
	if boostEnabled {
		if c := cmp.Or(
			ownerBoostRank(true, aOwnerReq, aOverride)-ownerBoostRank(true, bOwnerReq, bOverride),
			TodoPriorityRank(aPriority)-TodoPriorityRank(bPriority),
		); c != 0 {
			return c
		}
	}
	return cmp.Or(
		aQueuedAt.Compare(bQueuedAt),
		cmp.Compare(aBatchIdx, bBatchIdx),
		strings.Compare(aPlanID, bPlanID),
		strings.Compare(aTodoID, bTodoID),
	)
}
