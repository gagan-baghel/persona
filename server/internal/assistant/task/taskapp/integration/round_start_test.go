package integration_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

func reworkTask(t *testing.T, s *assistant.Service, todoID, note string) {
	t.Helper()
	if res, err := runToolOn(t, s, "server", "main0001", "task_review", map[string]any{
		"todo_id": todoID, "verdict": "rework", "note": note,
	}); err != nil {
		t.Fatalf("task_review(rework): %v (%s)", err, res)
	}
}

// startRound2 settles round 1 through a done check, links the parent's spawned child, and starts round 2 on starter
// (the parent or the child): the round's first start, as the hub heard it.
func startRound2(t *testing.T, s *assistant.Service, todoID, parentID, childID, childTitle, starter string) time.Time {
	t.Helper()
	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})
	linkSpawnedChild(t, s, todoID, "box", childID, childTitle, "box/"+parentID)
	s.TurnStarted(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: starter})
	waitSettleUntil(t, "round 2 resumed", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})
	return *readStaleTodo(t, s, todoID).Supervision.ResumedAt
}

// judgedOnce waits for round 2's judgment, then checks across a restart on the same database that it was the only one,
// made on want (the words of the turn that stands for the round), and that the task can be accepted.
func judgedOnce(t *testing.T, s *assistant.Service, hub *rrHub, database *db.DB, todoID string, callsBefore int32, want string) {
	t.Helper()
	runLoopUntil(t, s, "round 2 judged", func() bool {
		cur := readStaleTodo(t, s, todoID)
		return cur.Supervision.ResumedAt == nil && cur.Supervision.State == "pending_review"
	})
	s.Close()
	s2 := rr5Restart(t, hub, database, true)
	runSupervisionSweeps(t, s2, hub.settleIntegrationHub, 4)
	if judged := hub.judgeCalls.Load() - callsBefore; judged != 1 {
		t.Fatalf("round 2 judged %d times, want exactly 1", judged)
	}
	if body := lastJudgeBody(hub); !strings.Contains(body, want) {
		t.Fatalf("round 2 judged on another turn than %q: %s", want, body)
	}
	if err := acceptTask(t, s2, todoID); err != nil {
		t.Fatalf("task_review(accepted) refused after round 2 was judged: %v", err)
	}
}

// reworkHeld runs the supervision sweeps over a rework round that only an unheard, interrupted child ran (reading a
// transcript between them), then checks across a restart that the round was neither receipted nor judged and is
// still in rework. A judgment that went out wrongly is waited for first, so that it is seen.
func reworkHeld(t *testing.T, s *assistant.Service, hub *rrHub, database *db.DB, todoID string) {
	t.Helper()
	callsBefore, receiptsBefore, reads := hub.judgeCalls.Load(), len(readTodoReceipts(t, database, todoID)), hub.itemReads.Load()
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 6)
	waitSettleUntil(t, "a sweep read a transcript", 3*time.Second, func() bool { return hub.itemReads.Load() > reads })
	runSupervisionSweeps(t, s, hub.settleIntegrationHub, 8)
	if len(readTodoReceipts(t, database, todoID)) > receiptsBefore {
		waitSettleUntil(t, "the wrong judgment of round 2", 5*time.Second, func() bool { return hub.judgeCalls.Load() > callsBefore })
	}
	s.Close()
	s2 := rr5Restart(t, hub, database, true)
	cur, receipts := readStaleTodo(t, s2, todoID), readTodoReceipts(t, database, todoID)
	if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 || len(receipts) > receiptsBefore || cur.Supervision.State != "rework" {
		t.Fatalf("round 1's clean end, before the rework review, stood for round 2's aborted child: judged=%d state=%q receipts=%+v",
			judged, cur.Supervision.State, receipts)
	}
}

