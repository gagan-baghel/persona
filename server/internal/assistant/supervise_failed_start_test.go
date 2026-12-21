//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func reviewTestAsk(s *Service, id string) *todoAsk {
	ask, ok := s.todoAsks(context.Background())[id]
	if !ok {
		return nil
	}
	return &ask
}

// Accepted and cancelled reviews both settle the failed-start fields in memory and in the store, without inventing
// completion effects for a task whose Agent never ran. The unreviewed fixture is the positive failed-start control.
func TestTaskReviewClosesAFailedStart(t *testing.T) {
	for _, withStore := range []bool{false, true} {
		for _, tc := range []struct {
			verdict string
			doneBy  string
		}{{verdict: reviewCancelled, doneBy: db.DoneByCancelled}, {verdict: reviewAccepted, doneBy: db.DoneByReview}} {
			name := tc.verdict + "/memory"
			if withStore {
				name = tc.verdict + "/postgres"
			}
			t.Run(name, func(t *testing.T) {
				s, f, st := failedStartReviewService(t, withStore)
				todo := reviewTestTask(t, s, f, nil, errors.New("synthetic start failure"))
				before := todoNow(s, todo.ID)
				failSupervisionIf(t, before.StartError == "" || before.DoneAt == nil || before.DoneBy != "", "failed-start fixture = %+v", before)
				p, i, err := s.currentPlanAssignment(t.Context(), before)
				failSupervisionIf(t, err != nil || s.planWithSpace(t.Context(), p).Tasks[i].Error == "", "open failure projection: plan=%+v error=%v", p, err)
				tr := triageTodo(listedTodo{Todo: before}, noSessions, time.Now(), time.Time{}, time.UTC, false)
				failSupervisionIf(t, tr.Section != triageWaiting || tr.Rule != ruleFailedStart, "unreviewed failed start is not actionable: %+v", tr)
				waitFor(t, "the original failed-start report", func() bool {
					s.reports.mu.Lock()
					defer s.reports.mu.Unlock()
					item := s.reports.pending[todo.ID]
					return item != nil && item.state == reportFailed
				})

				s.reports.mu.Lock()
				pending := s.reports.pending[todo.ID]
				var reportBefore reportItem
				hadReport := pending != nil
				if hadReport {
					reportBefore = *pending
				}
				s.reports.mu.Unlock()
				postsBefore := len(f.appParams(AppFeishu, FeishuPost))
				textsBefore := len(f.appParams(AppFeishu, FeishuText))
				pushesBefore := len(f.pushed())
				planEvents := strings.Count(f.eventTypes(), "task_plan")

				args := map[string]any{"verdict": tc.verdict, "note": "review the failed start"}
				if tc.verdict == reviewAccepted {
					args["checks"] = completeReviewChecks(todoNow(s, todo.ID))
				}
				if _, err := reviewErr(s, todo.ID, args); err != nil {
					t.Fatal(err)
				}
				s.tasks.outcomeRuns.Wait()
				got := todoNow(s, todo.ID)
				if got.StartError != "" || got.DoneBy != tc.doneBy || got.DoneAt == nil {
					t.Fatalf("reviewed failed start = %+v, want start_error empty and done_by %q", got, tc.doneBy)
				}
				if wire := s.planWithSpace(t.Context(), p).Tasks[i]; wire.Error != "" || wire.ErrorCode != "" || wire.WorkspaceError != nil || wire.RetryWith != nil {
					t.Fatalf("closed task still advertises the previous failure: %+v", wire)
				}
				failSupervisionIf(t, strings.Count(f.eventTypes(), "task_plan") <= planEvents, "connected clients were not told to replace the stale plan")
				failSupervisionIf(t, p.Tasks[i].Error == "", "client projection erased the historical failed attempt")
				if database, ok := st.(*db.DB); ok {
					stored, err := database.GetTodo(context.Background(), todo.ID)
					if err != nil || stored.StartError != got.StartError || stored.DoneBy != got.DoneBy || stored.DoneAt == nil || !stored.DoneAt.Equal(*got.DoneAt) {
						t.Fatalf("stored = %+v, memory = %+v, err=%v", stored, got, err)
					}
				}
				tr = triageTodo(listedTodo{Todo: got}, noSessions, time.Now(), time.Time{}, time.UTC, false)
				failSupervisionIf(t, tr.Section == triageWaiting || tr.Rule == ruleFailedStart, "the reviewed failed start still asks for action: %+v", tr)

				s.reports.mu.Lock()
				afterReport := s.reports.pending[todo.ID]
				s.reports.mu.Unlock()
				if hadReport != (afterReport != nil) || hadReport && (afterReport.state != reportBefore.state || afterReport.text != reportBefore.text) {
					t.Fatalf("a close report was added: before=%+v, after=%+v", reportBefore, afterReport)
				}
				if askOf(s, todo.ID) != nil || len(f.appParams(AppFeishu, FeishuPost)) != postsBefore ||
					len(f.appParams(AppFeishu, FeishuText)) != textsBefore || len(f.pushed()) != pushesBefore {
					t.Fatalf("a conclusion or notification was added: ask=%+v posts=%d texts=%d pushes=%d",
						askOf(s, todo.ID), len(f.appParams(AppFeishu, FeishuPost)), len(f.appParams(AppFeishu, FeishuText)), len(f.pushed()))
				}
				s.tasks.mu.Lock()
				outcome := false
				for key := range s.tasks.outcomes {
					outcome = outcome || strings.HasPrefix(key, "outcome:"+todo.ID+":")
				}
				s.tasks.mu.Unlock()
				failSupervisionIf(t, outcome, "an outcome was recorded for a task that never started")
			})
		}
	}
}

