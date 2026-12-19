package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// TodoConditionKind is the closed set of measurable adverse premises.
type TodoConditionKind string

const TodoConditionKindMachineDisk TodoConditionKind = "machine_disk"

func (k TodoConditionKind) Valid() bool { return k == TodoConditionKindMachineDisk }

// TodoConditionState describes evidence, never the owner's decision or task completion.
type TodoConditionState string

const (
	TodoConditionStateActive       TodoConditionState = "active"
	TodoConditionStateCleared      TodoConditionState = "cleared"
	TodoConditionStateInconclusive TodoConditionState = "inconclusive"
)

func (s TodoConditionState) Valid() bool {
	switch s {
	case TodoConditionStateActive, TodoConditionStateCleared, TodoConditionStateInconclusive:
		return true
	}
	return false
}

// TodoConditionComparison is the threshold relation that makes the adverse premise active.
type TodoConditionComparison string

const (
	TodoConditionComparisonLT  TodoConditionComparison = "lt"
	TodoConditionComparisonLTE TodoConditionComparison = "lte"
	TodoConditionComparisonGT  TodoConditionComparison = "gt"
	TodoConditionComparisonGTE TodoConditionComparison = "gte"
)

func (c TodoConditionComparison) Valid() bool {
	switch c {
	case TodoConditionComparisonLT, TodoConditionComparisonLTE, TodoConditionComparisonGT, TodoConditionComparisonGTE:
		return true
	}
	return false
}

// TodoCondition describes the adverse premise, not the owner's answer. Exactly one threshold is required.
type TodoCondition struct {
	Kind        TodoConditionKind       `json:"kind"`
	MachineID   wireids.MachineID       `json:"machine_id"`
	Mount       string                  `json:"mount"`
	Comparison  TodoConditionComparison `json:"comparison"`
	FreeBytes   *int64                  `json:"free_bytes,omitempty"`
	UsedPercent *float64                `json:"used_percent,omitempty"`
}

// TodoConditionBinding keeps the last conclusive sample ordered across sweeps and process restarts.
type TodoConditionBinding struct {
	TodoID     wireids.TodoID      `json:"todo_id"`
	Condition  TodoCondition       `json:"condition"`
	Generation int64               `json:"generation"`
	Revision   int64               `json:"revision"`
	State      TodoConditionState  `json:"state"`
	Armed      bool                `json:"armed"`
	Crossing   int64               `json:"crossing"`
	SampleAt   time.Time           `json:"sample_at"`
	CheckedAt  time.Time           `json:"checked_at"`
	ProposalID ReconcileProposalID `json:"proposal_id,omitempty"`
}

// TodoConditionBrief is the current, undismissed crossing shown in the existing decision digest.
type TodoConditionBrief struct {
	TodoID  wireids.TodoID `json:"todo_id"`
	Title   string         `json:"title"`
	Summary string         `json:"summary"`
}
