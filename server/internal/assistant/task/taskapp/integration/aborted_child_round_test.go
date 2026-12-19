package integration_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// stoppedRow is a session's row once its runtime exited, as its node lists it: Codex history, or a Claude Code session
// that stopped (read-only, terminal). sub marks the row itself as a sub-agent of parentID; a session spawned through a
// task's link may well not say so.
func stoppedRow(machine, sid, title, agent string, sub bool, parentID string, at time.Time, rev int64) proto.Session {
	row := proto.Session{
		SessionID: sid, MachineID: machine, Agent: agent, SourceKind: "codex_history",
		Title: title, Status: proto.StatusOffline, State: proto.StateOffline, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true}, ReadOnlyReason: "Agent stopped", UpdatedAt: at, Rev: rev,
	}
	if agent == "claude" {
		row.SourceKind, row.Capabilities = "", &proto.SessionCapabilities{Read: true, Terminal: true, StopCause: proto.StopExit}
	}
	if sub {
		row.IsSubagent, row.ParentSessionID = true, parentID
	}
	return row
}

func lastJudgeBody(hub *rrHub) string {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.judgeBodies) == 0 {
		return ""
	}
	return hub.judgeBodies[len(hub.judgeBodies)-1]
}

func acceptTask(t *testing.T, s *assistant.Service, todoID string) error {
	t.Helper()
	_, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
		"todo_id": todoID, "verdict": "accepted", "note": "parent verified everything", "checks": acceptChecks(),
	})
	return err
}

// runLoopUntil runs s's supervision loop until cond holds.
func runLoopUntil(t *testing.T, s *assistant.Service, what string, cond func() bool) {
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

func receiptNames(t *testing.T, database *db.DB, todoID string, words ...string) bool {
	t.Helper()
	for _, rb := range readTodoReceipts(t, database, todoID) {
		if rb.State == "done" && containsAll(rb.Summary, words...) {
			return true
		}
	}
	return false
}

// staleRound is a task whose round 1 was judged while its Codex parent's last turn, the one that closed round 1, is all
// its transcript holds; round 2 was started by a spawned sub-agent alone.
type staleRound struct {
	s                              *assistant.Service
	hub                            *rrHub
	database                       *db.DB
	todoID, parentID, childID      string
	t1                             time.Time
	callsBefore                    int32
	receiptsBefore                 int
	parentTitle, childTitle, reply string
}

// startStaleRound settles round 1 through a done check (so the task turns ledger has no turn of the parent's), then
// starts round 2 on a spawned child only.
func startStaleRound(t *testing.T) staleRound {
	t.Helper()
	s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
	r := staleRound{hub: hub, database: database, todoID: todoID, parentID: parentID, childID: "01a27901-stale-child",
		parentTitle: "Codex parent", childTitle: "Round 2 child", reply: "Round 1 stale reply."}
	rr5BackdateLedger(t, database) // a hub that kept its ledger since before round 1
	s.Close()
	r.s = rr5Restart(t, hub, database, true)
	r.t1 = time.Now().UTC()
	hub.setItems(parentID, closedCodexItems(r.t1, "turn-1-stale", r.reply)...)
	runDoneCheck(t, r.s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, r.s, todoID).Supervision.State == "pending_review"
	})
	linkSpawnedChild(t, r.s, todoID, "box", r.childID, r.childTitle, "box/"+parentID)
	r.s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: r.childID})
	waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
		return readStaleTodo(t, r.s, todoID).Supervision.ResumedAt != nil
	})
	r.callsBefore, r.receiptsBefore = hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID))

	t2 := time.Now().UTC().Add(time.Second)
	hub.setItems(r.childID, abortedCodexItems(t2, "r2-child-abort", "Round 2 child aborted halfway")...)
	parent := stoppedRow("box", parentID, r.parentTitle, "codex", false, "", r.t1, 10)
	child := stoppedRow("box", r.childID, r.childTitle, "codex", true, parentID, t2, 8)
	hub.setSessions("box", child, parent)
	rr5NodeSessions(r.s, "box", child, parent)
	return r
}