// TestReworkRoundKeepsUnheardAbortedChildHeld: after a rework review, round 2 ran only on a spawned sub-agent whose start
// the hub did not hear, and it ended interrupted. The parent's clean end from round 1 (judged by a done check, or taken
// up on a sibling's turn) came before the review: it does not stand for round 2, which is neither receipted nor judged
// on round 1's words and stays in rework.
func TestReworkRoundKeepsUnheardAbortedChildHeld(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)

	t.Run("round_1_judged_by_done_check", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		childID := "01a27901-rework-child"
		rr5BackdateLedger(t, database)
		s.Close()
		s = rr5Restart(t, hub, database, true)
		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "rework-p1", "Round 1 stale reply.")...)
		runDoneCheck(t, s, todoID)
		waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
			return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
		})
		reworkTask(t, s, todoID, "Please fix the edge case before acceptance")
		if cur := readStaleTodo(t, s, todoID); cur.Supervision.State != "rework" || cur.Supervision.ResumedAt != nil {
			t.Fatalf("after rework: state=%q resumed=%v", cur.Supervision.State, cur.Supervision.ResumedAt)
		}
		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 unheard child", "box/"+parentID)
		t2 := time.Now().UTC().Add(time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "rework-c2-abort", "Round 2 child aborted halfway")...)
		rows := []proto.Session{
			stoppedRow("box", childID, "Round 2 unheard child", "codex", true, parentID, t2, 8),
			stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1, 10),
		}
		hub.setSessions("box", rows...)
		rr5NodeSessions(s, "box", rows...)
		reworkHeld(t, s, hub, database, todoID)
	})

	t.Run("round_1_ledger_on_a_sibling", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		ctx := t.Context()
		helperID, childID := "01a27901-rework-helper", "01a27901-rework-child2"
		rr5BackdateLedger(t, database)
		s.Close()
		s = rr5Restart(t, hub, database, true)
		_ = readStaleTodo(t, s, todoID)

		linkSpawnedChild(t, s, todoID, "box", helperID, "Round 1 helper", "box/"+parentID)
		t1 := time.Now().UTC()
		hub.setItems(parentID, closedCodexItems(t1, "rework-p1b", "Round 1 parent reply.")...)
		hub.setItems(helperID, closedCodexItems(t1.Add(time.Second), "rework-h1", "Round 1 helper reply.")...)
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
		reworkTask(t, s, todoID, "Rework needed after the helper's round")
		linkSpawnedChild(t, s, todoID, "box", childID, "Round 2 unheard child", "box/"+parentID)
		t2 := time.Now().UTC().Add(3 * time.Second)
		hub.setItems(childID, abortedCodexItems(t2, "rework-c2b-abort", "Round 2 child aborted")...)
		rows := []proto.Session{
			stoppedRow("box", childID, "Round 2 unheard child", "codex", true, parentID, t2, 8),
			stoppedRow("box", parentID, "Codex parent", "codex", false, "", t1.Add(2*time.Second), 12),
			stoppedRow("box", helperID, "Round 1 helper", "codex", true, parentID, t1.Add(time.Second), 6),
		}
		hub.setSessions("box", rows...)
		rr5NodeSessions(s, "box", rows...)
		reworkHeld(t, s, hub, database, todoID)
	})
}

// TestParentCleanEndStandsAfterChildStartsLater: in a rework round the parent starts, spawns a child, closes its turn
// cleanly and exits; the child then starts a turn of its own (which moves resumed_at past the parent's end) and ends
// interrupted. The parent's end is still within the round: round 2 is judged exactly once, on the parent's words.
func TestParentCleanEndStandsAfterChildStartsLater(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
	ctx := t.Context()
	childID := "01a27901-later-child"
	runDoneCheck(t, s, todoID)
	waitSettleUntil(t, "round 1 pending_review", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.State == "pending_review"
	})
	reworkTask(t, s, todoID, "Add verification and clean up")
	linkSpawnedChild(t, s, todoID, "box", childID, "Spawned child", "box/"+parentID)
	s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
	waitSettleUntil(t, "round 2 resumed on the parent", 3*time.Second, func() bool {
		return readStaleTodo(t, s, todoID).Supervision.ResumedAt != nil
	})
	t2 := *readStaleTodo(t, s, todoID).Supervision.ResumedAt
	callsBefore := hub.judgeCalls.Load()

	hub.setItems(parentID, closedCodexItems(t2, "later-p2", "Round 2 parent done; delegated the check to the child.")...)
	parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t2, 31)
	working := proto.Session{SessionID: childID, MachineID: "box", Agent: "codex", SourceKind: "codex_app_server",
		Title: "Spawned child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
		IsSubagent: true, ParentSessionID: parentID,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: t2, Rev: 7}
	hub.setSessions("box", working, parent)
	rr5NodeSessions(s, "box", working, parent)
	s.TurnEnded(ctx, assistant.SessionRef{MachineID: "box", SessionID: parentID})
	waitSettleUntil(t, "the hub's clock past the parent's end", 3*time.Second, func() bool {
		return time.Now().UTC().After(t2.Add(time.Millisecond))
	})
	s.TurnStarted(ctx, assistant.SessionRef{MachineID: "box", SessionID: childID})
	waitSettleUntil(t, "resumed_at moved past the parent's end", 3*time.Second, func() bool {
		r := readStaleTodo(t, s, todoID).Supervision.ResumedAt
		return r != nil && r.After(t2)
	})

	t4 := time.Now().UTC().Add(time.Second)
	hub.setItems(childID, abortedCodexItems(t4, "later-c2-abort", "Child aborted during verification")...)
	child := stoppedRow("box", childID, "Spawned child", "codex", true, parentID, t4, 8)
	hub.setSessions("box", child, parent)
	rr5NodeSessions(s, "box", child, parent)
	judgedOnce(t, s, hub, database, todoID, callsBefore, "Round 2 parent done")
	if !receiptNames(t, database, todoID, "Round 2 parent done", "Spawned child") {
		t.Fatalf("done receipt does not carry the parent's reply and name the aborted child: %+v", readTodoReceipts(t, database, todoID))
	}
}

