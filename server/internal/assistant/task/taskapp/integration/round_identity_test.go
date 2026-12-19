package integration_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// pollUntil polls cond every 15ms until it holds or timeout passes, and says whether it held.
func pollUntil(timeout time.Duration, cond func() bool) bool {
	if cond() {
		return true
	}
	deadline := time.Now().Add(timeout)
	tk := time.NewTicker(15 * time.Millisecond)
	defer tk.Stop()
	for range tk.C {
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
	return false
}

// todoCheckAndWait says whether todo id has a judgment's check on it, and whether its supervision waits for its owner.
func todoCheckAndWait(t *testing.T, s *assistant.Service, id string) (hasCheck, hasWaits bool) {
	t.Helper()
	code, body := resumeHTTPJSON(t, s, http.MethodGet, "/api/v1/todos", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v1/todos = %d: %s", code, body)
	}
	var resp struct {
		Todos []struct {
			ID          string          `json:"id"`
			Check       json.RawMessage `json:"check"`
			Supervision *struct {
				Waits json.RawMessage `json:"waits"`
			} `json:"supervision"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode todos: %v", err)
	}
	for _, td := range resp.Todos {
		if td.ID == id {
			hasCheck = len(td.Check) > 0 && string(td.Check) != "null"
			hasWaits = td.Supervision != nil && len(td.Supervision.Waits) > 0 && string(td.Supervision.Waits) != "null"
			return hasCheck, hasWaits
		}
	}
	t.Fatalf("todo %s not found", id)
	return false, false
}

// heldAfterRestart runs the supervision sweeps over a round that must stay held, waits for a judgment that went out
// wrongly (so that it is seen), and restarts the hub on the same database.
func heldAfterRestart(t *testing.T, s *assistant.Service, hub *rrHub, database *db.DB, todoID string, callsBefore int32, receiptsBefore int) *assistant.Service {
	t.Helper()
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 8)
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 8)
	if len(readTodoReceipts(t, database, todoID)) > receiptsBefore {
		pollUntil(3*time.Second, func() bool {
			cur := readStaleTodo(t, s, todoID)
			return hub.judgeCalls.Load()-callsBefore >= 1 && (cur.Supervision == nil || cur.Supervision.ResumedAt == nil)
		})
	}
	s.Close()
	return rr5Restart(t, hub, database, true)
}

func setJudgeReply(hub *rrHub, reply string) {
	hub.mu.Lock()
	hub.judgeReply = reply
	hub.mu.Unlock()
}

// TestEndReadInAnEarlierRoundNeverStandsForTheNext: round 1 closed on the parent's clean end, which the hub read then. In
// round 2 only a spawned sub-agent works, and it ends interrupted; the parent's transcript still ends with round 1's
// end. That end never stands for round 2, however soon round 2 began after it (no clock window) and whatever else the
// hub heard of the parent: a start with no new end written, or a late working row of round 1's turn, which the task
// refused (it began before the turn already taken up). Round 2 stays held: no receipt, no judgment, no acceptance.
func TestEndReadInAnEarlierRoundNeverStandsForTheNext(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	t.Run("parent_heard_starting_after_rework_with_no_new_end", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		ctx := t.Context()
		childID := "01a27901-early-rework-child"
		rr5BackdateLedger(t, database)
		s.Close()
		s = rr5Restart(t, hub, database, true)

		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "early-rework-p1", "Round 1 stale reply.")...)
		runDoneCheck(t, s, todoID)
		waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
		})
		waitSettleUntil(t, "the hub's clock past round 1's end", 3*time.Second, func() bool {
			return time.Now().UTC().After(t1.Add(10 * time.Millisecond))
		})
		reworkTask(t, s, todoID, "Please fix the edge case before acceptance")
		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 aborted child", "box/"+parentID)
		s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
		waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
		})
		callsBefore, receiptsBefore := hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID))

		t2 := time.Now().UTC().Add(time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "early-rework-c2", "Round 2 child aborted")...)
		parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1, 10)
		child := stoppedRow("box", childID, "Round 2 aborted child", "codex", true, parentID, t2, 8)
		hub.setSessions("box", child, parent)
		rr5NodeSessions(s, "box", child, parent)

		s2 := heldAfterRestart(t, s, hub, database, todoID, callsBefore, receiptsBefore)
		cur, receipts := readStaleTodo(t, s2, todoID), readTodoReceipts(t, database, todoID)
		if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 || len(receipts) > receiptsBefore ||
			cur.Supervision.ResumedAt == nil || cur.Supervision.State == "pending_review" {
			t.Fatalf("round 1's end stood for round 2 after the rework: judged=%d state=%q resumed=%v receipts=%+v",
				judged, cur.Supervision.State, cur.Supervision.ResumedAt != nil, receipts)
		}
		if err := acceptTask(t, s2, todoID); err == nil {
			t.Fatal("task_review(accepted) closed round 2 on round 1's end")
		}
	})

	t.Run("late_working_row_of_the_taken_turn", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		ctx := t.Context()
		childID := "01a27901-late-row-child"

		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "late-row-p1", "Round 1 ledger reply.")...)
		done := proto.Session{SessionID: parentID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
			Title: "Codex parent", Status: proto.StatusDone, State: proto.StateIdle, Cwd: "/code/app",
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t1, Rev: 11}
		hub.setSessions("box", done)
		rr5NodeSessions(s, "box", done)
		s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
		runLoopUntil(t, s, "round 1 taken up on the parent's turn", func() bool {
			return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
		})
		waitSettleUntil(t, "the hub's clock past round 1's end", 3*time.Second, func() bool {
			return time.Now().UTC().After(t1.Add(10 * time.Millisecond))
		})

		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 aborted child", "box/"+parentID)
		s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
		waitSettleUntil(t, "round 2 resumed on the child", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
		})
		callsBefore, receiptsBefore := hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID))

		// Round 1's working row of the parent comes in late (a lower revision, older than the turn taken up).
		late := proto.Session{SessionID: parentID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
			Title: "Codex parent", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t1.Add(-time.Second), Rev: 10}
		working := proto.Session{SessionID: childID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
			Title: "Round 2 aborted child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
			IsSubagent: true, ParentSessionID: parentID,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: time.Now().UTC(), Rev: 7}
		hub.setSessions("box", working, late)
		rr5NodeSessions(s, "box", working, late)

		t2 := time.Now().UTC().Add(time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "late-row-c2", "Round 2 child aborted")...)
		parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1, 11)
		child := stoppedRow("box", childID, "Round 2 aborted child", "codex", true, parentID, t2, 8)
		hub.setSessions("box", child, parent)
		rr5NodeSessions(s, "box", child, parent)

		s2 := heldAfterRestart(t, s, hub, database, todoID, callsBefore, receiptsBefore)
		cur, receipts := readStaleTodo(t, s2, todoID), readTodoReceipts(t, database, todoID)
		if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 || len(receipts) > receiptsBefore ||
			cur.Supervision.ResumedAt == nil || cur.Supervision.State == "pending_review" {
			t.Fatalf("a refused late working row let round 1's end stand for round 2: judged=%d state=%q resumed=%v receipts=%+v",
				judged, cur.Supervision.State, cur.Supervision.ResumedAt != nil, receipts)
		}
		if err := acceptTask(t, s2, todoID); err == nil {
			t.Fatal("task_review(accepted) closed round 2, whose only work ended interrupted")
		}
	})
}

// TestAnotherTasksEndNeverStandsForANewTask: a Codex session on one computer closed a turn of another task cleanly and
// exited, seconds before a new task was created and the session linked to it with a spawned sub-agent on a second
// computer. The session never works on the new task; the sub-agent ends interrupted. The other task's end, which may
// have closed before the link, never stands for the new task's round (the hub never saw it come after anything of the
// new task's), on whichever computer: the new task is neither receipted nor judged.
func TestAnotherTasksEndNeverStandsForANewTask(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	database := openIsolatedManagerDB(t)
	ctx := t.Context()
	if err := database.PutSetting(ctx, "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newRRHub(t, `{"verdict":"done","reason":"another task's turn judged done"}`)
	hub.setSessions("server", proto.Session{SessionID: "main0001", MachineID: "server", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant"})
	now := time.Now().UTC()
	hub.setConnectedAt("box", now.Add(-2*time.Minute))
	hub.setConnectedAt("box2", now.Add(-2*time.Minute))
	parentID, childID := "01a27901-other-task-parent", "01a27901-other-task-child"

	t0 := now.Add(-2 * time.Second) // the other task's turn closed then, two seconds before the new task existed
	hub.setItems(parentID, closedCodexItems(t0, "other-task-turn", "The other task's reply, before the new task existed.")...)
	parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t0, 10)
	working := proto.Session{SessionID: childID, MachineID: "box2", Agent: "codex", SourceKind: "codex_app_server",
		Title: "New task's child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
		IsSubagent: true, ParentSessionID: parentID,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: now, Rev: 5}
	hub.setSessions("box", parent)
	hub.setSessions("box2", working)
	devs := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub.settleIntegrationHub}
	s := assistant.New(assistant.Options{Hub: hub, Devices: &rrDevices{settleIntegrationDevices: devs, rr: hub},
		Store: func() assistant.Store { return database }, Logf: safeTestLogf(t)})
	t.Cleanup(s.Close)

	const otherID, newID = "todo_other_task_done", "todo_new_task"
	doneAt := t0
	if err := database.CreateTodo(ctx, db.TodoRow{ID: otherID, Title: "Other task, done", ItemType: db.ItemTypeTask,
		Origin: "main0001", CreatedAt: t0.Add(-time.Minute), UpdatedAt: t0, DoneAt: &doneAt}); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateTodo(ctx, db.TodoRow{ID: newID, Title: "New task", ItemType: db.ItemTypeTask,
		Origin: "main0001", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if code, body := resumeHTTPJSON(t, s, http.MethodPut, "/api/v1/todos/"+newID+"/agents/box/"+parentID, nil); code != http.StatusOK {
		t.Fatalf("link the parent to the new task: %d %s", code, body)
	}
	linkSpawnedChild(t, s, newID, "box2", childID, "New task's child", "box/"+parentID)
	rr5NodeSessions(s, "box", parent)
	rr5NodeSessions(s, "box2", working)
	waitSettleUntil(t, "both linked to the new task", 3*time.Second, func() bool { return len(readStaleTodo(t, s, newID).Agents) == 2 })
	callsBefore, reads := hub.judgeCalls.Load(), hub.itemReads.Load()

	aborted := now.Add(time.Second)
	hub.setItems(childID, abortedCodexItems(aborted, "other-task-c-abort", "New task's child aborted")...)
	child := stoppedRow("box2", childID, "New task's child", "codex", true, parentID, aborted, 6)
	hub.setSessions("box2", child)
	rr5NodeSessions(s, "box2", child)
	waitSettleUntil(t, "the child's transcript read", 3*time.Second, func() bool { return hub.itemReads.Load() > reads })
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 6)
	pollUntil(time.Second, func() bool {
		return hub.judgeCalls.Load()-callsBefore >= 1 && len(readTodoReceipts(t, database, newID)) > 0
	})
	s.Close()
	s2 := rr5Restart(t, hub, database, true)

	cur, receipts := readStaleTodo(t, s2, newID), readTodoReceipts(t, database, newID)
	if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 || len(receipts) != 0 ||
		cur.Supervision != nil && cur.Supervision.State == "pending_review" {
		t.Fatalf("another task's end on box released the new task's aborted child on box2: judged=%d receipts=%+v judged on %q",
			judged, receipts, lastJudgeBody(hub))
	}
}

// TestUnheardFastParentEndStandsForItsRound: after a rework review, round 2's spawned sub-agent starts (the hub hears
// it); the parent fixes the work in a quick turn whose start the hub did not hear (between two of its node's lists),
// closes it cleanly two seconds into the round and exits; the sub-agent then ends interrupted. The parent's new end came
// after the one round 1 was judged on, so it stands for round 2: judged exactly once, on the parent's words, and the
// task can be accepted.
func TestUnheardFastParentEndStandsForItsRound(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	s, hub, _, todoID, parentID := setupRRTaskWithDB(t, true)
	ctx := t.Context()
	childID := "01a27901-fast-parent-child"

	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})
	reworkTask(t, s, todoID, "Fix the edge case in round 2")
	linkSpawnedChild(t, s, todoID, "box", childID, "Spawned child", "box/"+parentID)
	s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
	waitSettleUntil(t, "round 2 resumed on the child", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})
	resumed := *readStaleTodo(t, s, todoID).Supervision.ResumedAt
	callsBefore := hub.judgeCalls.Load()

	parentEnd, childEnd := resumed.Add(2*time.Second), resumed.Add(4*time.Second)
	hub.setItems(parentID, closedCodexItems(parentEnd, "fast-parent-p2", "Round 2 fast parent fix complete.")...)
	hub.setItems(childID, abortedCodexItems(childEnd, "fast-parent-c2", "Child aborted")...)
	parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", parentEnd, 31)
	child := stoppedRow("box", childID, "Spawned child", "codex", true, parentID, childEnd, 8)
	hub.setSessions("box", child, parent)
	rr5NodeSessions(s, "box", child, parent)

	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 8)
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 8)
	pollUntil(3*time.Second, func() bool {
		cur := readStaleTodo(t, s, todoID)
		return hub.judgeCalls.Load()-callsBefore >= 1 && cur.Supervision.ResumedAt == nil && cur.Supervision.State == "pending_review"
	})
	cur := readStaleTodo(t, s, todoID)
	if judged := hub.judgeCalls.Load() - callsBefore; judged != 1 || cur.Supervision.ResumedAt != nil || cur.Supervision.State != "pending_review" {
		t.Fatalf("the parent's unheard round 2 end left the round unjudged: judged=%d state=%q resumed=%v accept=%v",
			judged, cur.Supervision.State, cur.Supervision.ResumedAt != nil, acceptTask(t, s, todoID))
	}
	if body := lastJudgeBody(hub); !strings.Contains(body, "Round 2 fast parent fix complete") {
		t.Fatalf("judged on another turn than the parent's round 2 reply: %s", body)
	}
	if err := acceptTask(t, s, todoID); err != nil {
		t.Fatalf("task_review(accepted) refused after round 2 was judged: %v", err)
	}
}

// TestNonDoneJudgmentClosesTheRound: round 1 closed on the parent's clean end and was judged not done, or as needing
// its owner; neither leaves pending_since, a review or resumed_at behind. Round 2 runs only on a spawned sub-agent (its
// start heard or not), which ends interrupted. The judgment closed round 1 all the same: the parent's end it judged
// never stands for round 2, which is neither receipted nor judged again on round 1's words.
func TestNonDoneJudgmentClosesTheRound(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct {
		name, verdict, reply string
		heard                bool
	}{
		{"not_done_then_child_heard", "not_done", "Round 1 partial work, not finished.", true},
		{"needs_user_then_child_unheard", "needs_user", "Round 1 waiting on the owner.", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
			childID := "01a27901-non-done-child"
			rr5BackdateLedger(t, database)
			s.Close()
			s = rr5Restart(t, hub, database, true)

			setJudgeReply(hub, `{"verdict":"`+tc.verdict+`","reason":"round 1 is not finished"}`)
			t1 := time.Now().UTC()
			hub.setItems(parentID, closedCodexItems(t1, "non-done-p1", tc.reply)...)
			runDoneCheck(t, s, todoID)
			waitSettleUntil(t, "round 1's judgment kept", 3*time.Second, func() bool {
				check, waits := todoCheckAndWait(t, s, todoID)
				return hub.judgeCalls.Load() >= 1 && (check && tc.verdict == "not_done" || waits && tc.verdict == "needs_user")
			})
			setJudgeReply(hub, `{"verdict":"done","reason":"judged done on round 1's words"}`)

			linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 aborted child", "box/"+parentID)
			parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1, 10)
			if tc.heard {
				working := proto.Session{SessionID: childID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
					Title: "Round 2 aborted child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
					IsSubagent: true, ParentSessionID: parentID,
					Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: time.Now().UTC(), Rev: 5}
				hub.setSessions("box", working, parent)
				rr5NodeSessions(s, "box", working, parent)
				s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: childID})
			}
			callsBefore, receiptsBefore, reads := hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID)), hub.itemReads.Load()

			t2 := time.Now().UTC().Add(time.Second)
			hub.setItems(childID, abortedCodexItems(t2, "non-done-c2", "Round 2 child aborted")...)
			child := stoppedRow("box", childID, "Round 2 aborted child", "codex", true, parentID, t2, 6)
			hub.setSessions("box", child, parent)
			rr5NodeSessions(s, "box", child, parent)
			if !tc.heard {
				runSupervisionSweeps(t, s, hub.settleIntegrationHub, 6)
				waitSettleUntil(t, "a sweep read a transcript", 3*time.Second, func() bool { return hub.itemReads.Load() > reads })
			}

			s2 := heldAfterRestart(t, s, hub, database, todoID, callsBefore, receiptsBefore)
			cur, receipts := readStaleTodo(t, s2, todoID), readTodoReceipts(t, database, todoID)
			if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 || len(receipts) > receiptsBefore || cur.Supervision.State == "pending_review" {
				t.Fatalf("round 1's end, judged %s, stood for round 2's aborted child: judged=%d state=%q receipts=%+v",
					tc.verdict, judged, cur.Supervision.State, receipts)
			}
		})
	}
}
