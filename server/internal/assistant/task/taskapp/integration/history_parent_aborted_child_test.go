package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The parent session of a supervised task turned into a read-only history row (its Codex process exited) after a
// clean turn end, next to a spawned sub-agent whose last turn was interrupted. No link is live any more, yet the
// parent's clean end can stand for the round: the interrupted sub-agent must not keep the task unjudged forever.

const hpChildID = "01a27901-hp-aborted-child"

type hpRound struct {
	s        *assistant.Service
	hub      *rrHub
	database *db.DB
	todoID   string
	parentID string
	calls    int32
}

// hpStartRound settles round 1, links a spawned child on childMachine and starts round 2 on the parent.
func hpStartRound(t *testing.T, withFleet bool, childMachine string) hpRound {
	t.Helper()
	s, hub, database, todoID, parentID := setupRRTaskWithDB(t, withFleet)
	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})
	linkSpawnedChild(t, s, todoID, childMachine, hpChildID, "Aborted child", "box/"+parentID)
	s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: parentID})
	waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})
	return hpRound{s: s, hub: hub, database: database, todoID: todoID, parentID: parentID, calls: hub.judgeCalls.Load()}
}

func hpHistoryRow(machine, sid, title string, child bool, parentID string, at time.Time, rev int64) proto.Session {
	row := proto.Session{
		SessionID: sid, MachineID: machine, Agent: "codex", SourceKind: "codex_history",
		Title: title, Status: proto.StatusOffline, State: proto.StateOffline, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true}, ReadOnlyReason: "Agent stopped", UpdatedAt: at, Rev: rev,
	}
	if child {
		row.IsSubagent, row.ParentSessionID = true, parentID
	}
	return row
}

func hpLiveParentRow(parentID string, at time.Time) proto.Session {
	return proto.Session{
		SessionID: parentID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
		Title: "Codex parent", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app", UpdatedAt: at, Rev: 31,
	}
}

func (r hpRound) judged() int32 { return r.hub.judgeCalls.Load() - r.calls }

func (r hpRound) accept(t *testing.T, s *assistant.Service) error {
	t.Helper()
	_, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
		"todo_id": r.todoID, "verdict": "accepted", "note": "parent verified everything", "checks": acceptChecks(),
	})
	return err
}

// waitJudged runs the supervision loop until round 2 is judged, then a second service on the same database replays
// the ledger: the round must be judged exactly once, noted with the aborted sub-agent, and accepted.
func (r hpRound) waitJudged(t *testing.T) {
	t.Helper()
	r.runUntil(t, r.s, "round 2 judged next to the aborted history child", func() bool {
		cur := readStaleTodo(t, r.s, r.todoID)
		return cur.Supervision.ResumedAt == nil && cur.Supervision.State == "pending_review"
	})
	r.s.Close()
	s2 := assistant.New(assistant.Options{Hub: r.hub, Store: func() assistant.Store { return r.database }, Logf: safeTestLogf(t)})
	t.Cleanup(s2.Close)
	runSupervisionSweeps(t, s2, r.hub.settleIntegrationHub, 4)
	if n := r.judged(); n != 1 {
		t.Fatalf("round 2 judged %d times, want exactly 1", n)
	}
	note := false
	for _, rb := range readTodoReceipts(t, r.database, r.todoID) {
		note = note || rb.State == "done" && strings.Contains(rb.Summary, "Aborted child")
	}
	if !note {
		t.Fatalf("done receipt does not name the aborted sub-agent: %+v", readTodoReceipts(t, r.database, r.todoID))
	}
	r.hub.mu.Lock()
	lastJudge := r.hub.judgeBodies[len(r.hub.judgeBodies)-1]
	r.hub.mu.Unlock()
	if !strings.Contains(lastJudge, "Parent done") {
		t.Fatalf("judged the aborted child's words instead of the parent's: %s", lastJudge)
	}
	if err := r.accept(t, s2); err != nil {
		t.Fatalf("task_review(accepted) refused after the round was judged: %v", err)
	}
}

// runUntil runs s's supervision loop until cond holds.
func (r hpRound) runUntil(t *testing.T, s *assistant.Service, what string, cond func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	defer func() {
		cancel()
		<-done
	}()
	waitSettleUntil(t, what, 10*time.Second, cond)
}