// The predecessor failed to start and was cancelled; its continuation is parked. Only the predecessor's stale
// failed-start reminder disappears. The continuation and its lineage remain open, parked, and need no owner decision.
func TestCancelledFailedStartWithParkedContinuation(t *testing.T) {
	for _, withStore := range []bool{false, true} {
		name := "memory"
		if withStore {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s, f, _ := failedStartReviewService(t, withStore)
			title := "cancelled failed start with a parked continuation"
			first := reviewTestTask(t, s, f, map[string]any{"title": title}, errors.New("synthetic start failure"))
			// Reconstruct a historical successor chain. New continues calls now reopen first in place.
			second, err := s.createTaskTodo(context.Background(), title, "Continue the original fix", "conv1", "", "")
			requireSupervisionOK(t, err)
			brief, err := s.ensureTaskBrief(context.Background(), first)
			requireSupervisionOK(t, err)
			requireSupervisionOK(t, s.linkTaskBrief(context.Background(), brief.ID, second.ID, first.ID, "the first Agent did not start"))
			requireSupervisionOK(t, s.linkTodoAgent(context.Background(), second.ID, "box", "legacy-agent", title, "/code/app", "claude"))
			stoppedAt := time.Now().Add(-time.Minute)
			s.todos.mu.Lock()
			s.todos.todos[second.ID].Agents[0].ReleasedAt = &stoppedAt
			s.todos.mu.Unlock()
			s.superviseTodo(context.Background(), second.ID, "conv1", brief.Criteria, brief.ExpectNow)

			raw, err := s.todoView(context.Background(), second.ID)
			requireSupervisionOK(t, err)
			var view struct {
				Lineage []LineageStep `json:"lineage"`
			}
			if err := json.Unmarshal(raw, &view); err != nil || len(view.Lineage) != 2 ||
				view.Lineage[0].TodoID != first.ID || view.Lineage[1].TodoID != second.ID || view.Lineage[1].Continues != first.ID {
				t.Fatalf("continuation lineage = %+v, raw=%s, err=%v", view.Lineage, raw, err)
			}
			if _, err := reviewErr(s, first.ID, map[string]any{"verdict": reviewCancelled, "note": "the replacement has the work"}); err != nil {
				t.Fatal(err)
			}
			if _, err := reviewErr(s, second.ID, waitingPark()); err != nil {
				t.Fatal(err)
			}

			firstNow, secondNow := todoNow(s, first.ID), todoNow(s, second.ID)
			firstTriage := triageTodo(listedTodo{Todo: firstNow}, noSessions, time.Now(), time.Time{}, time.UTC, false)
			if firstNow.StartError != "" || firstNow.DoneBy != db.DoneByCancelled || firstTriage.Section == triageWaiting || firstTriage.Rule == ruleFailedStart {
				t.Fatalf("cancelled predecessor still has a failed-start reminder: todo=%+v triage=%+v", firstNow, firstTriage)
			}
			if secondNow.DoneAt != nil || secondNow.Supervision.state(secondNow) != reviewParked || askOf(s, second.ID) != nil {
				t.Fatalf("continuation is no longer parked without a decision: %+v, ask=%+v", secondNow, askOf(s, second.ID))
			}
			secondTriage := triageTodo(listedTodo{Todo: secondNow, Ask: reviewTestAsk(s, second.ID)}, noSessions, time.Now(), time.Time{}, time.UTC, false)
			failSupervisionIf(t, secondTriage.Section == triageWaiting || secondTriage.Rule == ruleOwnerDecides, "parked continuation asks for action: %+v", secondTriage)
			staleAgent := proto.Session{MachineID: "box", SessionID: secondNow.Agents[0].SessionID, State: proto.StateWorking,
				Status: proto.StatusWorking, UpdatedAt: time.Now().Add(-6 * time.Hour)}
			signals := watchSignals(secondNow, []proto.Session{staleAgent}, time.Now().Add(24*time.Hour))
			failSupervisionIf(t, len(signals) != 1 || signals[0].Kind != sigParkContactDue, "parked continuation should raise only supervisor contact follow-up: %+v", signals)
		})
	}
}

