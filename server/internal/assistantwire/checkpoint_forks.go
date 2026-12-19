package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Checkpoint worktree forks (Labs: workspace_checkpoint_rewind): fork a session's finished turn into an isolated
// managed Git worktree on its own branch, start a separate candidate session there, and later adopt the candidate or
// discard its worktree. The manager persists each candidate's relation to its source checkpoint and exposes the
// library through REST and the workspace_fork tool.
const (
	RouteSessionCheckpointFork        = "POST /api/v1/sessions/{mid}/{sid}/checkpoints/fork"
	RouteSessionCheckpointForkResolve = "POST /api/v1/sessions/{mid}/{sid}/checkpoints/fork/resolve"
	RouteSessionCheckpointForkRead    = "GET /api/v1/sessions/{mid}/{sid}/checkpoints/fork"
)

// Node RPC methods for checkpoint worktree forks: checkpoint.fork creates a managed worktree materialized from one
// turn's snapshot on a fresh branch without touching the source checkout; checkpoint.discard removes a verified
// fork worktree and its temporary branch (idempotent).
const (
	DeviceCheckpointFork    = "checkpoint.fork"
	DeviceCheckpointDiscard = "checkpoint.discard"
	// DeviceSessionStop stops a candidate session before its fork worktree is discarded.
	DeviceSessionStop = "session.stop"
)

func init() {
	Routes = append(Routes, RouteSessionCheckpointFork, RouteSessionCheckpointForkResolve, RouteSessionCheckpointForkRead)
}

// CheckpointForkState is the closed lifecycle state of one forked candidate.
type CheckpointForkState string

const (
	CheckpointForkActive    CheckpointForkState = "active"
	CheckpointForkAdopted   CheckpointForkState = "adopted"
	CheckpointForkDiscarded CheckpointForkState = "discarded"
)

// Valid reports whether s is one of the closed candidate states.
func (s CheckpointForkState) Valid() bool {
	switch s {
	case CheckpointForkActive, CheckpointForkAdopted, CheckpointForkDiscarded:
		return true
	default:
		return false
	}
}

// CheckpointForkAction is the closed action set of the workspace_fork tool.
type CheckpointForkAction string

const (
	CheckpointForkActionFork    CheckpointForkAction = "fork"
	CheckpointForkActionAdopt   CheckpointForkAction = "adopt"
	CheckpointForkActionDiscard CheckpointForkAction = "discard"
)

// Valid reports whether a is fork, adopt or discard.
func (a CheckpointForkAction) Valid() bool {
	switch a {
	case CheckpointForkActionFork, CheckpointForkActionAdopt, CheckpointForkActionDiscard:
		return true
	default:
		return false
	}
}

// CheckpointForkResolveAction is the closed action set of the fork resolve route.
type CheckpointForkResolveAction string

const (
	CheckpointForkResolveAdopt   CheckpointForkResolveAction = "adopt"
	CheckpointForkResolveDiscard CheckpointForkResolveAction = "discard"
)

// Valid reports whether a is adopt or discard.
func (a CheckpointForkResolveAction) Valid() bool {
	return a == CheckpointForkResolveAdopt || a == CheckpointForkResolveDiscard
}

// Typed identifiers keep a source session, candidate session, machine, to-do and fork record distinct on the wire.
type (
	CheckpointForkID        string
	CheckpointForkMachineID string
	CheckpointForkSessionID string
	CheckpointForkTodoID    string
)

// CheckpointFork is one persisted candidate record: its source checkpoint, the managed worktree and branch that
// materialize it, the candidate session started there, the optional parent to-do and its closed state.
type CheckpointFork struct {
	ID                 CheckpointForkID        `json:"id"`
	MachineID          CheckpointForkMachineID `json:"machine_id"`
	SourceSessionID    CheckpointForkSessionID `json:"source_session_id"`
	SourceTurn         int64                   `json:"source_turn"`
	CandidateSessionID CheckpointForkSessionID `json:"candidate_session_id"`
	WorktreePath       string                  `json:"worktree_path"`
	Branch             string                  `json:"branch"`
	Root               string                  `json:"root,omitempty"` // repository main worktree root; stable managed-fork-base identity across linked source worktrees
	Title              string                  `json:"title,omitempty"`
	ParentTodoID       CheckpointForkTodoID    `json:"parent_todo_id,omitempty"`
	State              CheckpointForkState     `json:"state"`
	Role               CollaborationRoleSlug   `json:"role,omitempty"`
	Launcher           string                  `json:"launcher,omitempty"`
	Runtime            string                  `json:"runtime,omitempty"`
	Channel            string                  `json:"channel,omitempty"`
	Model              string                  `json:"model,omitempty"`
	Effort             string                  `json:"effort,omitempty"`
	ReadOnly           bool                    `json:"readonly,omitempty"`
	IdempotencyKey     string                  `json:"idempotency_key,omitempty"`
	CreatedAt          time.Time               `json:"created_at"`
	UpdatedAt          time.Time               `json:"updated_at"`
	Revision           int64                   `json:"revision,omitempty"`
}

