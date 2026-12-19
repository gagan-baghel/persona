package assistant

import (
	"context"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/task/gates"
	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
)

type todoReadiness struct {
	prerequisites   []prompts.SupervisePrerequisite
	prerequisiteIDs []string // all current todo_done targets, including unsatisfied and non-legacy edges
	after           []string
	active          []db.TodoBlockerRow
	blockerRound    string
}

type todoStartBlocked struct {
	refs  []string
	after bool
	err   error
}

func (*todoStartBlocked) Error() string { return "task prerequisites are not ready" }

func (s *Service) checkTodoStartReadiness(ctx context.Context, task PlanTask) error {
	todo, _ := s.todoNow(task.TodoID)
	readiness, err := s.taskTodoReadiness(ctx, todo, task)
	if err != nil || !readiness.ready() {
		return &todoStartBlocked{refs: readiness.refs(), after: len(readiness.after) > 0, err: err}
	}
	return nil
}

func (s *Service) todoDispatchGate(_ context.Context, task PlanTask) db.TodoDispatchGate {
	return db.TodoDispatchGate{EnforceAfter: true, RequestRoot: task.RequestGate}
}

func (s *Service) checkTodoDispatch(ctx context.Context, task PlanTask) error {
	if err := s.checkTodoStartReadiness(ctx, task); err != nil {
		return err
	}
	store, ok := s.store().(interface {
		TodoDispatchBlockers(context.Context, string, db.TodoDispatchGate) ([]db.TodoBlockerRow, error)
	})
	if !ok || task.TodoID == "" {
		return nil
	}
	blockers, err := store.TodoDispatchBlockers(ctx, task.TodoID, s.todoDispatchGate(ctx, task))
	if err != nil || len(blockers) > 0 {
		after := slices.ContainsFunc(blockers, func(row db.TodoBlockerRow) bool { return row.Kind == topology.TodoDone })
		return &todoStartBlocked{refs: todoReadiness{active: blockers}.refs(), after: after, err: err}
	}
	return nil
}

func (s *Service) readinessPlan(ctx context.Context, todo Todo) (PlanTask, error) {
	if todo.PlanID == "" {
		if store, ok := s.store().(interface {
			TaskPlansQueuedForTodo(context.Context, string) ([]db.TaskPlanRow, error)
		}); ok {
			rows, err := store.TaskPlansQueuedForTodo(ctx, todo.ID)
			if err != nil {
				return PlanTask{}, err
			}
			if len(rows) == 1 {
				for _, task := range planFromRow(rows[0]).Tasks {
					if task.TodoID == todo.ID && task.Queue != nil {
						return task, nil
					}
				}
			}
			return PlanTask{}, nil
		}
		waiting, err := s.queuedTodoTasks(ctx)
		if task := waiting[todo.ID]; task != nil {
			return *task, nil
		}
		return PlanTask{}, err
	}
	plan, index, err := s.currentPlanAssignment(ctx, todo)
	if errors.Is(err, errTaskNotInPlan) {
		return PlanTask{}, nil
	}
	if err != nil {
		return PlanTask{}, err
	}
	if plan.State != planStarted {
		return PlanTask{}, nil
	}
	return plan.Tasks[index], nil
}

func (r todoReadiness) ready() bool {
	return len(r.after) == 0 && len(r.active) == 0
}

func (r todoReadiness) refs() []string {
	refs := slices.Clone(r.after)
	for _, row := range r.active {
		refs = append(refs, row.TargetRef)
	}
	return cleanIDs(refs)
}

func (s *Service) taskTodoReadiness(ctx context.Context, todo Todo, task PlanTask) (todoReadiness, error) {
	return s.readTodoReadiness(ctx, todo, task, true)
}

func (s *Service) readTodoReadiness(ctx context.Context, todo Todo, task PlanTask, dispatch bool) (todoReadiness, error) {
	st := s.todoBlockerDB()
	if st == nil {
		// Storeless to-dos have no persisted graph.
		result, err := s.evaluateTodoAfter(ctx, todo, task)
		result.prerequisiteIDs = cleanIDs(slices.Concat(todo.After, task.After))
		return result, err
	}
	rows, err := st.ListTodoBlockersByTodo(ctx, firstNonEmpty(todo.ID, task.TodoID))
	if err != nil {
		return todoReadiness{}, err
	}
	if dispatch {
		// A task approved just after its prerequisite completed can dispatch before the next sweep.
		for i, row := range rows {
			if row.State != db.TodoBlockerStateActive || row.Kind != topology.TodoDone {
				continue
			}
			at, basis, err := s.blockerObservation(ctx, row, nil)
			if err != nil {
				return todoReadiness{}, err
			}
			if at.IsZero() {
				continue
			}
			settled, err := s.observeBlocker(ctx, row, at, basis)
			if err != nil {
				return todoReadiness{}, err
			}
			if settled != nil {
				rows[i] = *settled
			}
		}
	}
	return s.evaluateTodoReadiness(ctx, todo, task, rows)
}