// TestRoundClockSkew: the turn ends in transcripts carry their computer's clock, the round's start the hub's. A parent
// the hub heard start round 2 counts its clean end even when its computer's clock is behind (or the end is stamped
// exactly at the round's start): round 2 is judged exactly once. A parent the hub did not hear start round 2 does not
// count a round 1 end that a clock ahead put after round 2's start: round 2 stays held.
func TestRoundClockSkew(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct {
		name string
		skew time.Duration // the parent's end relative to round 2's start, as its computer stamps it
	}{
		{"computer_clock_500ms_behind", -500 * time.Millisecond},
		{"end_stamped_at_the_round_start", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
			childID := "01a27901-skew-child"
			resumed := startRound2(t, s, todoID, parentID, childID, "Aborted child", parentID)
			callsBefore := hub.judgeCalls.Load()

			end := resumed.Add(tc.skew)
			hub.setItems(parentID, closedCodexItems(end, "skew-p2", "Parent done in round 2.")...)
			hub.setItems(childID, abortedCodexItems(resumed.Add(time.Second), "skew-c2", "Child aborted")...)
			rows := []proto.Session{
				stoppedRow("box", childID, "Aborted child", "codex", true, parentID, resumed.Add(time.Second), 8),
				stoppedRow("box", parentID, "Codex parent", "codex", false, "", end, 31),
			}
			hub.setSessions("box", rows...)
			rr5NodeSessions(s, "box", rows...)
			s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: parentID})
			judgedOnce(t, s, hub, database, todoID, callsBefore, "Parent done in round 2")
		})
	}

	t.Run("computer_clock_5s_ahead_keeps_round_1_out", func(t *testing.T) {
		s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
		childID := "01a27901-skew-ahead-child"
		rr5BackdateLedger(t, database)
		s.Close()
		s = rr5Restart(t, hub, database, true)
		ahead := time.Now().UTC().Add(5 * time.Second) // round 1's end, by a clock 5s ahead of the hub's
		hub.setItems(parentID, closedCodexItems(ahead, "skew-p1-stale", "Round 1 reply by a clock ahead.")...)
		startRound2(t, s, todoID, parentID, childID, "Round 2 child", childID)
		r := staleRound{s: s, hub: hub, database: database, todoID: todoID, callsBefore: hub.judgeCalls.Load(),
			receiptsBefore: len(readTodoReceipts(t, database, todoID))}

		hub.setItems(childID, abortedCodexItems(ahead.Add(2*time.Second), "skew-c2-abort", "Round 2 child aborted")...)
		rows := []proto.Session{
			stoppedRow("box", childID, "Round 2 child", "codex", true, parentID, ahead.Add(2*time.Second), 8),
			stoppedRow("box", parentID, "Codex parent", "codex", false, "", ahead, 10),
		}
		hub.setSessions("box", rows...)
		rr5NodeSessions(s, "box", rows...)
		r.assertHeld(t)
	})
}

