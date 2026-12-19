package projection

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// A wait recorded on the to-do itself (waiting_kind "external", as todo_create and task_create save it) reads as
// Waiting with what it waits for, in the legacy and the canonical placement; a wait on the owner, a closed to-do, a
// queued start, a Someday row and a prerequisite keep their own reading.
func TestLedgerExternalWaitReadsWaiting(t *testing.T) {
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	idle := func(section assistantwire.TodoDisplaySection) *assistantwire.TodoDisplayState {
		return &assistantwire.TodoDisplayState{Section: section, Lifecycle: "open", ExecutionState: "idle"}
	}
	done := now.Add(-time.Minute)
	deploy := &assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindExternalEvent, Reason: "the deploy"}
	for _, tc := range []struct {
		name      string
		kind, on  string
		canonical *assistantwire.TodoDisplayState
		edit      func(*Facts)
		phase     assistantwire.TodoPhase
		reason    assistantwire.TodoReason
		wait      *assistantwire.TodoWait
	}{
		{name: "legacy external", kind: "external", on: "the deploy\nafter the freeze",
			phase: assistantwire.TodoPhaseWaiting, reason: assistantwire.TodoReasonParked, wait: deploy},
		{name: "canonical external", kind: "external", on: "the deploy", canonical: idle("todo"),
			phase: assistantwire.TodoPhaseWaiting, reason: assistantwire.TodoReasonParked, wait: deploy},
		{name: "external with no words", kind: "external", phase: assistantwire.TodoPhaseWaiting,
			reason: assistantwire.TodoReasonParked, wait: &assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindExternalEvent}},
		{name: "owner action", kind: "owner_action", on: "sign the form", phase: assistantwire.TodoPhaseTodo, reason: assistantwire.TodoReasonRest},
		{name: "canonical owner decision", kind: "owner_decision", on: "pick a date", canonical: idle("todo"),
			phase: assistantwire.TodoPhaseTodo, reason: assistantwire.TodoReasonRest},
		{name: "closed", kind: "external", on: "the deploy", edit: func(f *Facts) { f.DoneAt = &done },
			phase: assistantwire.TodoPhaseDone, reason: assistantwire.TodoReasonClosedUnseen},
		{name: "queued start", kind: "external", on: "the deploy", edit: func(f *Facts) { f.StartQueuedAt = done },
			phase: assistantwire.TodoPhaseTodo, reason: assistantwire.TodoReasonQueued},
		{name: "canonical someday", kind: "external", on: "the deploy", canonical: idle("someday"),
			phase: assistantwire.TodoPhaseSomeday, reason: assistantwire.TodoReasonDeferred},
		{name: "a prerequisite first", kind: "external", on: "the deploy", canonical: idle("todo"),
			edit: func(f *Facts) {
				f.ActiveBlockers = []assistantwire.TodoActiveBlocker{{ID: "blk_1", Kind: "todo_done", TargetRef: "todo_prep",
					State: assistantwire.TodoBlockerStateActive, TargetTitle: "Prepare the build", TargetStatus: assistantwire.TodoBlockerTargetStatusOpen}}
			},
			phase: assistantwire.TodoPhaseWaiting, reason: assistantwire.TodoReasonParked,
			wait: &assistantwire.TodoWait{Kind: assistantwire.TodoWaitKindTodoHandoff, WaitingOn: "Prepare the build", HandoffTodoID: "todo_prep"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := Facts{ID: "todo_release", Title: "Release check", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour),
				WaitingKind: tc.kind, WaitingOn: tc.on, Canonical: tc.canonical}
			if tc.edit != nil {
				tc.edit(&f)
			}
			got := View(f, now)
			if got.Phase != tc.phase || got.Reason != tc.reason {
				t.Fatalf("view = %+v, want phase %s reason %s", got, tc.phase, tc.reason)
			}
			wait := Wait(f, now)
			if (wait == nil) != (tc.wait == nil) || wait != nil && (wait.Kind != tc.wait.Kind || wait.Reason != tc.wait.Reason ||
				wait.WaitingOn != tc.wait.WaitingOn || wait.HandoffTodoID != tc.wait.HandoffTodoID) {
				t.Fatalf("wait = %+v, want %+v", wait, tc.wait)
			}
			if tc.wait == deploy {
				externalLine(t, tc.name, got.Line, assistantwire.TodoLineKeyParked, map[string]string{assistantwire.TodoLineArgReason: "the deploy"})
			}
		})
	}
}