// A late receipt is not a new turn, and the late Agent's own turn is no word that the task wants more either: an
// accepted failed start with a still-linked Agent stays closed until its conversation sends that Agent more (#7539);
// the turn that starts then reopens it, and its completed end waits for review again. A cancelled failed start never
// reopens this way.
func TestReviewedFailedStartAndLateAgentWork(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		s, f, todo := newSupervisedService(t)
		requireSupervisionOK(t, s.failTodo(context.Background(), todo.ID, "synthetic start failure"))
		if _, err := reviewErr(s, todo.ID, map[string]any{"verdict": reviewAccepted, "note": "accept the recorded outcome",
			"checks": completeReviewChecks(todoNow(s, todo.ID))}); err != nil {
			t.Fatal(err)
		}
		got := todoNow(s, todo.ID)
		failSupervisionIf(t, got.StartError != "" || got.DoneBy != db.DoneByReview || got.DoneAt == nil, "accepted failed start = %+v", got)
		agentTurn(s, f, proto.StatusDone, "a receipt from the old turn", 0)
		if got = todoNow(s, todo.ID); got.DoneAt == nil || got.ReopenedAt != nil {
			t.Fatalf("an old receipt reopened the task: %+v", got)
		}

		agentTurn(s, f, proto.StatusWorking, "", 0)
		if got = todoNow(s, todo.ID); got.DoneAt == nil || got.ReopenedAt != nil || got.DoneBy != db.DoneByReview {
			t.Fatalf("the late Agent's own turn reopened the accepted task: %+v", got)
		}
		agentTurn(s, f, proto.StatusDone, "the late turn is over", 0)
		if _, err := s.routeToTask(context.Background(), "conv1", todo.ID, "carry on with the task"); err != nil {
			t.Fatalf("the owner's message on its card: %v", err)
		}
		agentTurn(s, f, proto.StatusWorking, "", 0)
		got = todoNow(s, todo.ID)
		failSupervisionIf(t, got.DoneAt != nil || got.ReopenedAt == nil || got.StartError != "" || got.DoneBy != "", "a turn its conversation sent did not reopen the accepted task: %+v", got)
		f.judge = `{"verdict":"done","reason":"the new work is complete"}`
		agentTurn(s, f, proto.StatusDone, "the new turn is complete", 0)
		waitFor(t, "review of the new turn", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
		got = todoNow(s, todo.ID)
		failSupervisionIf(t, got.DoneAt != nil || got.Supervision.State != reviewPending, "the new turn did not wait for review: %+v", got)
		if _, err := reviewErr(s, todo.ID, map[string]any{"verdict": reviewAccepted, "note": "accept the new turn",
			"checks": completeReviewChecks(todoNow(s, todo.ID))}); err != nil {
			t.Fatal(err)
		}
		if got = todoNow(s, todo.ID); got.DoneAt == nil || got.DoneBy != db.DoneByReview || got.StartError != "" {
			t.Fatalf("the second acceptance did not close the task: %+v", got)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		s, f, todo := newSupervisedService(t)
		requireSupervisionOK(t, s.failTodo(context.Background(), todo.ID, "synthetic start failure"))
		if _, err := reviewErr(s, todo.ID, map[string]any{"verdict": reviewCancelled, "note": "no more work"}); err != nil {
			t.Fatal(err)
		}
		got := todoNow(s, todo.ID)
		failSupervisionIf(t, got.StartError != "" || got.DoneBy != db.DoneByCancelled || got.DoneAt == nil, "cancelled failed start = %+v", got)
		agentTurn(s, f, proto.StatusWorking, "", 0)
		if got = todoNow(s, todo.ID); got.DoneAt == nil || got.DoneBy != db.DoneByCancelled || got.ReopenedAt != nil {
			t.Fatalf("a late turn reopened the cancelled task: %+v", got)
		}
	})
}

