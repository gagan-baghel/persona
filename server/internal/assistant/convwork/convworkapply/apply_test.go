package convworkapply_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convwork/convworkapply"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type fact struct {
	origin      string
	doneAt      *time.Time
	startError  string
	waitState   *assistantwire.TaskWaitState
	doneBy      string
	cancelledAt *time.Time
	phase       assistantwire.TaskPhase
	supervision string
}

func decorate(t *testing.T, sessions []proto.Session, facts []fact, now time.Time) {
	t.Helper()
	decorateDedup(t, sessions, facts, now, nil)
}

func decorateDedup(t *testing.T, sessions []proto.Session, facts []fact, now time.Time, dedup map[string]proto.SessionChildren) {
	t.Helper()
	convworkapply.DecorateAt(sessions, now, func(yield convworkapply.TodoYield) {
		for _, f := range facts {
			yield(f.origin, f.origin, f.doneAt, f.startError, f.waitState, f.doneBy, f.cancelledAt, f.phase, f.supervision)
		}
	}, dedup)
}

func TestDecorateAggregatesEverySourceOnce(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-time.Hour)
	old := now.Add(-25 * time.Hour)
	facts := []fact{
		{origin: "conv"},
		{origin: "conv", phase: assistantwire.TaskPhaseWaiting, waitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitUser}},
		{origin: "conv", startError: "start failed"},
		{origin: "conv", doneAt: &recent},
		{origin: "conv", doneAt: &old},
		{origin: "conv", doneAt: &recent, cancelledAt: &recent},
		{origin: "conv", phase: assistantwire.TaskPhaseWaiting, waitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal}},
		{origin: "other"},
	}
	sessions := []proto.Session{
		{
			SessionID: "conv",
			Subagents: []proto.Subagent{
				{ID: "a1", Running: true},
				{ID: "a2", UpdatedAt: recent},
				{ID: "a3", UpdatedAt: old},
			},
			Workflows: []proto.Workflow{
				{RunID: "w1", Running: true, Status: proto.WorkflowRunning},
				{RunID: "w2", Status: proto.WorkflowFailed, EndedAt: recent},
			},
			Background: []proto.BackgroundTask{{ID: "b1", Kind: proto.BackgroundTaskKindShell}, {ID: "service", Kind: "shell", Daemon: true}},
			Hierarchy:  &proto.SessionHierarchy{Children: &proto.SessionChildren{Working: 1, NeedsYou: 1}},
		},
	}
	decorate(t, sessions, facts, now)
	work := sessions[0].Work
	if work == nil {
		t.Fatal("conversation has no Work")
	}
	// todo running 1 + needs-you 1 + failed 1 + done 1; subagent running+done; workflow running+failed; shell;
	// child running+needs-you.
	if work.Running != 5 || work.NeedsYou != 2 || work.Failed != 2 || work.DoneRecent != 2 {
		t.Fatalf("counts = running %d needs_you %d failed %d done_recent %d, want 5/2/2/2",
			work.Running, work.NeedsYou, work.Failed, work.DoneRecent)
	}
}

func TestFoldedChildrenAreTheOnlyChildSource(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	sessions := []proto.Session{
		{SessionID: "conv", Hierarchy: &proto.SessionHierarchy{Children: &proto.SessionChildren{Working: 2, NeedsYou: 1}}},
		// A direct row without the parent's folded rollup is not scanned again.
		{SessionID: "child", ParentSessionID: "conv", State: proto.StateWorking},
	}
	decorate(t, sessions, nil, now)
	work := sessions[0].Work
	if work == nil || work.Running != 2 || work.NeedsYou != 1 {
		t.Fatalf("folded children = %+v, want running 2 needs_you 1", work)
	}
}

func TestTodoLinkedChildrenAreNotCountedTwice(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	sessions := []proto.Session{{
		SessionID: "conv", Hierarchy: &proto.SessionHierarchy{Children: &proto.SessionChildren{Working: 1}},
	}}
	facts := []fact{{origin: "conv"}}
	decorateDedup(t, sessions, facts, now, map[string]proto.SessionChildren{"conv": {Working: 1}})
	if got := sessions[0].Work.Running; got != 1 {
		t.Fatalf("running = %d, want the todo once", got)
	}
}

func TestTodoSupervisionAndWaitingPhase(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	waitUser := &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitUser}
	for _, tc := range []struct {
		name     string
		fact     fact
		running  int
		needsYou int
		noWork   bool
	}{
		{"supervision needs user", fact{origin: "c", supervision: "needs_user"}, 0, 1, false},
		{"supervision user check", fact{origin: "c", supervision: "user_check"}, 0, 1, false},
		{"parked", fact{origin: "c", supervision: "parked"}, 0, 0, true},
		{"supervision cancelled", fact{origin: "c", supervision: "cancelled"}, 0, 0, true},
		{"stale wait outside waiting phase", fact{origin: "c", phase: assistantwire.TaskPhaseWorking, waitState: waitUser}, 1, 0, false},
		{"waiting on user", fact{origin: "c", phase: assistantwire.TaskPhaseWaiting, waitState: waitUser}, 0, 1, false},
		{"waiting externally", fact{origin: "c", phase: assistantwire.TaskPhaseWaiting,
			waitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal}}, 0, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sessions := []proto.Session{{SessionID: "c"}}
			decorate(t, sessions, []fact{tc.fact}, now)
			if tc.noWork {
				if sessions[0].Work != nil {
					t.Fatalf("got Work %+v, want none", sessions[0].Work)
				}
				return
			}
			w := sessions[0].Work
			if w == nil || w.Running != tc.running || w.NeedsYou != tc.needsYou {
				t.Fatalf("Work = %+v, want running %d needs_you %d", w, tc.running, tc.needsYou)
			}
		})
	}
}

func TestDecoratePreservesTriageAndLeavesEmptyRowsUnset(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	original := &proto.WorkState{Phase: proto.WorkBlocked, On: proto.WaitUser, Line: "Choose a date"}
	sessions := []proto.Session{
		{SessionID: "triaged", Work: original},
		{SessionID: "empty"},
	}
	decorate(t, sessions, nil, now)
	if got := sessions[0].Work; got == nil || got.Phase != proto.WorkBlocked || got.On != proto.WaitUser || got.Line != "Choose a date" {
		t.Fatalf("triage Work = %+v", got)
	}
	if sessions[0].Work == original {
		t.Fatal("Decorate reused the old WorkState pointer")
	}
	if sessions[1].Work != nil {
		t.Fatalf("empty row got Work: %+v", sessions[1].Work)
	}
}

func TestDoneRecentWindowBoundary(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	at := now.Add(-24 * time.Hour)
	justPast := at.Add(-time.Nanosecond)
	sessions := []proto.Session{{SessionID: "conv"}, {SessionID: "conv2"}}
	facts := []fact{
		{origin: "conv", doneAt: &at},
		{origin: "conv2", doneAt: &justPast},
	}
	decorate(t, sessions, facts, now)
	if sessions[0].Work == nil || sessions[0].Work.DoneRecent != 1 {
		t.Fatalf("exactly 24h old todo: %+v", sessions[0].Work)
	}
	if sessions[1].Work != nil {
		t.Fatalf("older than 24h todo produced Work: %+v", sessions[1].Work)
	}
}
