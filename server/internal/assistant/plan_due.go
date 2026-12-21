package assistant

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/stallpolicy"
	"github.com/nwverse/persona/server/internal/db"
)

// Every supervised task has a deadline. task_plan's due sets it (todo_create's forms); left out, a task on a to-do
// that already has one keeps it, and any other gets one from its estimate when it starts: twice the estimate, within
// [autoDueMin, autoDueMax], counted from the start. Past the deadline and still open, the stuck watch treats the task
// as stuck (overdueStuckOf): it wakes the task's supervisor and, when nobody acts within stuckEscalateAfter, the main
// conversation (stuck_watch.go). A supervisor that moves the deadline (todo_update's due) restarts the clock. A derived
// deadline nobody moved holds back while the task's Agents still visibly move (taskprojection.MovingWithin).

const (
	dueExplicit = "explicit" // task_plan's due
	dueKept     = "kept"     // the reused to-do's own
	dueAuto     = "auto"     // from the estimate
)

var (
	autoDueMin = stallpolicy.AutoDueMin
	autoDueMax = stallpolicy.AutoDueMax
)

// todoDueString is t's deadline as PlanTask.Due keeps it ("" without one).
func todoDueString(t Todo) string {
	if t.DueAt != nil {
		return t.DueAt.UTC().Format(time.RFC3339)
	}
	return t.DueDate
}

// applyPlanTaskDue gives supervised task t's to-do its deadline when it starts at now: an explicit due wins, a to-do
// that has one keeps it, any other gets one from t's estimate. t.Due and t.DueSource say what it became.
func (s *Service) applyPlanTaskDue(ctx context.Context, todo Todo, t *PlanTask, now time.Time) Todo {
	loc := s.location(ctx)
	var e db.TodoEdit
	switch {
	case t.DueSource == dueExplicit && t.Due != "":
		if err := setToolDue(&e, t.Due, now, loc); err != nil {
			s.logf("task %s: due: %v", todo.ID, err)
			return todo
		}
	case todoDueString(todo) != "":
		// Preserve the takeover-carried provenance; an auto deadline stays resettable.
		t.Due, t.DueSource = todoDueString(todo), stallpolicy.CarryDueSource(t.DueSource)
		return todo
	default:
		if t.DueSource == dueExplicit { // owner clear carried as explicit/empty: stay cleared, do not re-derive auto
			t.Due = ""
			return todo
		}
		at := now.Add(stallpolicy.AutoDueSpan(t.ExpectMinutes)).UTC().Truncate(time.Minute)
		t.Due, t.DueSource = at.Format(time.RFC3339), dueAuto
		e.SetDue, e.DueAt = true, &at
		e.AutoDue = true
	}
	updated, err := s.editTodo(ctx, todo.ID, e)
	if err != nil {
		s.logf("task %s: due: %v", todo.ID, err)
		return todo
	}
	return updated
}

// taskPlanDueNotes tells task_plan's caller each task's deadline: the one its to-do got, or for a task still waiting
// for its start the one it will get. The wording lives in stallpolicy; this maps the root tasks.
func taskPlanDueNotes(tasks []PlanTask, loc *time.Location) string {
	notes := make([]stallpolicy.DueNote, 0, len(tasks))
	for _, t := range tasks {
		notes = append(notes, stallpolicy.NewDueNote(t.ExpectMinutes, t.DueSource, t.Due, t.TodoID, t.Error))
	}
	return stallpolicy.PlanDueNotes(notes, loc, defaultTaskEstimateMinutes)
}