// assertHeld checks, across a restart on the same database, that round 2 was neither receipted nor judged and cannot be
// accepted. A judgment that went out wrongly is waited for first, so that it is seen.
func (r *staleRound) assertHeld(t *testing.T) error {
	t.Helper()
	runSupervisionSweeps(t, r.s, r.hub.settleIntegrationHub, 8)
	if len(readTodoReceipts(t, r.database, r.todoID)) > r.receiptsBefore {
		waitSettleUntil(t, "the wrong judgment of round 2", 5*time.Second, func() bool {
			return r.hub.judgeCalls.Load() > r.callsBefore && readStaleTodo(t, r.s, r.todoID).Supervision.ResumedAt == nil
		})
	}
	r.s.Close()
	r.s = rr5Restart(t, r.hub, r.database, true)
	cur := readStaleTodo(t, r.s, r.todoID)
	judged, receipts := r.hub.judgeCalls.Load()-r.callsBefore, readTodoReceipts(t, r.database, r.todoID)
	if len(receipts) > r.receiptsBefore || judged != 0 || cur.Supervision.ResumedAt == nil || cur.Supervision.State == "pending_review" {
		t.Fatalf("round 1's clean end, before round 2 began, stood for round 2's aborted child: judged=%d state=%q resumed=%v receipts=%+v",
			judged, cur.Supervision.State, cur.Supervision.ResumedAt != nil, receipts)
	}
	err := acceptTask(t, r.s, r.todoID)
	if err == nil {
		t.Fatal("task_review(accepted) succeeded on an aborted round 2")
	}
	return err
}

// TestStaleCleanParentKeepsNextRoundAbortedChildHeld: a parent that closed round 1 cleanly and then exited does not
// stand for round 2, which only a spawned sub-agent ran and which ended interrupted. Round 2 stays held: no receipt,
// no judgment, no acceptance, and the refusal names the child that holds it.
func TestStaleCleanParentKeepsNextRoundAbortedChildHeld(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	t.Run("round_1_judged_by_done_check", func(t *testing.T) {
		r := startStaleRound(t)
		r.assertHeld(t)
	})

	t.Run("round_1_ledger_on_a_sibling", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		ctx := t.Context()
		helperID, childID := "01a27901-stale-helper", "01a27901-stale-child2"
		rr5BackdateLedger(t, database)
		s.Close()
		s = rr5Restart(t, hub, database, true)
		_ = readStaleTodo(t, s, todoID)

		// Round 1 settles through the helper's turn end: the ledger has the helper's turn, not the parent's.
		linkSpawnedChild(t, s, todoID, "box", helperID, "Round 1 helper", "box/"+parentID)
		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "p-r1-clean", "Round 1 parent reply.")...)
		hub.setItems(helperID, closedCodexItems(t1.Add(time.Second), "h-r1-clean", "Round 1 helper reply.")...)
		hub.setSessions("box",
			proto.Session{SessionID: helperID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
				Title: "Round 1 helper", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app",
				IsSubagent: true, ParentSessionID: parentID,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t1.Add(time.Second), Rev: 5},
			proto.Session{SessionID: parentID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
				Title: "Codex parent", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app",
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t1, Rev: 11})
		s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: helperID})
		runLoopUntil(t, s, "round 1 settled through the helper", func() bool {
			return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
		})
		receiptsBefore := len(readTodoReceipts(t, database, todoID))

		// Round 2: a new child starts and aborts; the parent and the helper exited with round 1's turns, the parent
		// last, so that its row is newer than the helper's.
		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 aborted child", "box/"+parentID)
		s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
		waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
		})
		callsBefore := hub.judgeCalls.Load()
		t2 := time.Now().UTC().Add(3 * time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "c2-r2-abort", "Round 2 child aborted halfway")...)
		rows := []proto.Session{
			stoppedRow("box", childID, "Round 2 aborted child", "codex", true, parentID, t2, 8),
			stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1.Add(2*time.Second), 12),
			stoppedRow("box", helperID, "Round 1 helper", "codex", true, parentID, t1.Add(time.Second), 6),
		}
		hub.setSessions("box", rows...)
		rr5NodeSessions(s, "box", rows...)
		r := staleRound{s: s, hub: hub, database: database, todoID: todoID, callsBefore: callsBefore, receiptsBefore: receiptsBefore}
		r.assertHeld(t)
	})

	t.Run("refusal_names_the_held_child", func(t *testing.T) {
		s, hub, _, todoID, parentID := setupRRTaskWithDB(t, true)
		ctx := t.Context()
		childID := "01a27901-stale-child3"

		// Round 1 settles through the parent's own turn end: the ledger has it.
		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "turn-1-ledger", "Round 1 done via its turn end.")...)
		hub.setSessions("box", proto.Session{SessionID: parentID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
			Title: "Codex parent", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app",
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t1, Rev: 11})
		s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
		runLoopUntil(t, s, "round 1 settled", func() bool {
			return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
		})

		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 child", "box/"+parentID)
		s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
		waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
		})
		callsBefore := hub.judgeCalls.Load()
		t2 := time.Now().UTC().Add(time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "r2b-child-abort", "Round 2 child aborted")...)
		child := stoppedRow("box", childID, "Round 2 child", "codex", true, parentID, t2, 8)
		parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1, 11)
		hub.setSessions("box", child, parent)
		rr5NodeSessions(s, "box", child, parent)
		runSupervisionSweeps(t, s, hub.settleIntegrationHub, 6)

		if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 {
			t.Fatalf("round 1's ledger turn judged round 2 again: judged=%d", judged)
		}
		err := acceptTask(t, s, todoID)
		if err == nil {
			t.Fatal("task_review(accepted) succeeded on an aborted round 2")
		}
		if strings.Contains(err.Error(), "waiting for completion judgment on the latest round") || !strings.Contains(err.Error(), "Round 2 child") {
			t.Fatalf("the refusal must name the child that holds round 2, not promise a judgment: %v", err)
		}
	})
}