// unsupervisedTask is an unsupervised task whose Codex parent (on parentMachine) and spawned sub-agent (on childMachine,
// its row returned) are both working.
func unsupervisedTask(t *testing.T, todoID, parentMachine, parentID, childMachine, childID string) (*assistant.Service, *rrHub, *db.DB, proto.Session) {
	t.Helper()
	database := openIsolatedManagerDB(t)
	ctx := t.Context()
	if err := database.PutSetting(ctx, "assistant", map[string]any{"machine_id": "server", "main": "main0001", "done_delay_ms": 1}); err != nil {
		t.Fatal(err)
	}
	hub := newRRHub(t, `{"verdict":"done","reason":"parent completed unsupervised task"}`)
	hub.setSessions("server", proto.Session{SessionID: "main0001", MachineID: "server", Assistant: true,
		Status: proto.StatusIdle, State: proto.StateIdle, Cwd: "/home/u/.persona/assistant"})
	conn := time.Now().UTC().Add(-2 * time.Minute)
	hub.setConnectedAt(parentMachine, conn)
	hub.setConnectedAt(childMachine, conn)
	parent := proto.Session{SessionID: parentID, MachineID: parentMachine, Agent: "codex", SourceKind: "codex_app_server",
		Title: "Codex parent", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: conn, Rev: 10}
	child := proto.Session{SessionID: childID, MachineID: childMachine, Agent: "codex", SourceKind: "codex_app_server",
		Title: "Aborted child", Status: proto.StatusWorking, State: proto.StateWorking, Cwd: "/code/app",
		IsSubagent: true, ParentSessionID: parentID,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true}, UpdatedAt: conn, Rev: 5}
	if childMachine == parentMachine {
		hub.setSessions(parentMachine, parent, child)
	} else {
		hub.setSessions(parentMachine, parent)
		hub.setSessions(childMachine, child)
	}
	devs := &settleIntegrationDevices{Devices: devices.New(devices.Options{}), hub: hub.settleIntegrationHub}
	s := assistant.New(assistant.Options{Hub: hub, Devices: &rrDevices{settleIntegrationDevices: devs, rr: hub},
		Store: func() assistant.Store { return database }, Logf: safeTestLogf(t)})
	t.Cleanup(s.Close)
	now := time.Now().UTC()
	if err := database.CreateTodo(ctx, db.TodoRow{ID: todoID, Title: "Unsupervised task", ItemType: db.ItemTypeTask,
		Origin: "main0001", CreatedAt: now.Add(-time.Minute), UpdatedAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if code, body := resumeHTTPJSON(t, s, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/"+parentMachine+"/"+parentID, nil); code != http.StatusOK {
		t.Fatalf("link parent: %d %s", code, body)
	}
	linkSpawnedChild(t, s, todoID, childMachine, childID, "Aborted child", parentMachine+"/"+parentID)
	if childMachine == parentMachine {
		rr5NodeSessions(s, parentMachine, parent, child)
	} else {
		rr5NodeSessions(s, parentMachine, parent)
		rr5NodeSessions(s, childMachine, child)
	}
	waitSettleUntil(t, "both agents linked", 3*time.Second, func() bool { return len(readStaleTodo(t, s, todoID).Agents) == 2 })
	return s, hub, database, child
}

// TestUnsupervisedParentStopsBeforeAbortedChild: an unsupervised task's parent closes its turn cleanly and exits while
// its sub-agent still works, and the hub takes the parent's stop up (nothing is judged while the sub-agent works) and
// restarts, so nothing of it is left pending; the sub-agent then ends interrupted and exits, in a later list of the same
// computer or on another computer. Its stop comes in alone, yet the parent's end still stands for the round: it is
// receipted on the parent's words with the sub-agent named, and judged exactly once, also across a restart after the
// judgment.
func TestUnsupervisedParentStopsBeforeAbortedChild(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	for _, tc := range []struct{ name, todoID, childMachine string }{
		{"same_computer_later_list", "todo_unsupervised_staggered", "box"},
		{"other_computer", "todo_unsupervised_cross", "box2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parentID, childID := "01a27901-unsup-parent", "01a27901-unsup-child"
			s, hub, database, working := unsupervisedTask(t, tc.todoID, "box", parentID, tc.childMachine, childID)
			callsBefore := hub.judgeCalls.Load()
			list := func(s *assistant.Service, parent, child proto.Session) {
				if tc.childMachine == "box" {
					hub.setSessions("box", child, parent)
					rr5NodeSessions(s, "box", child, parent)
					return
				}
				hub.setSessions("box", parent)
				hub.setSessions(tc.childMachine, child)
				rr5NodeSessions(s, "box", parent)
				rr5NodeSessions(s, tc.childMachine, child)
			}

			t2 := time.Now().UTC()
			hub.setItems(parentID, closedCodexItems(t2, "unsup-p-done", "Parent finished cleanly before the child stopped.")...)
			hub.setItems(childID, abortedCodexItems(t2.Add(time.Second), "unsup-c-abort", "Child aborted after the parent exited")...)
			parent := stoppedRow("box", parentID, "Codex parent", "codex", false, "", t2, 11)
			reads := hub.itemReads.Load()
			list(s, parent, working)
			waitSettleUntil(t, "the parent's stop taken up", 3*time.Second, func() bool { return hub.itemReads.Load() > reads })
			runSupervisionSweeps(t, s, hub.settleIntegrationHub, 4)
			if judged := hub.judgeCalls.Load() - callsBefore; judged != 0 {
				t.Fatalf("judged %d times while the sub-agent still works", judged)
			}
			s.Close()
			s = rr5Restart(t, hub, database, true)
			list(s, parent, working)

			list(s, parent, stoppedRow(tc.childMachine, childID, "Aborted child", "codex", true, parentID, t2.Add(time.Second), 6))
			waitSettleUntil(t, "the round judged", 10*time.Second, func() bool { return hub.judgeCalls.Load()-callsBefore >= 1 })
			s.Close()
			s2 := rr5Restart(t, hub, database, true)
			runSupervisionSweeps(t, s2, hub.settleIntegrationHub, 4)
			if judged := hub.judgeCalls.Load() - callsBefore; judged != 1 {
				t.Fatalf("the round judged %d times, want exactly 1", judged)
			}
			if body := lastJudgeBody(hub); !strings.Contains(body, "Parent finished cleanly") {
				t.Fatalf("judged another turn than the parent's: %s", body)
			}
			if !receiptNames(t, database, tc.todoID, "Parent finished cleanly", "Aborted child") {
				t.Fatalf("done receipt does not carry the parent's reply and name the aborted sub-agent: %+v", readTodoReceipts(t, database, tc.todoID))
			}
		})
	}
}