// Genuine pending review and needs-user states remain actionable; clearing a reviewed failed start must not hide them.
func TestPendingReviewAndNeedsUserRemainActionable(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	waitsForReview(t, s, f, todo.ID, "the requested work is ready for review")
	got := todoNow(s, todo.ID)
	failSupervisionIf(t, got.DoneAt != nil || got.Supervision.State != reviewPending, "pending-review fixture = %+v", got)
	tr := triageTodo(listedTodo{Todo: got, Ask: reviewTestAsk(s, todo.ID)}, noSessions, time.Now(), time.Time{}, time.UTC, false)
	failSupervisionIf(t, tr.Section != triageJustDone || tr.Rule != ruleFinishedUnseen, "pending review is no longer visible: %+v", tr)
	if _, err := reviewErr(s, todo.ID, rolloutDecision()); err != nil {
		t.Fatal(err)
	}
	got = todoNow(s, todo.ID)
	if got.DoneAt != nil || got.Supervision.State != reviewNeedsUser || askOf(s, todo.ID) == nil {
		t.Fatalf("needs-user fixture = %+v, ask=%+v", got, askOf(s, todo.ID))
	}
	tr = triageTodo(listedTodo{Todo: got, Ask: reviewTestAsk(s, todo.ID)}, noSessions, time.Now(), time.Time{}, time.UTC, false)
	failSupervisionIf(t, tr.Section != triageWaiting || tr.Rule != ruleOwnerDecides, "needs user is no longer actionable: %+v", tr)
}