// TestHeldRoundJudgedOnceWhenItsParentClosesInTheRound: the held round of TestStaleCleanParentKeepsNextRoundAbortedChildHeld
// is judged exactly once, on the parent's own turn, once the parent runs again within round 2, closes cleanly and exits:
// the receipt and the judgment carry round 2's words and name the aborted child, never round 1's.
func TestHeldRoundJudgedOnceWhenItsParentClosesInTheRound(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	r := startStaleRound(t)
	r.assertHeld(t)

	ctx := t.Context()
	r.s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
	t3 := time.Now().UTC().Add(time.Second)
	r.hub.setItems(r.parentID, closedCodexItems(t3, "turn-2-parent", "Round 2 parent reply: finished what the child left.")...)
	rows := []proto.Session{
		stoppedRow("box", r.childID, r.childTitle, "codex", true, r.parentID, t3.Add(-2*time.Second), 8),
		stoppedRow("box", r.parentID, r.parentTitle, "codex", false, "", t3, 14),
	}
	r.hub.setSessions("box", rows...)
	rr5NodeSessions(r.s, "box", rows...)
	r.s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: r.parentID})
	runLoopUntil(t, r.s, "round 2 judged on the parent's turn", func() bool {
		cur := readStaleTodo(t, r.s, r.todoID)
		return cur.Supervision.ResumedAt == nil && cur.Supervision.State == "pending_review"
	})
	r.s.Close()
	s2 := rr5Restart(t, r.hub, r.database, true)
	runSupervisionSweeps(t, s2, r.hub.settleIntegrationHub, 4)
	if judged := r.hub.judgeCalls.Load() - r.callsBefore; judged != 1 {
		t.Fatalf("round 2 judged %d times, want exactly 1", judged)
	}
	if body := lastJudgeBody(r.hub); !strings.Contains(body, "Round 2 parent reply") || strings.Contains(body, r.reply) {
		t.Fatalf("round 2 was judged on another turn than the parent's own in round 2: %s", body)
	}
	if !receiptNames(t, r.database, r.todoID, "Round 2 parent reply", r.childTitle) {
		t.Fatalf("done receipt does not carry round 2's reply and name the aborted child: %+v", readTodoReceipts(t, r.database, r.todoID))
	}
	if err := acceptTask(t, s2, r.todoID); err != nil {
		t.Fatalf("task_review(accepted) refused after round 2 was judged: %v", err)
	}
}

