package state

import (
	"math"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

type lifecycleKind uint8

const (
	lifecycleOpen lifecycleKind = iota
	lifecycleSomeday
	lifecycleDelivered
	lifecycleClosed
	lifecycleCancelled
)

type executionKind uint8

const (
	executionIdle executionKind = iota
	executionQueued
	executionRunning
	executionWaitingAgentInput
	executionWaitingOwner
	executionWaitingExternal
	executionNeedsReview
	executionStartFailed
)

// ReopenEpoch counts reopens from closed or cancelled. The zero ReopenEpoch is the initial epoch.
type ReopenEpoch struct{ reopenEpoch int64 }

// RunEpoch is the execution attempt's epoch. The zero RunEpoch is the epoch before any attempt is recorded.
type RunEpoch struct{ runEpoch int64 }

// RepoRevision is the revision of a to-do's repository associations. The zero RepoRevision is the initial revision.
type RepoRevision struct{ repoRevision int64 }

// Wire is the stored reopen epoch. Adapters only.
func (r ReopenEpoch) Wire() int64 { return r.reopenEpoch }

// Wire is the stored run epoch. Adapters only.
func (r RunEpoch) Wire() int64 { return r.runEpoch }

// Wire is the repository revision as the store carries it. Adapters only.
func (r RepoRevision) Wire() int64 { return r.repoRevision }

// Epochs carry the versions that bind a command to the work it observed. The zero Epochs is the initial versions.
type Epochs struct {
	reopen ReopenEpoch
	run    RunEpoch
	repo   RepoRevision
}

// EpochsVisitor receives the three guards carried by a snapshot.
type EpochsVisitor interface {
	VisitEpochs(reopen ReopenEpoch, run RunEpoch, repo RepoRevision)
}

// Accept tells v the three version values.
func (e Epochs) Accept(v EpochsVisitor) {
	v.VisitEpochs(e.reopen, e.run, e.repo)
}

// ParseEpochs restores nonnegative versions from storage or an observed command.
func ParseEpochs(reopen, run, repo int64) (out outcome.Of[Epochs, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, reopen >= 0, "state.reopen_epoch.negative", "reopenEpoch")
	parts = wrong(parts, run >= 0, "state.run_epoch.negative", "runEpoch")
	parts = wrong(parts, repo >= 0, "state.repo_revision.negative", "repoRevision")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Epochs{reopen: ReopenEpoch{reopen}, run: RunEpoch{run}, repo: RepoRevision{repo}})
}

// Snapshot holds both independent state axes and their optimistic guards. The zero Snapshot is missing both states.
type Snapshot struct {
	lifecycle TodoLifecycle
	execution ExecutionState
	epochs    Epochs
}

// SnapshotVisitor receives the two states and the versions that were read with them.
type SnapshotVisitor interface {
	VisitSnapshot(lifecycle TodoLifecycle, execution ExecutionState, epochs Epochs)
}

// RestoreSnapshot assembles the states and guards read together from storage.
func RestoreSnapshot(lifecycle TodoLifecycle, execution ExecutionState, epochs Epochs) (out outcome.Of[Snapshot, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, lifecycle != nil, "state.lifecycle.missing", "lifecycle")
	parts = wrong(parts, execution != nil, "state.execution.missing", "execution")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Snapshot{lifecycle: lifecycle, execution: execution, epochs: epochs})
}

// Accept tells v the snapshot's states and versions.
func (s Snapshot) Accept(v SnapshotVisitor) {
	s.known("state.Snapshot.Accept")
	v.VisitSnapshot(s.lifecycle, s.execution, s.epochs)
}

func (s Snapshot) known(op string) {
	if s.lifecycle == nil || s.execution == nil {
		defect.Raise(op, "the zero Snapshot")
	}
}

func lifecycleAllowed(from, to lifecycleKind) bool {
	table := [...]uint8{
		lifecycleOpen:      1<<lifecycleSomeday | 1<<lifecycleDelivered | 1<<lifecycleClosed | 1<<lifecycleCancelled,
		lifecycleSomeday:   1<<lifecycleOpen | 1<<lifecycleDelivered | 1<<lifecycleClosed | 1<<lifecycleCancelled,
		lifecycleDelivered: 1<<lifecycleClosed | 1<<lifecycleOpen | 1<<lifecycleCancelled,
		lifecycleClosed:    1<<lifecycleOpen | 1<<lifecycleDelivered | 1<<lifecycleCancelled,
		lifecycleCancelled: 1<<lifecycleOpen | 1<<lifecycleCancelled,
	}
	return table[from]&(1<<to) != 0
}

