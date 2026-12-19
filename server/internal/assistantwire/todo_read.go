package assistantwire

import (
	"time"
)

// TodoLifecycle is the observation-only lifecycle projection shared by the main to-do DTO and the overview
// digest (overviewdigest.LifecycleRows). Exposing these clocks/state never closes or changes a to-do.
type TodoLifecycle struct {
	LifecycleState OverviewLifecycleState `json:"lifecycle_state,omitempty"`
	ReviewAt       time.Time              `json:"review_at,omitzero"`
	ExpiresAt      time.Time              `json:"expires_at,omitzero"`
	LastReviewedAt time.Time              `json:"last_reviewed_at,omitzero"`
}

// SetLifecycleSignals applies the shared LifecycleRows projection; it satisfies overviewdigest.LifecycleSink.
func (l *TodoLifecycle) SetLifecycleSignals(state string, reviewAt, expiresAt, lastReviewedAt *time.Time) {
	l.LifecycleState = OverviewLifecycleState(state)
	l.ReviewAt = todoLifecycleTime(reviewAt)
	l.ExpiresAt = todoLifecycleTime(expiresAt)
	l.LastReviewedAt = todoLifecycleTime(lastReviewedAt)
}

func todoLifecycleTime(at *time.Time) time.Time {
	if at == nil {
		return time.Time{}
	}
	return *at
}

type TodoLifecycleCode string
type TodoExecutionCode string
type TodoCloseReasonCode string
type TodoDisplaySection string

// TodoDisplayState is the adapter's presentation of the stored lifecycle and execution states.
type TodoDisplayState struct {
	Section        TodoDisplaySection
	Lifecycle      TodoLifecycleCode
	ExecutionState TodoExecutionCode
	CloseReason    TodoCloseReasonCode
	AskID          TodoAskID
	WaitSource     string
	WaitReference  string
	WakeAt         time.Time
}