// TestReconnectBatchWithAbortedSubagentJudgedOnce: an unsupervised task's parent and its sub-agent both stop in one
// batch of their node's list (here, on the node's new connection): the parent closed its turn cleanly, the sub-agent's
// last turn was interrupted and is newer. The batch's end is taken up on the parent's turn, receipted with the
// sub-agent named, and judged once.
func TestReconnectBatchWithAbortedSubagentJudgedOnce(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	database := openIsolatedManagerDB(t)
	ctx := t.Context()
	if err := database.PutSetting(ctx, "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newRRHub(t, `{"verdict":"done","reason":"parent completed unsupervised task"}`)
	hub.setSessions("server", proto.Session{SessionID: "main0001", MachineID: "server", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant"})
	parentID, childID := "01a27901-batch-parent", "01a27901-batch-child"
	conn1 := time.Now().UTC().Add(-2 * time.Minute)
	hub.setConnectedAt("box", conn1)
	working := func(sid, title string, sub bool, rev int64) proto.Session {
		row := proto.Session{SessionID: sid, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
			Title: title, Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: conn1, Rev: rev}
		if sub {
			row.IsSubagent, row.ParentSessionID = true, parentID
		}
		return row
	}
	pWork, cWork := working(parentID, "Codex parent", false, 10), working(childID, "Aborted child", true, 5)
	hub.setSessions("box", pWork, cWork)
	s := rr5Restart(t, hub, database, true)

	now := time.Now().UTC()
	const todoID = "todo_batch_unsupervised"
	if err := database.CreateTodo(ctx, db.TodoRow{ID: todoID, Title: "Unsupervised batch task", ItemType: db.ItemTypeTask,
		Origin: "main0001", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if code, body := resumeHTTPJSON(t, s, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/box/"+parentID, nil); code != http.StatusOK {
		t.Fatalf("link parent: %d %s", code, body)
	}
	linkSpawnedChild(t, s, todoID, "box", childID, "Aborted child", "box/"+parentID)
	rr5NodeSessions(s, "box", pWork, cWork)
	waitSettleUntil(t, "both working", 3*time.Second, func() bool { return len(readStaleTodo(t, s, todoID).Agents) == 2 })
	callsBefore := hub.judgeCalls.Load()

	conn2 := time.Now().UTC()
	hub.setConnectedAt("box", conn2)
	hub.setItems(parentID, closedCodexItems(conn2, "batch-p-done", "Parent done; all checks pass.")...)
	hub.setItems(childID, abortedCodexItems(conn2.Add(time.Second), "batch-c-abort", "Halfway before abort")...)
	cHist := stoppedRow("box", childID, "Aborted child", "codex", true, parentID, conn2.Add(time.Second), 6)
	pHist := stoppedRow("box", parentID, "Codex parent", "codex", false, "", conn2, 11)
	hub.setSessions("box", cHist, pHist)
	rr5NodeSessions(s, "box", cHist, pHist)
	waitSettleUntil(t, "the batch's end judged", 10*time.Second, func() bool { return hub.judgeCalls.Load()-callsBefore >= 1 })

	s.Close()
	s2 := rr5Restart(t, hub, database, true)
	runSupervisionSweeps(t, s2, hub.settleIntegrationHub, 4)
	if judged := hub.judgeCalls.Load() - callsBefore; judged != 1 {
		t.Fatalf("the batch's end judged %d times, want exactly 1", judged)
	}
	if !receiptNames(t, database, todoID, "Parent done", "Aborted child") {
		t.Fatalf("done receipt does not carry the parent's reply and name the aborted sub-agent: %+v", readTodoReceipts(t, database, todoID))
	}
	if body := lastJudgeBody(hub); !strings.Contains(body, "Parent done") {
		t.Fatalf("judged another turn than the parent's: %s", body)
	}
}

// TestSpawnedChildWithoutSubagentFlagJudgedOnce: a child spawned through the task (its link's source is "spawned")
// whose own row does not say it is a sub-agent (Claude Code and Codex alike, with the fleet on or off) is a sub-agent
// still: once its parent closed cleanly in the round and exited, the child's interrupted end stops holding the round.
func TestSpawnedChildWithoutSubagentFlagJudgedOnce(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct {
		name      string
		withFleet bool
		agent     string
	}{
		{"claude_fleet_on", true, "claude"},
		{"codex_fleet_off", false, "codex"},
		{"codex_fleet_on", true, "codex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, database, todoID, parentID := setupRRTaskWithDB(t, tc.withFleet)
			ctx := t.Context()
			childID := "01a27901-spawned-child"
			runDoneCheck(t, s, todoID)
			waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
				return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
			})
			linkSpawnedChild(t, s, todoID, "box", childID, "Spawned child", "box/"+parentID)
			s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
			waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
				return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
			})
			callsBefore := hub.judgeCalls.Load()

			t2 := time.Now().UTC()
			hub.setItems(parentID, closedCodexItems(t2, "spawned-p2", "Parent done; all criteria verified.")...)
			hub.setItems(childID, abortedCodexItems(t2.Add(time.Second), "spawned-c-abort", "Child interrupted")...)
			child := stoppedRow("box", childID, "Spawned child", tc.agent, false, "", t2.Add(time.Second), 8)
			parent := stoppedRow("box", parentID, "Main parent", tc.agent, false, "", t2, 31)
			hub.setSessions("box", child, parent)
			if tc.withFleet {
				rr5NodeSessions(s, "box", child, parent)
			}
			s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
			runLoopUntil(t, s, "round 2 judged next to the spawned child", func() bool {
				cur := readStaleTodo(t, s, todoID)
				return cur.Supervision.ResumedAt == nil && cur.Supervision.State == "pending_review"
			})
			s.Close()
			s2 := rr5Restart(t, hub, database, tc.withFleet)
			runSupervisionSweeps(t, s2, hub.settleIntegrationHub, 4)
			if judged := hub.judgeCalls.Load() - callsBefore; judged != 1 {
				t.Fatalf("round 2 judged %d times, want exactly 1", judged)
			}
			if !receiptNames(t, database, todoID, "Parent done", "Spawned child") {
				t.Fatalf("done receipt does not name the spawned child: %+v", readTodoReceipts(t, database, todoID))
			}
			if err := acceptTask(t, s2, todoID); err != nil {
				t.Fatalf("task_review(accepted) refused: %v", err)
			}
		})
	}
}

