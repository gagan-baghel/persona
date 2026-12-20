package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The multi-role stage pipeline (Labs: collaboration_roles). A to-do may carry an ordered list of role stages:
// investigate (read-only, hands an artifact on) → implement (in an isolated worktree, hands a commit on) → review
// (checks that same commit and either passes or sends the work back). The manager keeps one document per to-do; the
// stages' agents report through report_to_supervisor's head, artifact_ref and verdict fields.
const (
	RouteTodoRolePipeline            = "GET /api/v1/todos/{id}/pipeline"
	RouteTodoRolePipelineStart       = "POST /api/v1/todos/{id}/pipeline"
	RouteTodoRolePipelineReceipt     = "POST /api/v1/todos/{id}/pipeline/receipt"
	RouteTodoRolePipelineHotSwap     = "POST /api/v1/todos/{id}/pipeline/hot-swap"
	RouteTodoRolePipelineDispatch    = "POST /api/v1/todos/{id}/pipeline/dispatch"
	RouteTodoRolePipelineCancel      = "POST /api/v1/todos/{id}/pipeline/cancel"
	RouteTodoRolePipelineRoleCatalog = "GET /api/v1/assistant/collaboration-roles"
	RouteTodoRolePipelineRoleConfig  = "PUT /api/v1/assistant/collaboration-roles"
)

func init() {
	Routes = append(Routes, todoRolePipelineRoutes...)
}

var todoRolePipelineRoutes = []string{
	RouteTodoRolePipeline,
	RouteTodoRolePipelineStart,
	RouteTodoRolePipelineReceipt,
	RouteTodoRolePipelineHotSwap,
	RouteTodoRolePipelineDispatch,
	RouteTodoRolePipelineCancel,
	RouteTodoRolePipelineRoleCatalog,
	RouteTodoRolePipelineRoleConfig,
}

// The stage kinds. The closed set is the generated RolePipelineStageKind (schema/wire/task-core.schema.json); these
// untyped constants keep the manager's call sites and the plain-string Capability field assignable. A stage's contract
// follows from its kind unless stated.
const (
	RoleStageInvestigate = "investigate" // read-only; hands on an artifact reference
	RoleStageDesign      = "design"      // reads and writes a design/plan artifact
	RoleStageImplement   = "implement"   // may write; hands on a commit head
	RoleStageVerify      = "verify"      // checks a commit/artifact; can pass or send back
	RoleStageReview      = "review"      // reads that same commit; passes it or sends it back
	RoleStageCustom      = "custom"      // a user-defined role's own capability
)

// The pipeline states. RolePipelineState and the RolePipelineState* constants are generated from the schema;
// RolePipelineStateRework is that generated constant. The short RolePipeline* names below stay untyped so they assign
// to both the typed State fields and any plain-string helper.
const (
	RolePipelineReady         = "ready"          // created, no stage started
	RolePipelineRunning       = "running"        // a stage's agent works
	RolePipelinePendingReview = "pending_review" // the final stage's receipt satisfied its contract
	RolePipelineCompleted     = "completed"      // the owner/supervisor accepted the pending result
	RolePipelineNeedsUser     = "needs_user"     // blocked, or rework rounds ran out
	RolePipelineCancelled     = "cancelled"
)

// RoleReceiptKind is the closed set of a stage receipt's outcome (distinct from RolePipelineStageKind).
type RoleReceiptKind string

const (
	RoleReceiptDone    RoleReceiptKind = "done"
	RoleReceiptBlocked RoleReceiptKind = "blocked"
)

// Valid reports whether k is a known receipt kind.
func (k RoleReceiptKind) Valid() bool {
	return k == RoleReceiptDone || k == RoleReceiptBlocked
}

// The receipt verdicts (the Verdict field stays a free wire string; the manager validates the closed pair).
const (
	RoleVerdictPass    = "pass"
	RoleVerdictChanges = "changes"
)

