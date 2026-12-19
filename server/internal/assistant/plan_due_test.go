//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// An open supervised task past its deadline wakes its supervisor at once (before the hour the other stuck causes
// wait), then the main conversation when nobody acted within stuckEscalateAfter. A deadline moved into the future
// ends the stretch; passing that one starts a new one.
func TestStuckWatchWakesForAnOverdueTaskThenEscalates(t *testing.T) {
	s, _ := newQuietService(t)
	ctx := context.Background()
	todo, err := s.createTodo(ctx, "sample overdue task", "do the sample work", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.superviseTodo(ctx, todo.ID, "conv1", []string{"the sample is done"}, 0); err != nil {
		t.Fatal(err)
	}
	assignSupervisor(t, s, todo.ID, "conv_lead")
	start := time.Now()
	setTodoDue(t, s, todo.ID, start.Add(10*time.Minute))
	if got := s.stuckWatch(ctx, start.Add(5*time.Minute), nil); len(got) != 0 {
		t.Fatalf("woke before its deadline: %+v", got)
	}
	woke := s.stuckWatch(ctx, start.Add(20*time.Minute), nil)
	if len(woke) != 1 || woke[0].Kind != sigStuck || !strings.HasPrefix(woke[0].Key, stuckOverdue+"@") ||
		!strings.Contains(woke[0].Detail, "past its due time") {
		t.Fatalf("wake = %+v", woke)
	}
	if to := s.digestTo(ctx, s.settings(ctx), woke[0]); to != "conv_lead" {
		t.Fatalf("the wake goes to %q, want its supervisor", to)
	}
	if again := s.stuckWatch(ctx, start.Add(25*time.Minute), nil); len(again) != 0 {
		t.Fatalf("the same stretch was told twice: %+v", again)
	}
	up := s.stuckWatch(ctx, start.Add(20*time.Minute+stuckEscalateAfter+time.Minute), nil)
	if len(up) != 1 || up[0].Kind != sigStuckEscalated || up[0].To != "conv1" {
		t.Fatalf("escalation = %+v", up)
	}
	if again := s.stuckWatch(ctx, start.Add(54*time.Minute), nil); len(again) != 0 {
		t.Fatalf("escalated twice: %+v", again)
	}

	// Its supervisor moves the deadline: nothing more until that one passes.
	setTodoDue(t, s, todo.ID, start.Add(3*time.Hour))
	if got := s.stuckWatch(ctx, start.Add(55*time.Minute), nil); len(got) != 0 {
		t.Fatalf("woke after the deadline was moved: %+v", got)
	}
	if s.stuckSignalHolds(ctx, woke[0]) {
		t.Fatal("the old stretch's wake still holds after the deadline moved")
	}
	// Its supervisor follows the task up before the new deadline, which keeps the hour-long causes quiet, so the
	// new deadline is what is told.
	if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool {
		at := start.Add(2*time.Hour + 30*time.Minute)
		v.FollowedUpAt = &at
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.stuckWatch(ctx, start.Add(2*time.Hour+50*time.Minute), nil); len(got) != 0 {
		t.Fatalf("woke before the moved deadline: %+v", got)
	}
	second := s.stuckWatch(ctx, start.Add(3*time.Hour+5*time.Minute), nil)
	if len(second) != 1 || second[0].Kind != sigStuck || second[0].Key == woke[0].Key {
		t.Fatalf("second wake = %+v (first key %s)", second, woke[0].Key)
	}
}

// Parked, with the owner, at the owner's check and closed tasks past their deadline wake nobody.
func TestStuckWatchLeavesExemptOverdueTasksAlone(t *testing.T) {
	s, _ := newQuietService(t)
	ctx := context.Background()
	start := time.Now()
	for _, tc := range []struct {
		name string
		edit func(*Supervision)
	}{
		{"parked", func(v *Supervision) {
			v.State = reviewParked
			v.Reviews = append(v.Reviews, TaskReview{At: start, Verdict: reviewParked, Until: start.Add(5 * time.Hour), WaitingOn: parkSomeoneElse, Parks: 1})
		}},
		{"needs_user", func(v *Supervision) { v.State = reviewNeedsUser }},
		{"user_check", func(v *Supervision) { v.State = reviewUserCheck }},
		{"closed", nil},
	} {
		todo, err := s.createTodo(ctx, "sample "+tc.name, "do the sample work", "conv1", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.superviseTodo(ctx, todo.ID, "conv1", []string{"the sample is done"}, 0); err != nil {
			t.Fatal(err)
		}
		setTodoDue(t, s, todo.ID, start.Add(5*time.Minute))
		if tc.edit != nil {
			if _, _, err := s.updateSupervision(ctx, todo.ID, func(v *Supervision) bool { tc.edit(v); return true }); err != nil {
				t.Fatal(err)
			}
		} else {
			done := start
			s.todos.mu.Lock()
			s.todos.todos[todo.ID].DoneAt = &done
			s.todos.mu.Unlock()
		}
	}
	if got := s.stuckWatch(ctx, start.Add(30*time.Minute), nil); len(got) != 0 {
		t.Fatalf("an exempt overdue task woke someone: %+v", got)
	}
}

// planOne plans one task from conv1 with the given overrides and returns the receipt and the to-do it started on.
func planOne(t *testing.T, s *Service, over map[string]any) (string, Todo) {
	t.Helper()
	known := map[string]bool{}
	for _, todo := range s.todosOf(context.Background(), "conv1") {
		known[todo.ID] = true
	}
	raw, err := json.Marshal(briefTask(over))
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.toolTaskPlan(context.Background(), "conv1", raw)
	if err != nil {
		t.Fatal(err)
	}
	var found Todo
	waitFor(t, "the task's to-do", func() bool {
		for _, todo := range s.todosOf(context.Background(), "conv1") {
			if !known[todo.ID] || over["todo_id"] == todo.ID {
				if todo.Supervision != nil {
					found = todo
					return true
				}
			}
		}
		return false
	})
	return out, found
}

func TestTaskPlanGivesEverySupervisedTaskADeadline(t *testing.T) {
	s, _ := newQuietService(t)
	ctx := context.Background()

	// No due: twice the 30-minute estimate is under the floor, so two hours from the start.
	before := time.Now()
	out, todo := planOne(t, s, map[string]any{"title": "sample auto deadline"})
	after := time.Now()
	if todo.DueAt == nil || todo.DueAt.Before(before.Add(autoDueMin).Add(-time.Minute)) || todo.DueAt.After(after.Add(autoDueMin)) {
		t.Fatalf("auto due = %v, want about %s after the start", todo.DueAt, autoDueMin)
	}
	if !strings.Contains(out, "Task 1 due: ") || !strings.Contains(out, "(auto: twice the 30-minute estimate") {
		t.Fatalf("receipt does not tell the auto deadline:\n%s", out)
	}

	// An explicit due wins.
	want := time.Now().Add(5 * time.Hour).UTC().Truncate(time.Second)
	out, todo = planOne(t, s, map[string]any{"title": "sample explicit deadline", "due": want.Format(time.RFC3339)})
	if todo.DueAt == nil || !todo.DueAt.Equal(want) {
		t.Fatalf("explicit due = %v, want %s", todo.DueAt, want)
	}
	if !strings.Contains(out, "(as given") {
		t.Fatalf("receipt does not tell the given deadline:\n%s", out)
	}

	// A task on a to-do that has a deadline keeps it.
	held, err := s.createTodo(ctx, "sample held to-do", "the sample work", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	kept := time.Now().Add(30 * time.Hour).UTC().Truncate(time.Second)
	setTodoDue(t, s, held.ID, kept)
	out, todo = planOne(t, s, map[string]any{"title": "sample kept deadline", "todo_id": held.ID})
	if todo.ID != held.ID || todo.DueAt == nil || !todo.DueAt.Equal(kept) {
		t.Fatalf("reused to-do %s due = %v, want its own %s", todo.ID, todo.DueAt, kept)
	}
	if !strings.Contains(out, "(kept from its to-do)") {
		t.Fatalf("receipt does not tell the kept deadline:\n%s", out)
	}

	// A due already past is refused.
	raw, _ := json.Marshal(briefTask(map[string]any{"title": "sample past deadline", "due": "2020-01-01T00:00:00Z"}))
	if _, err := s.toolTaskPlan(ctx, "conv1", raw); err == nil || !strings.Contains(err.Error(), "already past") {
		t.Fatalf("a past due: err = %v", err)
	}
}
