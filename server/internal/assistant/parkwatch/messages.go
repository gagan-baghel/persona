package parkwatch

import "fmt"

// ReparkRefusal is the error for parking a task repeatedly with no Agent turn in between.
func ReparkRefusal(id string, parks int) error {
	return fmt.Errorf("task %s was parked %d times in a row (re-parked %d times) and its agent did not work in between: a "+
		"task nobody moves is not waiting, it is stuck. It is not parked again. Close it (cancelled, or accepted when what "+
		"was done is enough), or state the real decision for the user: needs_user with why_owner, reason, recommend, options "+
		"and cost_of_waiting", id, parks, parks-1)
}

// TargetSelfError explains that an evidence.url points at the task's own Agent conversation.
func TargetSelfError(todoID, parkElse string) error {
	return fmt.Errorf("parked is refused: evidence.url points to task %s's own Agent conversation. %s", todoID, parkElse)
}
