//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
)

// This integration case runs only with the repository's real PostgreSQL test database. It proves the SQL epoch update,
// receipt persistence, and the service-level wake invalidation together; an unavailable database is never a pass.
func TestPRLifecycleDemotionReopensSatisfiedDependentPostgres(t *testing.T) {
	ctx := t.Context()
	st := repositorystore.New(todoTestDB(t))
	s, _ := newTodoReadyService(t, st)
	setTodosV2Enabled(t, s, true)
	root := createRequestAndPiece(t, s, "conv1", "request", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "open prerequisite", "", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "idle dependent", "", root.ID, []string{pre.ID})
	const delivery = "https://github.com/example/app/pull/641"
	set, _, err := st.ImportTodoRepositoryLinkDetails(ctx, pre.ID, []repository.LinkInput{{URL: delivery, Role: repository.LinkRoleDelivery}}, "explicit")
	if err != nil || len(set.Repositories) != 1 {
		t.Fatalf("seed delivery binding = %+v, %v", set, err)
	}
	mergedAt := time.Now().UTC()
	s.setTaskStage(ctx, pre.ID, "merge", delivery)
	s.reports.mu.Lock()
	stage := s.reports.stages[pre.ID]
	stage.PRStatus = &TodoPRStatus{URL: delivery, State: "merged", CheckedAt: mergedAt}
	s.reports.stages[pre.ID] = stage
	s.reports.mu.Unlock()
	s.todos.mu.Lock()
	s.todos.todos[pre.ID].PRStatus = stage.PRStatus
	s.todos.mu.Unlock()
	summary, err := s.ReconcileTodoBlockers(ctx, pre.ID)
	if err != nil || len(summary.ResolvedIDs) != 1 {
		t.Fatalf("delivery merge did not satisfy the dependent: %+v, %v", summary, err)
	}
	s.todoReadyTold(ctx, []superviseSignal{{Todo: dep.ID, Kind: sigTodoReady, Key: todoReadyKey(dep), To: "conv1"}})
	rows, err := st.ListTodoBlockersByTodo(ctx, dep.ID)
	if err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateSatisfied || rows[0].EdgeEpoch != 1 {
		t.Fatalf("seed satisfied blocker = %+v, %v", rows, err)
	}
	if _, err := s.setTodoRepositoryLinks(ctx, pre.ID, set.Repositories[0].RepoID, repository.LinksInput{
		ExpectedRevision: &set.Revision,
		Links:            []repository.LinkInput{{URL: delivery, Role: repository.LinkRoleReference}},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err = st.ListTodoBlockersByTodo(ctx, dep.ID)
	if err != nil || len(rows) != 1 || rows[0].State != db.TodoBlockerStateActive || rows[0].EdgeEpoch != 2 || rows[0].ResolvedAt != nil || rows[0].ObservedAt != nil || rows[0].WakePending {
		t.Fatalf("reopened blocker = %+v, %v; want active epoch 2", rows, err)
	}
	if recorded, err := s.todoReadyWakeRecorded(ctx, dep.ID, todoReadyKey(dep)); err != nil || recorded {
		t.Fatalf("old wake marker survived SQL reopen: %v, %v", recorded, err)
	}
	if prereqs, ready, err := s.checkTodoAfterReady(ctx, dep); err != nil || ready {
		t.Fatalf("demoted prerequisite released dependent: %+v, %v, %v", prereqs, ready, err)
	}
	if got := todoNow(s, pre.ID); got.DoneAt != nil || got.PRURL != "" || len(got.PRs) != 0 || got.PRStatus != nil || len(got.OtherPRs) != 0 {
		t.Fatalf("demotion changed prerequisite lifecycle or left in-memory stage PRs: %+v", got)
	}
	var persisted map[string]todoStage
	ok, err := st.Setting(ctx, reportStagesKey, &persisted)
	if err != nil || !ok {
		t.Fatalf("read persisted stage ledger: ok=%v, %v", ok, err)
	}
	if stage := persisted[pre.ID]; stage.PR != "" || len(stage.PRs) != 0 || stage.PRStatus != nil || len(stage.EarlierPRStatus) != 0 {
		t.Fatalf("demotion left persisted stage PRs: %+v", stage)
	}
}