// evaluateTodoReadiness projects the persisted graph. The legacy request option
// also requires the original request to exist and its own review policy to hold.
func (s *Service) evaluateTodoReadiness(ctx context.Context, todo Todo, task PlanTask, rows []db.TodoBlockerRow) (todoReadiness, error) {
	var result todoReadiness
	if task.RequestGate != "" {
		result.after = s.requestBlockersForRows(ctx, task, rows)
	}
	requireAccepted := task.RequestGate != "" || todo.RequireAcceptedAfter
	if task.RequestGate == "" && todo.PartOf != "" && s.hasRequestGate(todo.PartOf) {
		requireAccepted = true
	}
	var last db.TodoBlockerRow
	for _, row := range rows {
		if (!row.LegacyAfter || row.EdgeEpoch > 1) && gates.LaterResolution(row, last) {
			last = row
		}
		if row.Kind == topology.TodoDone && (row.State == db.TodoBlockerStateActive || row.State == db.TodoBlockerStateSatisfied) {
			result.prerequisiteIDs = append(result.prerequisiteIDs, row.TargetRef)
		}
		switch row.State {
		case db.TodoBlockerStateActive:
			result.active = append(result.active, row)
			if row.Kind == topology.TodoDone {
				result.after = append(result.after, row.TargetRef)
			}
		case db.TodoBlockerStateSatisfied:
			if row.Kind != topology.TodoDone {
				continue
			}
			dep, available := s.todoBlockerPrerequisite(row.TargetRef)
			if !available {
				result.after = append(result.after, row.TargetRef)
				continue
			}
			if row.LegacyAfter {
				p, satisfied, err := s.prerequisiteSatisfied(ctx, dep, requireAccepted, true)
				if err != nil {
					return todoReadiness{}, err
				}
				if !satisfied {
					result.after = append(result.after, row.TargetRef)
					continue
				}
				result.prerequisites = append(result.prerequisites, p)
			}
		}
	}
	result.prerequisiteIDs = cleanIDs(result.prerequisiteIDs)
	result.after = cleanIDs(result.after)
	result.blockerRound = topology.ResolutionKey(last)
	return result, nil
}

func (s *Service) evaluateTodoAfter(ctx context.Context, todo Todo, task PlanTask) (todoReadiness, error) {
	todo.After = cleanIDs(slices.Concat(todo.After, task.After))
	if len(todo.After) == 0 && task.RequestGate == "" {
		return todoReadiness{}, nil
	}
	if task.RequestGate == "" && todo.PartOf != "" && s.hasRequestGate(todo.PartOf) {
		task.RequestGate = todo.PartOf
	}
	if s.todoAfterCycleReachable(todo) {
		return todoReadiness{after: todo.After}, nil
	}
	var result todoReadiness
	if task.RequestGate != "" {
		task.TodoID = todo.ID
		task.After = todo.After
		result.after = s.requestBlockers(ctx, task)
		if len(result.after) > 0 {
			return result, nil
		}
	}
	requireAccepted := task.RequestGate != "" || todo.RequireAcceptedAfter
	for _, id := range todo.After {
		if dep, ok := s.todoNow(id); ok {
			p, satisfied, err := s.prerequisiteSatisfied(ctx, dep, requireAccepted, true)
			if err != nil {
				return todoReadiness{}, err
			}
			if satisfied {
				result.prerequisites = append(result.prerequisites, p)
				continue
			}
		}
		result.after = append(result.after, id)
	}
	return result, nil
}

// The proposed or approved edges override the saved candidate's edges. Reject cycles anywhere reachable from it.
func (s *Service) todoAfterCycleReachable(todo Todo) bool {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()

	visiting := map[string]bool{todo.ID: true}
	visited := make(map[string]bool)
	var walk func(string) bool
	walk = func(id string) bool {
		if visiting[id] {
			return true
		}
		node := s.todos.todos[id]
		if visited[id] || node == nil {
			return false
		}
		visiting[id] = true
		if slices.ContainsFunc(node.After, walk) {
			return true
		}
		delete(visiting, id)
		visited[id] = true
		return false
	}
	return slices.ContainsFunc(todo.After, walk)
}
