package assistantwire

import "time"

const (
	RouteTodoDecisionLater     = "PUT /api/v1/todos/{id}/decision-later"
	RouteTodoUndoDecisionLater = "DELETE /api/v1/todos/{id}/decision-later"
)

// The two routes are relayed like the rest of a to-do's (Routes, bus.go); listed here, as agents.go and board.go list theirs.
func init() { Routes = append(Routes, RouteTodoDecisionLater, RouteTodoUndoDecisionLater) }

// DecisionLaterReceipt identifies one deferral, so Undo cannot clear a newer one even on the same round.
type DecisionLaterReceipt string

// TodoDecisionLater is the current owner's deferral of one pending request.
type TodoDecisionLater struct {
	RoundAt    time.Time            `json:"round_at"`
	LaterUntil time.Time            `json:"later_until"`
	Receipt    DecisionLaterReceipt `json:"receipt"`
}

type TodoDecisionLaterRequest struct {
	RoundAt time.Time            `json:"round_at"`
	Receipt DecisionLaterReceipt `json:"receipt,omitempty"`
}
