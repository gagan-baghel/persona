//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// closeDecisionStore records owner decisions in memory. Its embedded nil todoStore
// makes any unrelated database call fail loudly instead of silently changing the test's meaning.
type closeDecisionStore struct {
	Store
	todoStore
	mu        sync.Mutex
	decisions []db.TodoDecisionRow
}

func (st *closeDecisionStore) InsertTodoDecision(_ context.Context, row db.TodoDecisionRow) (bool, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.decisions = append(st.decisions, row)
	return true, nil
}

func (st *closeDecisionStore) AppendFeed(context.Context, db.FeedRow) error { return nil }

func (st *closeDecisionStore) ListTodoDecisions(_ context.Context, todoID string, _ bool) ([]db.TodoDecisionRow, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	var rows []db.TodoDecisionRow
	for _, row := range st.decisions {
		if row.TodoID == todoID {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func chooseManualCloseDecision(t *testing.T, s *Service, todoID, askedAt, label string) {
	t.Helper()
	base := s.store()
	store := &closeDecisionStore{Store: base}
	result, err := func() (acceptResult, error) {
		s.setStore(func() Store { return store })
		defer s.setStore(func() Store { return base })
		return s.chooseOption(t.Context(), todoID, askedAt, label)
	}()
	if err != nil || !result.taken {
		t.Fatalf("owner decision was not taken: %+v, %v", result, err)
	}
	rows, err := store.ListTodoDecisions(t.Context(), todoID, true)
	if err != nil || len(rows) != 1 || rows[0].Source != db.DecisionManual || rows[0].Choice != label {
		t.Fatalf("owner choice was not persisted as a manual decision: %+v, %v", rows, err)
	}
}

func TestTaskCloseGuidanceUnknownFailsClosed(t *testing.T) {
	ft, todo, row := closeTestTodo(t)
	row.Loop = closeTestLoop(t, time.Now(), "cron")
	ft.d.setSessions("mac", []proto.Session{row})
	work := ft.s.taskCloseWorkSnapshot(todo, time.Now())
	if work == nil {
		t.Fatal("active work was not detected")
	}
	err := ft.s.taskCloseToolError(t.Context(), &taskCloseHoldError{todo: todo.ID, work: work}, taskCloseGuidance{variant: 255})
	if err == nil || !strings.Contains(err.Error(), "needs_user") || strings.Contains(err.Error(), "user_check") {
		t.Fatalf("unknown guidance did not use the conservative complete path: %v", err)
	}
}

func TestTaskCloseNeedsUserRecovery(t *testing.T) {
	for _, answered := range []bool{false, true} {
		t.Run(fmt.Sprintf("manual_decision=%t", answered), func(t *testing.T) {
			ft, todo, row := closeTestTodo(t)
			s := ft.s
			row.Loop = closeTestLoop(t, time.Now(), "cron")
			ft.d.setSessions("mac", []proto.Session{row})
			const closeLabel = "Close the task"
			_, err := runJSON(t, s, "conv1", "task_review", map[string]any{"prior_decision": "none in fixture", "new_context": "new fixture context",
				"todo_id": todo.ID, "verdict": reviewNeedsUser,
				"why_owner": "acceptance", "reason": "Should the task close despite its active follow-up?",
				"recommend": "Keep the task open", "cost_of_waiting": "The task remains supervised",
				"options": []map[string]string{
					{"label": "Keep the task open", "leads_to": "The Agent keeps monitoring"},
					{"label": closeLabel, "leads_to": "The supervisor reviews closure"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			a := askOf(s, todo.ID)
			if a == nil {
				t.Fatal("needs_user did not create an owner decision")
			}
			if answered {
				chooseManualCloseDecision(t, s, todo.ID, a.AskedAt.UTC().Format(timeKeyLayout), closeLabel)
			}

			_, err = runJSON(t, s, "conv1", "task_review", map[string]any{
				"todo_id": todo.ID, "verdict": reviewAccepted, "checks": completeReviewChecks(todoNow(s, todo.ID)),
			})
			if err == nil || !strings.Contains(err.Error(), "loop (cron)") || !strings.Contains(err.Error(), "user_check") {
				t.Fatalf("bare accepted after needs_user did not retain the guard and name the legal recovery: %v", err)
			}
			if got := todoNow(s, todo.ID); got.DoneAt != nil {
				t.Fatal("a needs_user answer authorized bare accepted")
			}

			_, err = runJSON(t, s, "conv1", "task_review", map[string]any{
				"todo_id": todo.ID, "verdict": reviewAccepted, "user_check": true,
				"note": "Ready for the owner", "checks": completeReviewChecks(todoNow(s, todo.ID)),
			})
			if err != nil {
				t.Fatal(err)
			}
			a = askOf(s, todo.ID)
			if a == nil {
				t.Fatal("personal verification has no Pass round")
			}
			path := "/api/v1/todos/" + todo.ID + "/accept"
			payload := fmt.Sprintf(`{"asked_at":%q}`, a.AskedAt.UTC().Format(timeKeyLayout))
			ownerClosesActiveTask(t, s, todo, http.MethodPost, path, payload, row.Title, "loop")
		})
	}
}
