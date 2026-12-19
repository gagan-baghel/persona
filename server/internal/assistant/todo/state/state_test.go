package state_test

import (
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/state"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func TestLifecycleTransitions(t *testing.T) {
	open := state.TodoLifecycleOpen()
	someday := state.TodoLifecycleSomeday()
	delivered := state.TodoLifecycleDelivered()
	closed := state.TodoLifecycleClosed(state.CloseReasonAccepted())
	cancelled := state.TodoLifecycleCancelled()

	states := []struct {
		name  string
		value state.TodoLifecycle
		allow []state.TodoLifecycle
	}{
		{"open", open, []state.TodoLifecycle{someday, delivered, closed, cancelled}},
		{"someday", someday, []state.TodoLifecycle{open, delivered, closed, cancelled}},
		{"delivered", delivered, []state.TodoLifecycle{closed, open, cancelled}},
		{"closed", closed, []state.TodoLifecycle{open, delivered, cancelled}},
		{"cancelled", cancelled, []state.TodoLifecycle{open, cancelled}},
	}
	idle := state.ExecutionStateIdle()
	for _, from := range states {
		for _, to := range states {
			t.Run(from.name+"/"+to.name, func(t *testing.T) {
				before := snapshot(t, from.value, idle, 3, 6, 9)
				got, f := outcome.Unpack(state.TransitionLifecycle(before, before, to.value))
				for _, legal := range from.allow {
					if legal == to.value {
						reopenEpoch := int64(3)
						if (from.value == closed || from.value == cancelled) && to.value == open {
							reopenEpoch++
						}
						if f != nil || got != snapshot(t, to.value, idle, reopenEpoch, 6, 9) {
							t.Fatalf("transition produced %v, failure %s", got, domaintest.Describe(f))
						}
						return
					}
				}
				assertFailure(t, f, "refused", "state.lifecycle.illegal")
			})
		}
	}
}

func TestExecutionTransitions(t *testing.T) {
	idle := state.ExecutionStateIdle()
	queued := state.ExecutionStateQueued()
	running := state.ExecutionStateRunning()
	ask := domaintest.Ok(t, state.ParseAskID("ask-1"))
	agent := agentInput(t, ask, state.WaitActorSupervisor())
	owner := ownerInput(t, ask, state.CanWaitNo())
	external := externalWait(t)
	review := state.ExecutionStateNeedsReview()
	failed := state.ExecutionStateStartFailed()
	states := []struct {
		name   string
		value  state.ExecutionState
		answer opt.Option[state.AskID]
		allow  []state.ExecutionState
	}{
		{"idle", idle, opt.None[state.AskID](), []state.ExecutionState{queued, running, failed, review, owner, agent, external}},
		{"queued", queued, opt.None[state.AskID](), []state.ExecutionState{running, failed, review, owner, external}},
		{"running", running, opt.None[state.AskID](), []state.ExecutionState{idle, agent, review, external, failed, queued, owner}},
		{"waiting_agent_input", agent, opt.Some(ask), []state.ExecutionState{running, queued, review, owner, external}},
		{"waiting_owner", owner, opt.Some(ask), []state.ExecutionState{running, review, idle, queued, external}},
		{"waiting_external", external, opt.None[state.AskID](), []state.ExecutionState{idle, review, running, queued, owner, agent}},
		{"needs_review", review, opt.None[state.AskID](), []state.ExecutionState{running, owner, external, idle, queued, agent}},
		{"start_failed", failed, opt.None[state.AskID](), []state.ExecutionState{queued, running, idle}},
	}
	open := state.TodoLifecycleOpen()
	for _, from := range states {
		for _, to := range states {
			t.Run(from.name+"/"+to.name, func(t *testing.T) {
				before := snapshot(t, open, from.value, 3, 6, 9)
				got, f := outcome.Unpack(state.TransitionExecution(before, before, to.value, from.answer))
				for _, legal := range from.allow {
					if legal == to.value || from.value == to.value {
						runEpoch := int64(6)
						if from.value != to.value && (to.value == queued || to.value == running && (from.value == idle || from.value == failed) || to.value == failed && from.value == idle) {
							runEpoch++
						}
						if f != nil || got != snapshot(t, open, to.value, 3, runEpoch, 9) {
							t.Fatalf("transition produced %v, failure %s", got, domaintest.Describe(f))
						}
						return
					}
				}
				assertFailure(t, f, "refused", "state.execution.illegal")
			})
		}
	}
}