// assertNotJudged runs sweeps and checks that round 2 stays open, unjudged and not acceptable.
func (r hpRound) assertNotJudged(t *testing.T, s *assistant.Service, why string) error {
	t.Helper()
	runSupervisionSweeps(t, s, r.hub.settleIntegrationHub, 6)
	if n := r.judged(); n != 0 {
		t.Fatalf("%s: judged %d times, want 0", why, n)
	}
	cur := readStaleTodo(t, s, r.todoID)
	if cur.Supervision.ResumedAt == nil || cur.Supervision.State == "pending_review" {
		t.Fatalf("%s: round 2 settled: %+v", why, cur.Supervision)
	}
	err := r.accept(t, s)
	if err == nil {
		t.Fatalf("%s: task_review(accepted) succeeded on an unjudged round", why)
	}
	return err
}

// TestRR4A4AbortedChildNextToCleanParent is the fourth review's A4 case: an interrupted read-only history child next
// to a parent whose turn closed cleanly, the parent still online (A4a) or itself turned into history (A4b, S-2).
func TestRR4A4AbortedChildNextToCleanParent(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct {
		name   string
		parent func(parentID string, at time.Time) proto.Session
	}{
		{"live_parent", hpLiveParentRow},
		{"history_parent", func(parentID string, at time.Time) proto.Session {
			return hpHistoryRow("box", parentID, "Codex parent", false, "", at, 31)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := hpStartRound(t, false, "box")
			t2 := time.Now().UTC()
			r.hub.setItems(r.parentID, closedCodexItems(t2, "p-2", "Parent done; all criteria verified.")...)
			r.hub.setItems(hpChildID, abortedCodexItems(t2, "c-aborted", "Half done before abort")...)
			r.hub.setSessions("box", tc.parent(r.parentID, t2),
				hpHistoryRow("box", hpChildID, "Aborted child", true, r.parentID, t2, 8))
			r.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
			r.waitJudged(t)
		})
	}
}

// TestHistoryParentAbortedChildJudgedOnce: the parent and its interrupted sub-agent are both history rows, the child
// listed as the newer one. Whether the hub heard the parent's turn end or only its sweep finds it, the parent's clean
// end is judged exactly once, the child is named in the receipt, and the task can be accepted.
func TestHistoryParentAbortedChildJudgedOnce(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, heard := range []bool{true, false} {
		t.Run(map[bool]string{true: "turn_end_heard", false: "sweep_only"}[heard], func(t *testing.T) {
			r := hpStartRound(t, true, "box")
			t2 := time.Now().UTC()
			r.hub.setItems(r.parentID, closedCodexItems(t2, "p-2", "Parent done; all criteria verified.")...)
			r.hub.setItems(hpChildID, abortedCodexItems(t2.Add(time.Second), "c-aborted", "Half done before abort")...)
			r.hub.setSessions("box",
				hpHistoryRow("box", hpChildID, "Aborted child", true, r.parentID, t2.Add(time.Second), 8),
				hpHistoryRow("box", r.parentID, "Codex parent", false, "", t2, 31))
			if heard {
				r.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
			}
			r.waitJudged(t)
		})
	}
}

