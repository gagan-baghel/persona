package assistantwire

import (
	"encoding/json"

	"github.com/nwverse/persona/server/internal/wireids"
)

// Routes for scoped, fail-closed task-plan proposals on existing to-dos (#23074).
const (
	RouteTodoTaskPlans = "POST /api/v1/todos/{id}/plans"
	RouteTodoTaskPlan  = "GET /api/v1/todos/{id}/plans/{plan_id}"
)

func init() {
	Routes = append(Routes, RouteTodoTaskPlans, RouteTodoTaskPlan)
}

// ProposalStartID is a caller-supplied deterministic start/idempotency identifier for a task-plan proposal.
type ProposalStartID string

// TaskPlanProposalRole names the requested task role in a task-plan proposal ("worker" or empty).
type TaskPlanProposalRole string

// TaskPlanProposalRoleWorker is the only non-empty role permitted on a task-plan proposal.
const TaskPlanProposalRoleWorker TaskPlanProposalRole = "worker"

// SerializedTaskPlan holds a JSON-encoded task plan payload for proposal responses and replay views.
type SerializedTaskPlan json.RawMessage

// MarshalJSON writes the raw JSON bytes of p (or "null" when empty).
func (p SerializedTaskPlan) MarshalJSON() ([]byte, error) {
	if len(p) == 0 {
		return []byte("null"), nil
	}
	return p, nil
}

// UnmarshalJSON stores a copy of data as a SerializedTaskPlan.
func (p *SerializedTaskPlan) UnmarshalJSON(data []byte) error {
	*p = append((*p)[:0], data...)
	return nil
}

// TaskPlanProposalWorkspace is the validated workspace request carried by POST /api/v1/todos/{id}/plans.
// Resolved workspace paths and backend operation state remain hub-owned and are never accepted from callers.
type TaskPlanProposalWorkspace struct {
	Mode     string `json:"mode,omitempty"`
	Existing string `json:"existing,omitempty"`
	Queue    bool   `json:"queue,omitempty"`
	Branch   string `json:"branch,omitempty"`
}

// TaskPlanProposalRequest is the strict wire body of POST /api/v1/todos/{id}/plans.
// Hub-owned fields (supervising conversation, user_requested, owner_started, confirm_outbound, resolved launch,
// workspace_resolved, permission escalation) are intentionally absent and rejected by strict JSON decoding.
type TaskPlanProposalRequest struct {
	IdempotencyKey       string                     `json:"idempotency_key,omitempty"`
	StartID              ProposalStartID            `json:"start_id,omitempty"`
	Title                string                     `json:"title,omitempty"`
	Prompt               string                     `json:"prompt,omitempty"`
	Context              string                     `json:"context,omitempty"`
	Goal                 string                     `json:"goal,omitempty"`
	DoneWhen             []string                   `json:"done_when,omitempty"`
	OutOfBounds          []string                   `json:"out_of_bounds,omitempty"`
	WorkMode             *WorkMode                  `json:"work_mode,omitempty"`
	CompletionMode       *CompletionMode            `json:"completion_mode,omitempty"`
	ExpectMinutes        int                        `json:"expect_minutes,omitempty"`
	Cwd                  string                     `json:"cwd,omitempty"`
	Workspace            *TaskPlanProposalWorkspace `json:"workspace,omitempty"`
	Machine              string                     `json:"machine,omitempty"`
	MachinePolicy        string                     `json:"machine_policy,omitempty"`
	PlacementConstraints *PlacementConstraints      `json:"placement_constraints,omitempty"`
	Pool                 string                     `json:"pool,omitempty"`
	Tier                 string                     `json:"tier,omitempty"`
	Launcher             string                     `json:"launcher,omitempty"`
	Runtime              string                     `json:"runtime,omitempty"`
	Channel              string                     `json:"channel,omitempty"`
	Model                string                     `json:"model,omitempty"`
	Effort               string                     `json:"effort,omitempty"`
	Speed                string                     `json:"speed,omitempty"`
	Host                 string                     `json:"host,omitempty"`
	Readonly             bool                       `json:"readonly,omitempty"`
	Role                 TaskPlanProposalRole       `json:"role,omitempty"`
	OwnerStep            string                     `json:"owner_step,omitempty"`
}

// TaskPlanProposalExec is the normalized, validated command handed to the assistant core after caller auth,
// rate limiting, strict schema decoding, and deterministic plan-ID/digest calculation.
type TaskPlanProposalExec struct {
	TodoID               wireids.TodoID
	PlanID               PlanID
	Digest               string
	Origin               string
	FromExtension        bool
	ExtensionID          wireids.ExtensionID
	Title                string
	Prompt               string
	Context              string
	Goal                 string
	DoneWhen             []string
	OutOfBounds          []string
	WorkMode             WorkMode
	WorkModeSet          bool
	CompletionMode       CompletionMode
	CompletionModeSet    bool
	ExpectMinutes        int
	Cwd                  string
	Workspace            *TaskPlanProposalWorkspace
	Machine              string
	MachinePolicy        string
	PlacementConstraints *PlacementConstraints
	Pool                 string
	Tier                 string
	Launcher             string
	Runtime              string
	Channel              string
	Model                string
	Effort               string
	Speed                string
	Host                 string
	Readonly             bool
	OwnerStep            string
}

// TaskPlanProposalResult is the serialized plan returned by ProposeTaskPlan along with whether an existing
// idempotent plan was replayed.
type TaskPlanProposalResult struct {
	Plan     SerializedTaskPlan
	Replayed bool
}

// ProposedPlanView carries a stored plan's serialized wire form together with the hub-owned provenance fields needed
// by planproposal to enforce ownership, idempotency, and hidden-space isolation.
type ProposedPlanView struct {
	Plan         SerializedTaskPlan
	Origin       string
	TodoID       wireids.TodoID
	Conversation string
	Digest       string
}