// CheckpointForkRequest is POST /api/v1/sessions/{mid}/{sid}/checkpoints/fork. Turn 0 uses the latest checkpoint;
// Role is optional and resolves through the unified /model-roles catalog when collaboration roles are enabled.
type CheckpointForkRequest struct {
	Turn           int64                 `json:"turn,omitempty"`
	Role           CollaborationRoleSlug `json:"role,omitempty"`
	Prompt         string                `json:"prompt,omitempty"`
	Branch         string                `json:"branch,omitempty"`
	Title          string                `json:"title,omitempty"`
	ParentTodoID   CheckpointForkTodoID  `json:"parent_todo_id,omitempty"`
	IdempotencyKey string                `json:"idempotency_key,omitempty"`
}

// CheckpointForkResponse answers a successful fork with the persisted candidate and its started session.
type CheckpointForkResponse struct {
	Fork    CheckpointFork `json:"fork"`
	Session proto.Session  `json:"session"`
}

// CheckpointForkStateResponse answers GET /api/v1/sessions/{mid}/{sid}/checkpoints/fork: Fork is absent when the
// session is not a fork candidate.
type CheckpointForkStateResponse struct {
	Fork *CheckpointFork `json:"fork,omitempty"`
}

// CheckpointForkResolveRequest is POST /api/v1/sessions/{mid}/{sid}/checkpoints/fork/resolve, addressed to the
// candidate session (or naming fork_id explicitly).
type CheckpointForkResolveRequest struct {
	Action          CheckpointForkResolveAction `json:"action"`
	ForkID          CheckpointForkID            `json:"fork_id,omitempty"`
	ParentTodoID    CheckpointForkTodoID        `json:"parent_todo_id,omitempty"`
	DiscardSiblings bool                        `json:"discard_siblings,omitempty"`
}

// CheckpointForkResolveResponse answers adopt or discard, naming the updated candidate, any discarded sibling
// candidates and the to-do the adopted candidate was linked to.
type CheckpointForkResolveResponse struct {
	Fork         CheckpointFork       `json:"fork"`
	Discarded    []CheckpointFork     `json:"discarded,omitempty"`
	LinkedTodoID CheckpointForkTodoID `json:"linked_todo_id,omitempty"`
}

// CheckpointListRequest is the managed checkpoint.list node request.
type CheckpointListRequest struct {
	SessionID CheckpointForkSessionID `json:"session_id"`
	Cwd       string                  `json:"cwd,omitempty"`
}

// CheckpointForkNodeRequest is the checkpoint.fork node request.
type CheckpointForkNodeRequest struct {
	SessionID CheckpointForkSessionID `json:"session_id"`
	Cwd       string                  `json:"cwd,omitempty"`
	Turn      int64                   `json:"turn"`
	Branch    string                  `json:"branch,omitempty"`
}

// CheckpointForkNodeResult is the checkpoint.fork node answer. Root is the repository's main worktree root (the
// stable common-root identity used for the managed fork directory), never a linked source worktree path.
type CheckpointForkNodeResult struct {
	Turn   int64  `json:"turn"`
	Ref    string `json:"ref"`
	Hash   string `json:"hash"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	Root   string `json:"root,omitempty"`
}

// CheckpointDiscardNodeRequest is the checkpoint.discard node request.
type CheckpointDiscardNodeRequest struct {
	Path   string `json:"path"`
	Branch string `json:"branch,omitempty"`
	Root   string `json:"root,omitempty"`
}

// CheckpointDiscardNodeResult is the checkpoint.discard node answer; repeating a completed discard reports
// AlreadyGone without an error.
type CheckpointDiscardNodeResult struct {
	Removed       bool   `json:"removed"`
	BranchDeleted bool   `json:"branch_deleted"`
	AlreadyGone   bool   `json:"already_gone,omitempty"`
	Path          string `json:"path,omitempty"`
	Branch        string `json:"branch,omitempty"`
}

// CheckpointForkRoleLaunch is the concrete launch a fork role resolves to through the unified /model-roles catalog:
// the role's real launcher, runtime, channel, model, effort, orchestrator and read-only boundary.
type CheckpointForkRoleLaunch struct {
	Launcher     string                   `json:"launcher,omitempty"`
	Runtime      string                   `json:"runtime,omitempty"`
	Channel      string                   `json:"channel,omitempty"`
	Model        string                   `json:"model,omitempty"`
	Effort       string                   `json:"effort,omitempty"`
	Orchestrator proto.OrchestratorConfig `json:"orchestrator,omitzero"`
	ReadOnly     bool                     `json:"readonly,omitempty"`
}