// TestHistoryParentRunningChildNotJudged: the parent is a history row whose turn closed cleanly, but a linked
// sub-agent's turn is still open. A runtime that writes a native turn end has not finished while its turn is open,
// whatever its row says, so the round is not judged; once the sub-agent stops with an interrupted turn, the parent's
// clean end is judged exactly once.
func TestHistoryParentRunningChildNotJudged(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	stoppedAs := func(agent, source string, caps proto.SessionCapabilities) func(string, time.Time) proto.Session {
		return func(parentID string, at time.Time) proto.Session {
			row := hpHistoryRow("box", hpChildID, "Aborted child", true, parentID, at, 12)
			row.Agent, row.SourceKind, row.Capabilities = agent, source, &caps
			return row
		}
	}
	for _, tc := range []struct {
		name             string
		running, stopped func(parentID string, at time.Time) proto.Session
	}{
		{"codex_child_working", func(parentID string, at time.Time) proto.Session {
			return proto.Session{SessionID: hpChildID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
				Title: "Aborted child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
				IsSubagent: true, ParentSessionID: parentID, UpdatedAt: at, Rev: 9}
		}, stoppedAs("codex", "codex_history", proto.SessionCapabilities{Read: true})},
		{"codex_child_history_row_open_turn", func(parentID string, at time.Time) proto.Session {
			return hpHistoryRow("box", hpChildID, "Aborted child", true, parentID, at, 9)
		}, stoppedAs("codex", "codex_history", proto.SessionCapabilities{Read: true})},
		{"claude_child_idle_row_open_turn", func(parentID string, at time.Time) proto.Session {
			return proto.Session{SessionID: hpChildID, MachineID: "box", Agent: "claude", Title: "Aborted child",
				Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/code/app", IsSubagent: true,
				ParentSessionID: parentID, UpdatedAt: at, Rev: 9}
		}, stoppedAs("claude", "", proto.SessionCapabilities{Read: true, Terminal: true})},
		{"agy_child_history_row_open_turn", func(parentID string, at time.Time) proto.Session {
			return stoppedAs("agy", "", proto.SessionCapabilities{Read: true, Terminal: true})(parentID, at)
		}, stoppedAs("agy", "", proto.SessionCapabilities{Read: true, Terminal: true})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := hpStartRound(t, true, "box")
			t2 := time.Now().UTC()
			parent := hpHistoryRow("box", r.parentID, "Codex parent", false, "", t2, 31)
			r.hub.setItems(r.parentID, closedCodexItems(t2, "p-2", "Parent done; all criteria verified.")...)
			r.hub.setItems(hpChildID, openCodexItems(t2.Add(time.Second), "Still working on it")...)
			running := tc.running(r.parentID, t2.Add(time.Second))
			running.Rev = 9
			r.hub.setSessions("box", running, parent)
			r.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
			r.assertNotJudged(t, r.s, tc.name)

			// The child stops, then its transcript ends with the abort and its row moves with it, as a node lists them:
			// a live row is never paired with the interrupted end (that is a live session's native abort, told as such).
			t3 := t2.Add(2 * time.Second)
			r.hub.setSessions("box", tc.stopped(r.parentID, t3), parent)
			r.hub.setItems(hpChildID, abortedCodexItems(t3, "c-aborted", "Half done before abort")...)
			stopped := tc.stopped(r.parentID, t3)
			stopped.Rev++
			r.hub.setSessions("box", stopped, parent)
			r.waitJudged(t)
		})
	}
}

// TestHistoryParentAbortedChildComputerOffline: a computer the hub cannot reach is not taken as stopped. While the
// child's or the parent's computer is unreachable (its last session list still retained), the round is not judged
// and acceptance names the unreachable computer; once the computer is back, the round is judged exactly once.
func TestHistoryParentAbortedChildComputerOffline(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, offline := range []string{"box2", "box"} {
		t.Run(map[string]string{"box2": "child_computer_offline", "box": "parent_computer_offline"}[offline], func(t *testing.T) {
			r := hpStartRound(t, true, "box2")
			t2 := time.Now().UTC()
			r.hub.setItems(r.parentID, closedCodexItems(t2, "p-2", "Parent done; all criteria verified.")...)
			r.hub.setItems(hpChildID, abortedCodexItems(t2.Add(time.Second), "c-aborted", "Half done before abort")...)
			r.hub.setSessions("box", hpHistoryRow("box", r.parentID, "Codex parent", false, "", t2, 31))
			r.hub.setSessions("box2", hpHistoryRow("box2", hpChildID, "Aborted child", true, r.parentID, t2.Add(time.Second), 8))
			r.hub.setRetainedOffline(offline, true)
			r.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
			err := r.assertNotJudged(t, r.s, offline+" unreachable")
			if !containsAll(err.Error(), offline, "machine unreachable") || strings.Contains(err.Error(), "all agents have stopped") {
				t.Fatalf("refusal must name unreachable %s and not claim every agent stopped: %v", offline, err)
			}
			r.hub.setRetainedOffline(offline, false)
			r.waitJudged(t)
		})
	}
}

// TestHistoryParentAbortedNotJudgedFromChild: the reverse case keeps holding. When the main session itself was
// interrupted and exited, a spawned sub-agent's clean end does not stand for the round: the task stays unjudged.
func TestHistoryParentAbortedNotJudgedFromChild(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	r := hpStartRound(t, true, "box")
	t2 := time.Now().UTC()
	r.hub.setItems(r.parentID, abortedCodexItems(t2, "p-aborted", "Parent stopped halfway")...)
	r.hub.setItems(hpChildID, closedCodexItems(t2.Add(time.Second), "c-2", "Child finished its part.")...)
	r.hub.setSessions("box",
		hpHistoryRow("box", hpChildID, "Clean child", true, r.parentID, t2.Add(time.Second), 8),
		hpHistoryRow("box", r.parentID, "Codex parent", false, "", t2, 31))
	r.s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
	r.assertNotJudged(t, r.s, "interrupted main session")
}
