package proto

import (
	"iter"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// BackgroundTaskID identifies a background command, subagent, Monitor or workflow task on the wire (e.g. "b85polnoj").
type BackgroundTaskID string

// String returns the task ID as it is on the wire.
func (id BackgroundTaskID) String() string { return string(id) }

// WorkflowRunID identifies a workflow run ("wf_…"), the key of its entry in Session.Workflows.
type WorkflowRunID string

// String returns the workflow run ID as it is on the wire.
func (id WorkflowRunID) String() string { return string(id) }

// WorkflowToolUseID identifies the tool call that launched a workflow.
type WorkflowToolUseID string

// String returns the tool-use ID as it is on the wire.
func (id WorkflowToolUseID) String() string { return string(id) }

// WorkflowAgentID identifies one agent in a workflow run.
type WorkflowAgentID string

// String returns the agent ID as it is on the wire.
func (id WorkflowAgentID) String() string { return string(id) }

// WorkflowPhase is a script-defined workflow phase title. Unknown titles remain raw strings on JSON round-trips.
type WorkflowPhase string

// String returns the phase title as it is on the wire.
func (p WorkflowPhase) String() string { return string(p) }

// BackgroundTaskKind classifies a BackgroundTask on the wire (docs/protocol/protocol.md).
// A value this side does not know keeps its raw string on JSON round-trip and is not Valid.
type BackgroundTaskKind string

const (
	BackgroundTaskKindShell    BackgroundTaskKind = "shell"
	BackgroundTaskKindAgent    BackgroundTaskKind = "agent"
	BackgroundTaskKindMonitor  BackgroundTaskKind = "monitor"
	BackgroundTaskKindWorkflow BackgroundTaskKind = "workflow"
)

// BackgroundTaskKinds lists every known BackgroundTaskKind, in order.
var BackgroundTaskKinds = []BackgroundTaskKind{
	BackgroundTaskKindShell,
	BackgroundTaskKindAgent,
	BackgroundTaskKindMonitor,
	BackgroundTaskKindWorkflow,
}

// Valid reports whether k is one of BackgroundTaskKinds.
func (k BackgroundTaskKind) Valid() bool {
	switch k {
	case BackgroundTaskKindShell, BackgroundTaskKindAgent, BackgroundTaskKindMonitor, BackgroundTaskKindWorkflow:
		return true
	default:
		return false
	}
}

// BackgroundTaskStatus is the terminal outcome of a retained entry in Session.BackgroundEnded()
// (docs/protocol/protocol.md). Running entries leave Status empty; a value this side does not know
// keeps its raw string on JSON round-trip and is not Valid.
type BackgroundTaskStatus string

const (
	BackgroundTaskStatusCompleted BackgroundTaskStatus = "completed"
	BackgroundTaskStatusFailed    BackgroundTaskStatus = "failed"
	BackgroundTaskStatusStopped   BackgroundTaskStatus = "stopped"
	BackgroundTaskStatusKilled    BackgroundTaskStatus = "killed"
	BackgroundTaskStatusEnded     BackgroundTaskStatus = "ended"
)

// BackgroundTaskStatuses lists every known BackgroundTaskStatus, in order.
var BackgroundTaskStatuses = []BackgroundTaskStatus{
	BackgroundTaskStatusCompleted,
	BackgroundTaskStatusFailed,
	BackgroundTaskStatusStopped,
	BackgroundTaskStatusKilled,
	BackgroundTaskStatusEnded,
}

// Valid reports whether s is one of BackgroundTaskStatuses.
func (s BackgroundTaskStatus) Valid() bool {
	switch s {
	case BackgroundTaskStatusCompleted, BackgroundTaskStatusFailed, BackgroundTaskStatusStopped,
		BackgroundTaskStatusKilled, BackgroundTaskStatusEnded:
		return true
	default:
		return false
	}
}

// BackgroundTask is a Bash command, subagent, Monitor or workflow Claude runs in the background (run_in_background).
type BackgroundTask struct {
	ID          BackgroundTaskID   `json:"id"`   // task id from the tool result (e.g. "b85polnoj")
	Kind        BackgroundTaskKind `json:"kind"` // "shell" | "agent" | "monitor" | "workflow"
	Description string             `json:"description,omitempty"`
	Command     string             `json:"command,omitempty"`
	OutputFile  string             `json:"output_file,omitempty"`
	StartedAt   time.Time          `json:"started_at"`
	// ExpiresAt: when a Monitor stops by itself ("expires in 30m"); zero when it does not say.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// RunID: a workflow's run ("wf_…"), the key of its entry in Session.Workflows.
	RunID WorkflowRunID `json:"run_id,omitempty"`
	// Status / EndedAt / ExitCode are set on retained entries in Session.BackgroundEnded(), never on running ones.
	Status   BackgroundTaskStatus `json:"status,omitempty"`
	EndedAt  *time.Time           `json:"ended_at,omitempty"`
	ExitCode *int                 `json:"exit_code,omitempty"`
	// MovedFromForeground: a shell whose foreground command hit Claude Code's timeout and was moved to the background
	// ("Command did not complete within its 120s timeout and was moved to the background"), not one the agent started
	// there or the user backgrounded by hand. A command the turn meant to wait for and could not is the likeliest to
	// hang (a cmp reading stdin, #16418), so the node judges it stalled sooner. Absent from older nodes (false).
	MovedFromForeground bool `json:"moved_from_foreground,omitempty"`
	// Daemon marks a service intended to outlive the turn. It stays visible in session details.
	Daemon bool `json:"daemon,omitempty"`
}

// BlockingBackground yields the running tasks that can keep the turn open.
// Session.Background also includes services that the user can inspect and stop.
func (s *Session) BlockingBackground() iter.Seq[BackgroundTask] {
	return func(yield func(BackgroundTask) bool) {
		for i := range s.Background {
			if !s.Background[i].Daemon && !yield(s.Background[i]) {
				return
			}
		}
	}
}

// BlockingBackgroundCount counts the tasks in BlockingBackground.
func (s *Session) BlockingBackgroundCount() int {
	n := 0
	for range s.BlockingBackground() {
		n++
	}
	return n
}

// WorkflowStatus is the lifecycle state of a workflow run. An unknown value keeps its raw string on JSON round-trips
// and is not Valid.
type WorkflowStatus string

const (
	WorkflowRunning   WorkflowStatus = "running"
	WorkflowCompleted WorkflowStatus = "completed"
	WorkflowFailed    WorkflowStatus = "failed"
	WorkflowKilled    WorkflowStatus = "killed"
	WorkflowStalled   WorkflowStatus = "stalled"
)

// WorkflowStatuses lists every known WorkflowStatus, in order.
var WorkflowStatuses = []WorkflowStatus{
	WorkflowRunning,
	WorkflowCompleted,
	WorkflowFailed,
	WorkflowKilled,
	WorkflowStalled,
}

// Valid reports whether s is one of WorkflowStatuses.
func (s WorkflowStatus) Valid() bool {
	switch s {
	case WorkflowRunning, WorkflowCompleted, WorkflowFailed, WorkflowKilled, WorkflowStalled:
		return true
	default:
		return false
	}
}

// WorkflowAgentStatus is the lifecycle state of one workflow agent. An unknown value keeps its raw string on JSON
// round-trips and is not Valid.
type WorkflowAgentStatus string

const (
	WorkflowAgentRunning WorkflowAgentStatus = "running"
	WorkflowAgentDone    WorkflowAgentStatus = "done"
	WorkflowAgentFailed  WorkflowAgentStatus = "failed"
	WorkflowAgentStopped WorkflowAgentStatus = "stopped"
)

// WorkflowAgentStatuses lists every known WorkflowAgentStatus, in order.
var WorkflowAgentStatuses = []WorkflowAgentStatus{
	WorkflowAgentRunning,
	WorkflowAgentDone,
	WorkflowAgentFailed,
	WorkflowAgentStopped,
}

// Valid reports whether s is one of WorkflowAgentStatuses.
func (s WorkflowAgentStatus) Valid() bool {
	switch s {
	case WorkflowAgentRunning, WorkflowAgentDone, WorkflowAgentFailed, WorkflowAgentStopped:
		return true
	default:
		return false
	}
}

// Workflow is a Claude Code workflow run (the Workflow tool): a script that drives many agents in the background and
// reports back to the session with a task notification when it ends (docs/protocol/agent-states.md "Background workflows").
type Workflow struct {
	TaskID  BackgroundTaskID `json:"task_id"`          // the background task's id, as in Background and the task notification
	RunID   WorkflowRunID    `json:"run_id,omitempty"` // "wf_…": its directory under <session>/subagents/workflows/
	Name    string           `json:"name,omitempty"`   // the script's meta.name ("parity-audit")
	Summary string           `json:"summary,omitempty"`
	// Status is one of the Workflow* values. Running is Status == WorkflowRunning, for clients that only need that.
	Status  WorkflowStatus `json:"status"`
	Running bool           `json:"running"`
	// Phases are the script's phase titles in order; Phase is the one its latest started agent is in, PhaseIndex its
	// 1-based place in Phases (0: not known).
	Phases     []string          `json:"phases,omitempty"`
	Phase      WorkflowPhase     `json:"phase,omitempty"`
	PhaseIndex int               `json:"phase_index,omitempty"`
	PhaseCount int               `json:"phase_count,omitempty"` // len(Phases)
	ToolUseID  WorkflowToolUseID `json:"tool_use_id,omitempty"` // the Workflow call that launched it
	// PhaseStats counts all agents, before Agents is capped, in Phases order then any undeclared phases.
	PhaseStats []WorkflowPhaseStats `json:"phase_stats,omitempty"`
	// AgentsStarted counts the agents it started so far (the total is not known before it ends: scripts fan out as
	// they go), AgentsDone those that returned, AgentsFailed those the journal says failed (not counted as done; absent
	// from older nodes, which counted them as done), AgentsRunning those still at it. Agents stopped when the run ended
	// are none of the three. A retried agent counts once, as its latest attempt: the attempts it replaced are in no
	// count, PhaseStats or Agents (#2323; older nodes counted each, running until the run ended).
	AgentsStarted int       `json:"agents_started"`
	AgentsDone    int       `json:"agents_done"`
	AgentsFailed  int       `json:"agents_failed,omitempty"`
	AgentsRunning int       `json:"agents_running"`
	Tokens        int       `json:"tokens,omitempty"` // sum of each agent's latest usage, not cumulative usage; replaced attempts too
	Calls         int       `json:"calls,omitempty"`  // all agents' tool calls, before Agents is capped; replaced attempts too
	StartedAt     time.Time `json:"started_at"`
	EndedAt       time.Time `json:"ended_at,omitzero"`    // zero while it runs
	UpdatedAt     time.Time `json:"updated_at,omitempty"` // its last sign of life (journal or an agent's transcript)
	Error         string    `json:"error,omitempty"`      // a failed or killed run's error, first line
	// Agents are its agents in the order they started (at most WorkflowAgentsMax, the latest kept); a retried one is
	// listed as its latest attempt, where that attempt started.
	Agents []WorkflowAgent `json:"agents,omitempty"`
}

// WorkflowAgentsMax caps Workflow.Agents.
const WorkflowAgentsMax = 60

// WorkflowPhaseStats counts agents in one phase, as Workflow counts them all. An empty title groups agents whose phase
// is unknown.
type WorkflowPhaseStats struct {
	Title   string `json:"title"`
	Started int    `json:"started"`
	Done    int    `json:"done"`
	Failed  int    `json:"failed,omitempty"`
	Running int    `json:"running"`
}

// WorkflowAgent is one agent of a workflow run. Its transcript reads like a subagent's, as the session SessionID.
type WorkflowAgent struct {
	ID         WorkflowAgentID     `json:"id"`
	SessionID  wireids.SessionID   `json:"session_id"` // "<parent>@<agent id>"
	Label      string              `json:"label,omitempty"`
	Phase      WorkflowPhase       `json:"phase,omitempty"`
	Running    bool                `json:"running"`
	Status     WorkflowAgentStatus `json:"status"` // running | done | failed (the journal says so) | stopped (its run ended before it returned)
	StartedAt  time.Time           `json:"started_at,omitempty"`
	EndedAt    time.Time           `json:"ended_at,omitzero"` // zero while running; last exchange, or the run's end if stopped
	UpdatedAt  time.Time           `json:"updated_at,omitempty"`
	LastText   string              `json:"last_text,omitempty"`
	Model      string              `json:"model,omitempty"`
	LatestTool *WorkflowTool       `json:"latest_tool,omitempty"`
	Tokens     int                 `json:"tokens,omitempty"` // latest usage's input + cache read + cache creation + output
	Calls      int                 `json:"calls,omitempty"`  // tool_use and server_tool_use blocks in its transcript
}

// WorkflowTool is an agent's most recent tool call, retained after its final text arrives. Summary is a short line on
// what it does ("Reading example.go"): the node writes it in Chinese, the hub gives it in the reader's language.
type WorkflowTool struct {
	ID      string `json:"id,omitempty"` // the call's tool_use id: a client keys what it plays for a new call by it
	Name    string `json:"name"`
	Summary string `json:"summary"`
}

// Subagent is an agent the session launched (the Agent tool), with its own transcript.
type Subagent struct {
	ID          string    `json:"id"`         // agent id (agent-<id>.jsonl)
	SessionID   string    `json:"session_id"` // "<parent>@<id>": readable like any session
	Type        string    `json:"type,omitempty"`
	Description string    `json:"description,omitempty"`
	ToolUseID   string    `json:"tool_use_id,omitempty"`
	ParentID    string    `json:"parent_id,omitempty"` // the launching subagent's id; empty: the session (an unlisted one: show at the top)
	Fork        bool      `json:"fork,omitempty"`      // a fork of its launcher's conversation (agentType "fork")
	Running     bool      `json:"running"`
	Background  bool      `json:"background,omitempty"`
	StartedAt   time.Time `json:"started_at,omitempty"`
	// UpdatedAt is when it last wrote a message or a tool result (its file's mtime only before it wrote one): it moves
	// when there is something new to show, not with every line the file gets (#5602).
	UpdatedAt time.Time     `json:"updated_at,omitempty"`
	LastText  string        `json:"last_text,omitempty"`
	Steps     int           `json:"steps,omitempty"`     // tool calls it made
	LastTool  *WorkflowTool `json:"last_tool,omitempty"` // its latest tool call: what it is doing now while it runs
	// Model is the model it ran on, its latest reply's in its own transcript (never <synthetic>), not the one its
	// Agent call asked for (#5030).
	Model string `json:"model,omitempty"`
	// Tokens is its latest reply's context plus output tokens, as a workflow agent's (WorkflowAgent.Tokens).
	Tokens int `json:"tokens,omitempty"`
}