// OptionalBool is a saved role flag with three states: a nil pointer inherits the role default, while a non-nil
// pointer forces true or false. It is a named type (not *bool) so the wire ratchet counts it as a typed contract.
// Its JSON form is unchanged: omitted when nil, otherwise the boolean.
type OptionalBool bool

// OptionalBoolPtr returns an OptionalBool pointer to v.
func OptionalBoolPtr(v bool) *OptionalBool {
	b := OptionalBool(v)
	return &b
}

// RolePipelineStageContract is what a stage's receipt must carry to be accepted.
type RolePipelineStageContract struct {
	// Commit: a full 40- or 64-character commit id is required, and a review must name the exact head the
	// implementing stage reported.
	Commit bool `json:"commit,omitempty"`
	// Artifact: a non-empty artifact_ref is required.
	Artifact bool `json:"artifact,omitempty"`
	// Verdict: a verdict (pass, changes) is required; with Commit it is checked against the produced commit.
	Verdict bool `json:"verdict,omitempty"`
	// Summary: a non-empty summary is required. A stage with no commit, artifact or verdict requires one too.
	Summary bool `json:"summary,omitempty"`
}

// A personal Agent is an executor of a role, not a new model role. An empty
// session key asks the account for a fresh conversation.
type PersonalAccountID string
type PersonalSessionKey string
type RolePersonalAgent struct {
	AccountID  PersonalAccountID  `json:"account_id"`
	SessionKey PersonalSessionKey `json:"session_key,omitempty"`
	Name       string             `json:"name"`
	Background bool               `json:"background,omitempty"`
}

// The active turn belongs to one dispatch, including across a manager restart.
type RoleTurnID string
type RolePersonalTurn struct {
	ID         RoleTurnID         `json:"id"`
	SessionKey PersonalSessionKey `json:"session_key,omitempty"`
	StartedAt  time.Time          `json:"started_at"`
	Waiting    bool               `json:"waiting,omitempty"`
}

// RolePipelineVerifySeat is one read-only seat of a parallel verification stage. The stage locks the exact upstream
// commit in Head; State is the closed set generated from schema/wire/task-core.schema.json.
type RolePipelineVerifySeat struct {
	Role      CollaborationRoleSlug `json:"role"`
	State     RolePipelineSeatState `json:"state"`
	SessionID RolePipelineSessionID `json:"session_id,omitempty"`
	MachineID RolePipelineMachineID `json:"machine_id,omitempty"`
	Head      string                `json:"head,omitempty"`
	Summary   string                `json:"summary,omitempty"`
	Findings  []string              `json:"findings,omitempty"`
	// StartedAt: when this seat's read-only Agent was started, for the bounded timeout.
	StartedAt time.Time `json:"started_at,omitzero"`
}

// RolePipelineStage is one ordered stage of a to-do's pipeline.
type RolePipelineStage struct {
	PersonalAgent *RolePersonalAgent    `json:"personal_agent,omitempty"`
	ID            RolePipelineStageID   `json:"id"`
	Kind          RolePipelineStageKind `json:"kind"`
	Role          CollaborationRoleSlug `json:"role"` // @codeinsight, @dev, @fast, @review …
	Runtime       string                `json:"runtime,omitempty"`
	Model         string                `json:"model,omitempty"`
	Launcher      string                `json:"launcher,omitempty"`
	// Worktree: the stage runs in an isolated worktree (implement's default).
	Worktree bool `json:"worktree,omitempty"`
	// ReadOnly: the stage may only read (investigate's default).
	ReadOnly bool                      `json:"readonly,omitempty"`
	Prompt   string                    `json:"prompt,omitempty"`
	Contract RolePipelineStageContract `json:"contract"`
	// ParallelRoles: optional read-only verification seats (2 to 4 unique @roles) for a review or verify stage.
	// Every seat is forced read-only and worktree-free and checks the same upstream commit.
	ParallelRoles []CollaborationRoleSlug `json:"parallel_roles,omitempty"`
	// VerifySeats: the persisted per-seat state of this stage's parallel verification group.
	VerifySeats []RolePipelineVerifySeat `json:"verify_seats,omitempty"`
}