// TestRelinkedParentStillStandsForItsRound: a parent that closed its turn in round 2 and exited is linked to the task
// again (which moves its link's time past its end) before its sub-agent ends interrupted. Its end is still the round's:
// round 2 is judged exactly once, on the parent's words.
func TestRelinkedParentStillStandsForItsRound(t *testing.T) {
	restore := assistant.SetSuperviseTimings(10*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond)
	t.Cleanup(restore)
	s, hub, database, todoID, parentID := setupRRTaskWithDB(t, true)
	childID := "01a27901-relink-child"
	resumed := startRound2(t, s, todoID, parentID, childID, "Aborted child", parentID)
	callsBefore := hub.judgeCalls.Load()

	hub.setItems(parentID, closedCodexItems(resumed, "relink-p2", "Parent done before it was linked again.")...)
	waitSettleUntil(t, "the hub's clock past the parent's end", 3*time.Second, func() bool {
		return time.Now().UTC().After(resumed.Add(time.Millisecond))
	})
	if code, body := resumeHTTPJSON(t, s, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/box/"+parentID, nil); code != http.StatusOK {
		t.Fatalf("link the parent again: %d %s", code, body)
	}
	t3 := time.Now().UTC().Add(time.Second)
	hub.setItems(childID, abortedCodexItems(t3, "relink-c2-abort", "Child aborted")...)
	rows := []proto.Session{
		stoppedRow("box", childID, "Aborted child", "codex", true, parentID, t3, 8),
		stoppedRow("box", parentID, "Codex parent", "codex", false, "", resumed, 31),
	}
	hub.setSessions("box", rows...)
	rr5NodeSessions(s, "box", rows...)
	s.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: parentID})
	judgedOnce(t, s, hub, database, todoID, callsBefore, "Parent done before it was linked again")
}
