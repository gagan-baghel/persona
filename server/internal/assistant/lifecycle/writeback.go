package lifecycle

import (
	"context"

	"github.com/nwverse/persona/server/internal/db"
)

// checkAskWriteback detects an effective decision that did not finish opening the question's close/relay path. A
// manual decision can be offered to the root package's existing askTodoDecided choke point through the callback. This
// package never closes the item itself: delivery, claims and DoneAt semantics stay with the assistant root.
func (r *Runner) checkAskWriteback(ctx context.Context, row *db.TodoRow, result *Result, repair bool) {
	if !IsAskTodo(row.ID) {
		return
	}
	decisions, err := r.deps.items.ListTodoDecisions(ctx, row.ID, false)
	if err != nil {
		r.logf("todo %s: lifecycle decisions: %v", row.ID, err)
		return
	}
	if len(decisions) == 0 {
		return
	}
	result.decisionBacklog++
	if !repair || r.deps.reconcileManualDecision == nil {
		return
	}
	for i := len(decisions) - 1; i >= 0; i-- {
		if decisions[i].Source != db.DecisionManual {
			continue
		}
		result.repairSignals++
		r.deps.reconcileManualDecision(ctx, decisions[i])
		return
	}
}
