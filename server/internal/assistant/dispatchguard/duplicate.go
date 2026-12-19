package dispatchguard

import (
	"fmt"
	"strings"
)

// DuplicateSignalKey identifies one plan task's queue episode. Repeated scans of
// the same claimed entry must not produce another supervisor notice.
func DuplicateSignalKey(planID string, taskIndex int, queuedAt string) string {
	return fmt.Sprintf("duplicate-start:%s/%d@%s", strings.TrimSpace(planID), taskIndex, queuedAt)
}

// DuplicateStartDetail tells the supervisor which existing Agent owns the todo
// and why the queued launch was not sent. The identity is captured in the signal.
func DuplicateStartDetail(todoID, machine, session string) string {
	where := strings.TrimSpace(machine)
	if session = strings.TrimSpace(session); session != "" {
		if where != "" {
			where += "/"
		}
		where += session
	}
	if where == "" {
		where = "an Agent whose live state could not be confirmed"
	}
	return fmt.Sprintf("someone is already working on %s (%s); the queued duplicate start was not sent and the existing Agent was left running", todoID, where)
}