func executionAllowed(from, to executionKind) bool {
	table := [...]uint8{
		executionIdle:              1<<executionQueued | 1<<executionRunning | 1<<executionStartFailed | 1<<executionNeedsReview | 1<<executionWaitingOwner | 1<<executionWaitingAgentInput | 1<<executionWaitingExternal,
		executionQueued:            1<<executionRunning | 1<<executionStartFailed | 1<<executionNeedsReview | 1<<executionWaitingOwner | 1<<executionWaitingExternal,
		executionRunning:           1<<executionIdle | 1<<executionWaitingAgentInput | 1<<executionNeedsReview | 1<<executionWaitingExternal | 1<<executionStartFailed | 1<<executionQueued | 1<<executionWaitingOwner,
		executionWaitingAgentInput: 1<<executionRunning | 1<<executionQueued | 1<<executionNeedsReview | 1<<executionWaitingOwner | 1<<executionWaitingExternal | 1<<executionWaitingAgentInput,
		executionWaitingOwner:      1<<executionRunning | 1<<executionNeedsReview | 1<<executionIdle | 1<<executionQueued | 1<<executionWaitingExternal | 1<<executionWaitingOwner,
		executionWaitingExternal:   1<<executionIdle | 1<<executionNeedsReview | 1<<executionRunning | 1<<executionQueued | 1<<executionWaitingExternal | 1<<executionWaitingOwner | 1<<executionWaitingAgentInput,
		executionNeedsReview:       1<<executionRunning | 1<<executionWaitingOwner | 1<<executionWaitingExternal | 1<<executionIdle | 1<<executionQueued | 1<<executionWaitingAgentInput,
		executionStartFailed:       1<<executionQueued | 1<<executionRunning | 1<<executionIdle,
	}
	return table[from]&(1<<to) != 0
}

// TransitionLifecycle changes the lifecycle if observed still holds. Reopening a closed or cancelled item starts a
// new reopen epoch. Returning a delivery to work keeps the epoch. A terminal lifecycle ends the active execution.
func TransitionLifecycle(current, observed Snapshot, next TodoLifecycle) (out outcome.Of[Snapshot, Fail]) {
	if next == nil {
		defect.Raise("state.TransitionLifecycle", "the zero TodoLifecycle")
	}
	if f := checkObserved(current, observed); f != nil {
		return out.Err(f)
	}
	from, to := current.lifecycle.todoLifecycle(), next.todoLifecycle()
	if !lifecycleAllowed(from, to) ||
		from == lifecycleClosed && to == lifecycleDelivered && current.lifecycle != TodoLifecycleClosed(CloseReasonAccepted()) {
		return out.Err(refusal{fail.NewRefusal(fail.NewCode("state.lifecycle.illegal"))})
	}
	if to == lifecycleOpen && (from == lifecycleClosed || from == lifecycleCancelled) {
		if current.epochs.reopen.reopenEpoch == math.MaxInt64 {
			return out.Err(refusal{fail.NewRefusal(fail.NewCode("state.reopen_epoch.exhausted"))})
		}
		current.epochs.reopen.reopenEpoch++
	}
	current.lifecycle = next
	switch to {
	case lifecycleDelivered, lifecycleClosed, lifecycleCancelled:
		current.execution = ExecutionStateIdle()
	}
	return out.Ok(current)
}

// TransitionExecution changes execution if observed still holds. Updating an ask or leaving it requires its ID.
// A nil next checks that ID without moving the state. Queueing a fresh attempt or launching from idle starts a
// run epoch. Picking up the queue and resuming the current run keep it.
func TransitionExecution(current, observed Snapshot, next ExecutionState, answer opt.Option[AskID]) (out outcome.Of[Snapshot, Fail]) {
	if f := checkObserved(current, observed); f != nil {
		return out.Err(f)
	}
	if askOf(current.execution) != answer {
		return out.Err(stale("state.ask_id.stale"))
	}
	if next == nil || current.execution == next {
		return out.Ok(current)
	}
	from, to := current.execution.executionState(), next.executionState()
	if !executionAllowed(from, to) {
		return out.Err(refusal{fail.NewRefusal(fail.NewCode("state.execution.illegal"))})
	}
	if to == executionQueued || to == executionRunning && (from == executionIdle || from == executionStartFailed) ||
		to == executionStartFailed && from == executionIdle {
		if current.epochs.run.runEpoch == math.MaxInt64 {
			return out.Err(refusal{fail.NewRefusal(fail.NewCode("state.run_epoch.exhausted"))})
		}
		current.epochs.run.runEpoch++
	}
	current.execution = next
	return out.Ok(current)
}

func askOf(s ExecutionState) opt.Option[AskID] {
	switch x := s.(type) {
	case executionStateWaitingAgentInput:
		return opt.Some(x.ask)
	case executionStateWaitingOwner:
		return opt.Some(x.ask)
	default:
		return opt.None[AskID]()
	}
}

func checkObserved(current, observed Snapshot) Fail {
	current.known("state.transition")
	observed.known("state.transition")
	switch {
	case current.epochs.reopen != observed.epochs.reopen:
		return stale("state.reopen_epoch.stale")
	case current.epochs.run != observed.epochs.run:
		return stale("state.run_epoch.stale")
	case current.epochs.repo != observed.epochs.repo:
		return stale("state.repo_revision.stale")
	case current.lifecycle != observed.lifecycle:
		return stale("state.lifecycle.stale")
	case current.execution.executionState() != observed.execution.executionState():
		return stale("state.execution.stale")
	case askOf(current.execution) != askOf(observed.execution):
		return stale("state.ask_id.stale")
	case current.execution != observed.execution:
		return stale("state.execution.stale")
	default:
		return nil
	}
}

func stale(code string) Fail {
	return conflict{fail.NewConflict(fail.NewCode(code))}
}
