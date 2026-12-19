//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func goalParkedTodo(t *testing.T, s *Service, id string) Todo {
	t.Helper()
	at := time.Now().UTC().Add(-time.Minute)
	if _, _, err := s.updateSupervision(t.Context(), id, func(v *Supervision) bool {
		v.State = reviewParked
		v.Reviews = append(v.Reviews, TaskReview{At: at, Until: at.Add(time.Hour), Verdict: reviewParked, Parks: 1})
		return true
	}); err != nil {
		t.Fatal(err)
	}
	return todoNow(s, id)
}

func TestCodexGoalTurnDoesNotWakeParkedTask(t *testing.T) {
	s, _, todo := newSupervisedService(t)
	todo = goalParkedTodo(t, s, todo.ID)
	s.taskWorking(t.Context(), "box", todo.Agents[0].SessionID, startRow{GoalTurn: true})
	current := todoNow(s, todo.ID)
	if current.Supervision.parking() == nil {
		t.Fatal("a Codex goal continuation cleared the supervisor's park")
	}
}

func TestCodexGoalTurnDoesNotClearStructuredWait(t *testing.T) {
	s, _, todo := newSupervisedService(t)
	_, err := s.updateTaskRuntime(t.Context(), todo.ID, func(_ Todo, st *todoStage) (bool, error) {
		st.Phase = assistantwire.TaskPhaseWaiting
		st.WaitState = &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Ref: "https://example.invalid/check"}}
		st.RuntimeAt = time.Now().UTC()
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.taskWorking(t.Context(), "box", todo.Agents[0].SessionID, startRow{GoalTurn: true})
	current := todoNow(s, todo.ID)
	if current.Phase != assistantwire.TaskPhaseWaiting || current.WaitState == nil {
		t.Fatalf("a Codex goal continuation cleared the structured wait: phase=%s wait=%+v", current.Phase, current.WaitState)
	}
}

func TestOrdinaryTurnStillWakesParkedTask(t *testing.T) {
	s, _, todo := newSupervisedService(t)
	todo = goalParkedTodo(t, s, todo.ID)
	s.taskWorking(t.Context(), "box", todo.Agents[0].SessionID, startRow{})
	if current := todoNow(s, todo.ID); current.Supervision.parking() != nil {
		t.Fatal("an ordinary Agent turn did not end the park")
	}
}
