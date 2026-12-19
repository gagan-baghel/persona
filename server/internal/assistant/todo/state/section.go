package state

import "github.com/nwverse/persona/server/internal/domainkit/defect"

// SectionOf places a to-do from its two canonical states. Waiting states carry their own actor or CanWait.
// A delivery awaiting acknowledgement is finished work, not an owner decision: it is Done, and the projection shows
// it as Just finished until it is seen or a day old.
func SectionOf(lifecycle TodoLifecycle, execution ExecutionState) DisplaySection {
	if lifecycle == nil || execution == nil {
		defect.Raise("state.SectionOf", "a zero lifecycle or execution state")
	}
	switch lifecycle.todoLifecycle() {
	case lifecycleSomeday:
		return DisplaySectionSomeday()
	case lifecycleDelivered, lifecycleClosed:
		return DisplaySectionDone()
	case lifecycleCancelled:
		return DisplaySectionCancelled()
	}
	switch x := execution.(type) {
	case executionStateWaitingAgentInput:
		if x.actor == WaitActorOwner() {
			return DisplaySectionNeedsYou()
		}
		return DisplaySectionWorking()
	case executionStateWaitingOwner:
		if x.canWait == CanWaitYes() {
			return DisplaySectionCanWait()
		}
		return DisplaySectionNeedsYou()
	}
	table := [...]DisplaySection{
		executionIdle:            DisplaySectionTodo(),
		executionQueued:          DisplaySectionTodo(),
		executionRunning:         DisplaySectionWorking(),
		executionWaitingExternal: DisplaySectionWaiting(),
		executionNeedsReview:     DisplaySectionPendingReview(),
		executionStartFailed:     DisplaySectionNeedsYou(),
	}
	return table[execution.executionState()]
}
