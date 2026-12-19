package schedule

import "testing"

func TestScheduledTodoCriterionDefinitionEditIsNotStateProgress(t *testing.T) {
	before := ScheduleTodoSnapshot{Criteria: map[string]string{"original criterion": "pending"}}
	after := ScheduleTodoSnapshot{Criteria: map[string]string{"replacement criterion": "pending"}}
	if ScheduledTodoAdvanced(before, after) {
		t.Fatal("rewording a criterion counted as a state change")
	}
	after.Criteria = map[string]string{"original criterion": "not_met"}
	if !ScheduledTodoAdvanced(before, after) {
		t.Fatal("an explicit criterion state transition was lost")
	}
}