func TestTransitionGuards(t *testing.T) {
	open, delivered := state.TodoLifecycleOpen(), state.TodoLifecycleDelivered()
	running := state.ExecutionStateRunning()
	ask := domaintest.Ok(t, state.ParseAskID("ask-1"))
	other := domaintest.Ok(t, state.ParseAskID("ask-2"))
	waiting := ownerInput(t, ask, state.CanWaitNo())
	before := snapshot(t, open, waiting, 3, 6, 9)

	for _, tc := range []struct {
		name     string
		observed state.Snapshot
		answer   opt.Option[state.AskID]
		code     string
	}{
		{"prior_lifecycle", snapshot(t, delivered, waiting, 3, 6, 9), opt.Some(ask), "state.lifecycle.stale"},
		{"prior_execution", snapshot(t, open, running, 3, 6, 9), opt.Some(ask), "state.execution.stale"},
		{"reopen_epoch", snapshot(t, open, waiting, 2, 6, 9), opt.Some(ask), "state.reopen_epoch.stale"},
		{"run_epoch", snapshot(t, open, waiting, 3, 5, 9), opt.Some(ask), "state.run_epoch.stale"},
		{"repo_revision", snapshot(t, open, waiting, 3, 6, 8), opt.Some(ask), "state.repo_revision.stale"},
		{"replaced_ask", snapshot(t, open, ownerInput(t, other, state.CanWaitNo()), 3, 6, 9), opt.Some(ask), "state.ask_id.stale"},
		{"wrong_answer", before, opt.Some(other), "state.ask_id.stale"},
		{"missing_answer", before, opt.None[state.AskID](), "state.ask_id.stale"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, f := outcome.Unpack(state.TransitionExecution(before, tc.observed, running, tc.answer))
			assertFailure(t, f, "conflict", tc.code)
		})
	}

	agent := snapshot(t, open, agentInput(t, ask, state.WaitActorOwner()), 3, 6, 9)
	_, f := outcome.Unpack(state.TransitionExecution(agent, agent, running, opt.Some(other)))
	assertFailure(t, f, "conflict", "state.ask_id.stale")

	_, f = outcome.Unpack(state.TransitionLifecycle(before, snapshot(t, open, waiting, 3, 6, 8), delivered))
	assertFailure(t, f, "conflict", "state.repo_revision.stale")
}

func snapshot(t *testing.T, lifecycle state.TodoLifecycle, execution state.ExecutionState, reopen, run, repo int64) state.Snapshot {
	t.Helper()
	epochs := domaintest.Ok(t, state.ParseEpochs(reopen, run, repo))
	return domaintest.Ok(t, state.RestoreSnapshot(lifecycle, execution, epochs))
}

func agentInput(t *testing.T, ask state.AskID, actor state.WaitActor) state.ExecutionState {
	t.Helper()
	return domaintest.Ok(t, state.ExecutionStateWaitingAgentInput(ask, actor))
}

func ownerInput(t *testing.T, ask state.AskID, canWait state.CanWait) state.ExecutionState {
	t.Helper()
	return domaintest.Ok(t, state.ExecutionStateWaitingOwner(ask, canWait))
}

func externalWait(t *testing.T) state.ExecutionState {
	t.Helper()
	target := domaintest.Ok(t, state.ParseWaitTarget("pull_request", "example/repo#1"))
	wake := state.WakeAtTime(instant.At(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)))
	return domaintest.Ok(t, state.ExecutionStateWaitingExternal(target, wake))
}

func assertFailure(t *testing.T, f state.Fail, kind, code string) {
	t.Helper()
	if got, want := domaintest.Describe(f), kind+" "+code; got != want {
		t.Fatalf("failure = %q, want %q", got, want)
	}
}

func TestEpochsCannotWrap(t *testing.T) {
	open := state.TodoLifecycleOpen()
	closed := state.TodoLifecycleClosed(state.CloseReasonUserDone())
	idle := state.ExecutionStateIdle()

	atLimit := snapshot(t, closed, idle, math.MaxInt64, 0, 0)
	_, f := outcome.Unpack(state.TransitionLifecycle(atLimit, atLimit, open))
	assertFailure(t, f, "refused", "state.reopen_epoch.exhausted")

	atLimit = snapshot(t, open, idle, 0, math.MaxInt64, 0)
	_, f = outcome.Unpack(state.TransitionExecution(atLimit, atLimit, state.ExecutionStateQueued(), opt.None[state.AskID]()))
	assertFailure(t, f, "refused", "state.run_epoch.exhausted")
}