// RolePipelineReceipt is one stage's report. A manager accepts it only when the stage's contract holds; the
// commit/artifact evidence is kept with the attempt.
type RolePipelineReceipt struct {
	StageIndex  int             `json:"stage_index"`
	Kind        RoleReceiptKind `json:"kind"`
	Head        string          `json:"head,omitempty"`
	ArtifactRef string          `json:"artifact_ref,omitempty"`
	Verdict     string          `json:"verdict,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	Findings    []string        `json:"findings,omitempty"`
	Evidence    []string        `json:"evidence,omitempty"`
	// ReworkToStage: an explicit earlier stage a changes verdict returns to. Omitted: the nearest preceding
	// commit-producing stage, else the stage before it.
	ReworkToStage *int `json:"rework_to_stage,omitempty"`
	// SeatRole: the parallel verification seat this receipt belongs to, when it is not sent from the seat's session.
	SeatRole CollaborationRoleSlug `json:"seat_role,omitempty"`
}

// RolePipelineAttempt is one receipt and what the manager decided about it.
type RolePipelineAttempt struct {
	PersonalSession PersonalSessionKey    `json:"personal_session,omitempty"`
	StageIndex      int                   `json:"stage_index"`
	Role            CollaborationRoleSlug `json:"role"`
	Kind            RoleReceiptKind       `json:"kind"`
	Round           int                   `json:"round"`
	Head            string                `json:"head,omitempty"`
	ArtifactRef     string                `json:"artifact_ref,omitempty"`
	Verdict         string                `json:"verdict,omitempty"`
	Summary         string                `json:"summary,omitempty"`
	Findings        []string              `json:"findings,omitempty"`
	Accepted        bool                  `json:"accepted"`
	Reason          string                `json:"reason,omitempty"`
	At              time.Time             `json:"at"`
}

// RolePipelineRework is one bounded round back to a prior stage, carrying the review's findings and the evidence
// they were about.
type RolePipelineRework struct {
	FromStage   int       `json:"from_stage"`
	ToStage     int       `json:"to_stage"`
	Round       int       `json:"round"`
	Findings    []string  `json:"findings"`
	Head        string    `json:"head,omitempty"`
	ArtifactRef string    `json:"artifact_ref,omitempty"`
	Summary     string    `json:"summary,omitempty"`
	At          time.Time `json:"at"`
}

// RolePipelineHotSwap is one in-task role switch: the current stage's role changes without a new session, so the
// workspace, the worktree and the permission ceiling stay.
type RolePipelineHotSwap struct {
	StageIndex  int                   `json:"stage_index"`
	FromRole    CollaborationRoleSlug `json:"from_role"`
	ToRole      CollaborationRoleSlug `json:"to_role"`
	Runtime     string                `json:"runtime,omitempty"`
	Model       string                `json:"model,omitempty"`
	Launcher    string                `json:"launcher,omitempty"`
	Reason      string                `json:"reason,omitempty"`
	HandoffSent bool                  `json:"handoff_sent"`
	At          time.Time             `json:"at"`
}

// RolePipeline is one to-do's pipeline document (the durable row's body).
type RolePipelineTodoID string

// RoleStageDelivery is the one outstanding handoff for this document.
// Target.SessionID is set for a message to an existing worker, empty for a new start.
type RoleStageDelivery struct {
	PriorState RolePipelineState         `json:"prior_state"`
	Key        proto.StartIdempotencyKey `json:"key"`
	Target     RolePipelineStageSession  `json:"target"`
	Previous   RolePipelineSessionID     `json:"previous,omitempty"`
}

type RolePipeline struct {
	Delivery        *RoleStageDelivery    `json:"delivery,omitempty"`
	PersonalTurn    *RolePersonalTurn     `json:"personal_turn,omitempty"`
	TodoID          RolePipelineTodoID    `json:"todo_id"`
	Title           string                `json:"title,omitempty"`
	Stages          []RolePipelineStage   `json:"stages"`
	MaxReworkRounds int                   `json:"max_rework_rounds"`
	State           RolePipelineState     `json:"state"`
	Current         int                   `json:"current"`
	ReworkRounds    int                   `json:"rework_rounds"`
	Attempts        []RolePipelineAttempt `json:"attempts,omitempty"`
	Reworks         []RolePipelineRework  `json:"reworks,omitempty"`
	HotSwaps        []RolePipelineHotSwap `json:"hot_swaps,omitempty"`
	// StageHeads keeps the last accepted commit head by stage index, so a review can be held to the exact commit.
	StageHeads []string `json:"stage_heads,omitempty"`
	// StageSessions: the Agent each stage started on, for no-duplicate Stage 0 dispatch and compatible handoff.
	StageSessions []RolePipelineStageSession `json:"stage_sessions,omitempty"`
	CreatedAt     time.Time                  `json:"created_at"`
	UpdatedAt     time.Time                  `json:"updated_at"`
	Revision      int64                      `json:"revision,omitempty"`
}

// RolePipelineStageSession records the Agent a stage actually ran or started on. It lets a newly launched Stage 0
// skip a duplicate prompt and tells a later stage whether the live session is compatible.
type RolePipelineMachineID string

type RolePipelineSessionID string

type RolePipelineStageSession struct {
	StageIndex int                   `json:"stage_index"`
	MachineID  RolePipelineMachineID `json:"machine_id"`
	SessionID  RolePipelineSessionID `json:"session_id"`
	// Agent is the runtime that answered; Launcher is the configured launcher it was started on, which can be an
	// alias that runs the same agent.
	Agent    string    `json:"agent,omitempty"`
	Launcher string    `json:"launcher,omitempty"`
	Model    string    `json:"model,omitempty"`
	Effort   string    `json:"effort,omitempty"`
	Channel  string    `json:"channel,omitempty"`
	Cwd      string    `json:"cwd,omitempty"`
	ReadOnly bool      `json:"readonly,omitempty"`
	Worktree bool      `json:"worktree,omitempty"`
	At       time.Time `json:"at"`
}

// RolePipelinePlanSpec is a planned task's request for a pipeline, from task_plan or the plan card's edit. Stages
// omitted mean the default investigate → implement → review template; Enabled false leaves the task single-agent.
type RolePipelinePlanSpec struct {
	Enabled         bool                `json:"enabled"`
	Stages          []RolePipelineStage `json:"stages,omitempty"`
	MaxReworkRounds *int                `json:"max_rework_rounds,omitempty"`
}

// RolePipelineStartRequest is POST /api/v1/todos/{id}/pipeline: replace (default) or amend the document.
type RolePipelineStartRequest struct {
	Title           string              `json:"title,omitempty"`
	Stages          []RolePipelineStage `json:"stages"`
	MaxReworkRounds *int                `json:"max_rework_rounds,omitempty"`
}

// RolePipelineReceiptRequest is POST /api/v1/todos/{id}/pipeline/receipt.
type RolePipelineReceiptRequest struct {
	Receipt RolePipelineReceipt `json:"receipt"`
	// ExpectedRevision refuses a receipt based on a stale view (optional).
	ExpectedRevision int64 `json:"expected_revision,omitempty"`
}

// RolePipelineHotSwapRequest is POST /api/v1/todos/{id}/pipeline/hot-swap: the role (and optional runtime, model or
// launcher) the current stage switches to, in place.
type RolePipelineHotSwapRequest struct {
	StageIndex int                   `json:"stage_index,omitempty"`
	Role       CollaborationRoleSlug `json:"role"`
	Runtime    string                `json:"runtime,omitempty"`
	Model      string                `json:"model,omitempty"`
	Launcher   string                `json:"launcher,omitempty"`
	Reason     string                `json:"reason,omitempty"`
}

// RolePipelineDecision is the manager's answer about one receipt.
type RolePipelineDecision struct {
	Accepted    bool              `json:"accepted"`
	Reason      string            `json:"reason,omitempty"`
	Rework      bool              `json:"rework,omitempty"`
	NextStage   int               `json:"next_stage"`
	WaitReview  bool              `json:"wait_review,omitempty"`
	State       RolePipelineState `json:"state"`
	ReworkRound int               `json:"rework_round,omitempty"`
	// Waiting: a parallel verification seat's receipt was recorded and the group still waits for other seats.
	Waiting bool `json:"waiting,omitempty"`
}

// RolePipelineResponse is the pipeline read and every write's answer.
type RolePipelineResponse struct {
	Pipeline *RolePipeline         `json:"pipeline,omitempty"`
	Decision *RolePipelineDecision `json:"decision,omitempty"`
}

// CollaborationRole is one resolved role of the catalog (Settings › Models › Collaboration roles): the display name
// and the real launcher/runtime/channel/model/effort a stage using it starts on, projected from the live worker
// roles of /model-roles. PipelineKind, PipelineWorktree and PipelineContract are that role's stage defaults.
type CollaborationRole struct {
	Role             CollaborationRoleSlug     `json:"role"`
	Name             string                    `json:"name"`
	Purpose          string                    `json:"purpose"`
	Avoid            string                    `json:"avoid,omitempty"`
	Kind             RolePipelineStageKind     `json:"kind"`
	Capability       string                    `json:"capability"`
	DefaultKind      RolePipelineStageKind     `json:"default_kind"`
	Launcher         string                    `json:"launcher,omitempty"`
	Runtime          string                    `json:"runtime"`
	Channel          string                    `json:"channel,omitempty"`
	Model            string                    `json:"model,omitempty"`
	Effort           string                    `json:"effort,omitempty"`
	DelegationMode   string                    `json:"delegation_mode,omitempty"`
	ReadOnly         bool                      `json:"readonly"`
	Worktree         bool                      `json:"worktree"`
	DefaultContract  RolePipelineStageContract `json:"default_contract"`
	PipelineKind     RolePipelineStageKind     `json:"pipeline_kind"`
	PipelineWorktree bool                      `json:"pipeline_worktree"`
	PipelineContract RolePipelineStageContract `json:"pipeline_contract"`
	Custom           bool                      `json:"custom,omitempty"`
}

// CollaborationRoleConfig is the owner's saved definition of one collaboration role. Nil capability fields are the
// defaults of the slug's generic role, or of its capability when the slug is new.
type CollaborationRoleConfig struct {
	Role            CollaborationRoleSlug      `json:"role"`
	Name            string                     `json:"name"`
	Purpose         string                     `json:"purpose"`
	Avoid           string                     `json:"avoid,omitempty"`
	Kind            RolePipelineStageKind      `json:"kind,omitempty"`
	Capability      string                     `json:"capability,omitempty"`
	Runtime         string                     `json:"runtime,omitempty"`
	Model           string                     `json:"model,omitempty"`
	DelegationMode  string                     `json:"delegation_mode,omitempty"`
	ReadOnly        *OptionalBool              `json:"readonly,omitempty"`
	Worktree        *OptionalBool              `json:"worktree,omitempty"`
	DefaultContract *RolePipelineStageContract `json:"default_contract,omitempty"`
}

// CollaborationRolesConfigRequest is PUT /api/v1/assistant/collaboration-roles.
type CollaborationRolesConfigRequest struct {
	Roles []CollaborationRoleConfig `json:"roles"`
}

// CollaborationRolesResponse is GET /api/v1/assistant/collaboration-roles.
type CollaborationRolesResponse struct {
	PersonalAgents []RolePersonalAgent `json:"personal_agents,omitempty"`
	Roles          []CollaborationRole `json:"roles"`
}