// TestAbortedMainSessionNotReleasedByLiveSubagent: the task's main session ended interrupted and exited while a
// sub-agent it spawned is still live with a clean end. The sub-agent does not stand for the main session: the round is
// not receipted or judged on the sub-agent's words, and no receipt calls the main session a stopped sub-agent.
func TestAbortedMainSessionNotReleasedByLiveSubagent(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
	ctx := t.Context()
	childID := "01a27901-live-subagent"
	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})
	// Linked before the parent, so that no later link takes the parent's place (#6483): the child is a peer here.
	if _, err := database.LinkTodoAgentWithSource(ctx, todoID, "box", childID, "Live sub-agent", "/code/app", "codex", "",
		"spawned", "box/"+parentID, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatalf("link the sub-agent: %v", err)
	}
	s.Close()
	s = rr5Restart(t, hub, database, true)
	s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
	waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})
	callsBefore, receiptsBefore := hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID))

	t2 := time.Now().UTC()
	hub.setItems(parentID, abortedCodexItems(t2, "main-abort", "Main session aborted halfway")...)
	hub.setItems(childID, closedCodexItems(t2.Add(time.Second), "sub-done", "Sub-agent checked lint only.")...)
	abortedMain := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t2, 31)
	liveChild := proto.Session{SessionID: childID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
		Title: "Live sub-agent", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app",
		IsSubagent: true, ParentSessionID: parentID,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t2.Add(time.Second), Rev: 12}
	hub.setSessions("box", liveChild, abortedMain)
	rr5NodeSessions(s, "box", liveChild, abortedMain)
	s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 6)
	// The refusal is read from the agents as they stand: it names the interrupted main session as what holds the
	// round, never a judgment to come.
	if err := acceptTask(t, s, todoID); err == nil || !strings.Contains(err.Error(), "Codex parent") ||
		strings.Contains(err.Error(), "waiting for completion judgment") {
		t.Fatalf("task_review(accepted) must be refused, naming the interrupted main session: %v", err)
	}
	s.Close()
	s2 := rr5Restart(t, hub, database, true)

	cur := readStaleTodo(t, s2, todoID)
	judged, receipts := hub.judgeCalls.Load()-callsBefore, readTodoReceipts(t, database, todoID)
	if judged != 0 || len(receipts) > receiptsBefore || cur.Supervision.ResumedAt == nil || cur.Supervision.State == "pending_review" {
		t.Fatalf("a live sub-agent stood for the interrupted main session: judged=%d state=%q resumed=%v receipts=%+v",
			judged, cur.Supervision.State, cur.Supervision.ResumedAt != nil, receipts)
	}
	if err := acceptTask(t, s2, todoID); err == nil {
		t.Fatal("task_review(accepted) succeeded with the main session interrupted")
	}
}
