package assistantwire

import "time"

// TodoAgentDecisionID identifies one decision in an Agent snapshot.
type TodoAgentDecisionID string

// TodoAgentBlockerID identifies one blocker edge in an Agent snapshot.
type TodoAgentBlockerID string

// TodoAgentDecisionView is one decision as todo_decisions presents it to an assigned Agent.
type TodoAgentDecisionView struct {
	ID         TodoAgentDecisionID `json:"id"`
	Question   string              `json:"question"`
	Choice     string              `json:"choice"`
	Reason     string              `json:"reason,omitempty"`
	By         string              `json:"by"`
	Supersedes TodoAgentDecisionID `json:"supersedes,omitempty"`
	At         string              `json:"at"`
	// PhaseCompletedAt is the completion an outcome decision was written for; zero (and left out) on any other decision.
	PhaseCompletedAt time.Time `json:"phase_completed_at,omitzero"`
	SourceSession    string    `json:"source_session,omitempty"`
	Historical       bool      `json:"historical,omitempty"`
	GrantsExecute    bool      `json:"grants_execute,omitempty"`
}

// TodoAgentBlockerView is the hashed blocker projection exposed to an assigned Agent. Kind and State carry the stored
// blocker edge's values, typed as the to-do journey types them (TodoJourneyBlocker).
type TodoAgentBlockerView struct {
	ID            TodoAgentBlockerID      `json:"id"`
	Kind          TodoJourneyBlockerKind  `json:"kind"`
	TargetRef     string                  `json:"target_ref"`
	ConditionJSON string                  `json:"condition_json,omitempty"`
	State         TodoJourneyBlockerState `json:"state"`
	// ResolvedAt is when the edge stopped blocking; zero (and left out) while it still blocks.
	ResolvedAt  time.Time `json:"resolved_at,omitzero"`
	EdgeEpoch   int64     `json:"edge_epoch"`
	LegacyAfter bool      `json:"legacy_after,omitempty"`
}