func TestLeaderCancelsAFailedWorkerStart(t *testing.T) {
	s, f := newQuietService(t)
	startTaskLeader(t, s, f)
	f.setFailStart(errors.New("synthetic worker start failure"))
	res := s.mcpCall(context.Background(), "box", "s1", "task_plan", workerArgs(nil), false)
	failSupervisionIf(t, res.IsError, "plan the failed worker: %+v", res)
	gotMessage(t, f, "its agent did not start")
	workers := todosOpenedBy(s, "box/s1")
	failSupervisionIf(t, len(workers) != 1 || workers[0].StartError == "" || workers[0].DoneAt == nil, "failed worker fixture = %+v", workers)
	worker := workers[0]
	raw, _ := json.Marshal(map[string]any{"todo_id": worker.ID, "verdict": reviewCancelled, "note": "stop the failed worker"})
	res = s.mcpCall(context.Background(), "box", "s1", "task_review", raw, false)
	failSupervisionIf(t, res.IsError, "leader cancellation: %+v", res)
	got := todoNow(s, worker.ID)
	failSupervisionIf(t, got.StartError != "" || got.DoneBy != db.DoneByCancelled || got.DoneAt == nil, "leader-cancelled worker = %+v", got)
	tr := triageTodo(listedTodo{Todo: got}, noSessions, time.Now(), time.Time{}, time.UTC, false)
	failSupervisionIf(t, tr.Section == triageWaiting || tr.Rule == ruleFailedStart, "leader-cancelled worker still asks for action: %+v", tr)
}

func TestFailedStartPlanErrorClearedOnEditCloseAndAgentStart(t *testing.T) {
	t.Run("editTodo close republishes cleared plan", func(t *testing.T) {
		s, f, todo := newSupervisedService(t)
		requireSupervisionOK(t, s.failTodo(context.Background(), todo.ID, "task_workspace_worktree_in_use"))
		p, i, err := s.currentPlanAssignment(t.Context(), todoNow(s, todo.ID))
		requireSupervisionOK(t, err)
		if err := s.patchPlanTask(t.Context(), p.ID, i, func(pt *PlanTask) {
			pt.Error = "task_workspace_worktree_in_use"
			pt.ErrorCode = "worktree_in_use"
		}); err != nil {
			t.Fatal(err)
		}
		planEvents := strings.Count(f.eventTypes(), "task_plan")
		done := true
		if _, err := s.editTodo(t.Context(), todo.ID, db.TodoEdit{Done: &done}); err != nil {
			t.Fatal(err)
		}
		loaded, err := s.loadPlan(t.Context(), p.ID)
		requireSupervisionOK(t, err)
		if wire := s.planWithSpace(t.Context(), loaded).Tasks[i]; wire.Error != "" || wire.ErrorCode != "" || wire.WorkspaceError != nil {
			t.Fatalf("closed task still projects stale start error: %+v", wire)
		}
		failSupervisionIf(t, strings.Count(f.eventTypes(), "task_plan") <= planEvents, "editTodo close did not publish refreshed task_plan to clients")
		failSupervisionIf(t, loaded.Tasks[i].Error == "", "plan projection erased stored historical error")
	})

	t.Run("open task with started agent projects no stale error", func(t *testing.T) {
		s, _, todo := newSupervisedService(t)
		p, i, err := s.currentPlanAssignment(t.Context(), todo)
		requireSupervisionOK(t, err)
		if err := s.patchPlanTask(t.Context(), p.ID, i, func(pt *PlanTask) {
			pt.Error = "task_workspace_operation_unknown"
			pt.ErrorCode = "operation_unknown"
		}); err != nil {
			t.Fatal(err)
		}
		loaded, err := s.loadPlan(t.Context(), p.ID)
		requireSupervisionOK(t, err)
		if wire := s.planWithSpace(t.Context(), loaded).Tasks[i]; wire.Error != "" || wire.ErrorCode != "" || wire.WorkspaceError != nil {
			t.Fatalf("open task with started agent still projects stale error: %+v", wire)
		}
		failSupervisionIf(t, loaded.Tasks[i].Error == "", "plan projection erased stored historical error")
	})
}