func TestSections(t *testing.T) {
	var noSection state.DisplaySection
	ask := domaintest.Ok(t, state.ParseAskID("ask-1"))
	executions := []struct {
		name    string
		value   state.ExecutionState
		section state.DisplaySection
	}{
		{"idle", state.ExecutionStateIdle(), state.DisplaySectionTodo()},
		{"queued", state.ExecutionStateQueued(), state.DisplaySectionTodo()},
		{"running", state.ExecutionStateRunning(), state.DisplaySectionWorking()},
		{"supervisor ask", agentInput(t, ask, state.WaitActorSupervisor()), state.DisplaySectionWorking()},
		{"agent asks owner", agentInput(t, ask, state.WaitActorOwner()), state.DisplaySectionNeedsYou()},
		{"owner ask", ownerInput(t, ask, state.CanWaitNo()), state.DisplaySectionNeedsYou()},
		{"owner ask can wait", ownerInput(t, ask, state.CanWaitYes()), state.DisplaySectionCanWait()},
		{"parked", externalWait(t), state.DisplaySectionWaiting()},
		{"review", state.ExecutionStateNeedsReview(), state.DisplaySectionPendingReview()},
		{"failed launch", state.ExecutionStateStartFailed(), state.DisplaySectionNeedsYou()},
	}
	for _, lifecycle := range []struct {
		name    string
		value   state.TodoLifecycle
		section state.DisplaySection
	}{
		{"open", state.TodoLifecycleOpen(), noSection},
		{"someday", state.TodoLifecycleSomeday(), state.DisplaySectionSomeday()},
		{"delivered", state.TodoLifecycleDelivered(), state.DisplaySectionDone()},
		{"closed", state.TodoLifecycleClosed(state.CloseReasonUserDone()), state.DisplaySectionDone()},
		{"cancelled", state.TodoLifecycleCancelled(), state.DisplaySectionCancelled()},
	} {
		for _, execution := range executions {
			t.Run(lifecycle.name+"/"+execution.name, func(t *testing.T) {
				want := lifecycle.section
				if lifecycle.name == "open" {
					want = execution.section
				}
				if got := state.SectionOf(lifecycle.value, execution.value); got != want {
					t.Fatalf("section = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestLegacyDerivation(t *testing.T) {
	open, someday := state.TodoLifecycleOpen(), state.TodoLifecycleSomeday()
	delivered, cancelled := state.TodoLifecycleDelivered(), state.TodoLifecycleCancelled()
	accepted := state.TodoLifecycleClosed(state.CloseReasonAccepted())
	ticked := state.TodoLifecycleClosed(state.CloseReasonUserDone())
	reported := state.TodoLifecycleClosed(state.CloseReasonConcernReported())
	idle, failed := state.ExecutionStateIdle(), state.ExecutionStateStartFailed()
	review, running := state.ExecutionStateNeedsReview(), state.ExecutionStateRunning()
	parked := externalWait(t)
	ask := domaintest.Ok(t, state.ParseAskID("ask-1"))
	owner := ownerInput(t, ask, state.CanWaitYes())
	for _, tc := range []struct {
		name                     string
		done, seen, someday      bool
		doneBy, err, supervision string
		observed                 state.ExecutionState
		lifecycle                state.TodoLifecycle
		execution                state.ExecutionState
	}{
		{"legacy open", false, false, false, "", "", "", nil, open, idle},
		{"someday", false, false, true, "", "", "", nil, someday, idle},
		{"user tick", true, false, false, "", "", "cancelled", nil, ticked, idle},
		{"concern report", true, false, true, "reported", "", "", nil, reported, idle},
		{"cancelled", true, false, false, "cancelled", "", "", nil, cancelled, idle},
		{"legacy review cancellation", true, false, false, "review", "", "cancelled", nil, cancelled, idle},
		{"reopened cancellation", false, false, false, "", "", "cancelled", nil, open, idle},
		{"acceptance awaits owner", true, false, false, "review", "", "accepted", nil, delivered, idle},
		{"owner saw acceptance", true, true, false, "review", "", "accepted", nil, accepted, idle},
		{"automatic completion", true, false, false, "auto", "", "", nil, delivered, idle},
		{"owner saw automatic completion", true, true, false, "auto", "", "", nil, accepted, idle},
		{"start error masquerades as done", true, false, false, "", "Launch failed", "pending_review", nil, open, failed},
		{"start error without completion", false, false, false, "", "Launch failed", "", nil, open, failed},
		{"failed start put aside", true, false, true, "", "Launch failed", "", nil, someday, failed},
		{"authenticated completion still stands", true, false, false, "review", "Launch failed", "", nil, delivered, idle},
		{"pending review", false, false, false, "", "", "pending_review", nil, open, review},
		{"legacy decision without a round", false, false, false, "", "", "needs_user", nil, open, review},
		{"legacy decision with a round", false, false, false, "", "", "needs_user", owner, open, owner},
		{"park without evidence", false, false, false, "", "", "parked", nil, open, review},
		{"parked", false, false, false, "", "", "parked", parked, open, parked},
		{"rework", false, false, false, "", "", "rework", nil, open, running},
		{"unrecognized supervision", false, false, false, "", "", "new_verdict", nil, open, idle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			completion := state.ParseLegacyCompletion(tc.done, tc.doneBy, tc.seen, tc.err)
			var observed opt.Option[state.ExecutionState]
			if tc.observed != nil {
				observed = opt.Some(tc.observed)
			}
			activity := state.ParseLegacyActivity(tc.someday, tc.supervision, observed)
			epochs := domaintest.Ok(t, state.ParseEpochs(1, 2, 3))
			got := state.DeriveLegacy(completion, activity, epochs)
			if want := snapshot(t, tc.lifecycle, tc.execution, 1, 2, 3); got != want {
				t.Fatalf("derived %v, want %v", got, want)
			}
		})
	}
}
