package sessionlist

import (
	"encoding/json"
	"encoding/json/jsontext"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sessionorigin"
)

// runtimeListID is the JSON tuple clients form from machine_id/session_id when applying delta removals. The tuple is
// unambiguous even if a runtime id contains slashes.
func runtimeListID(mid, sid string) string {
	if plainJSONString(mid) && plainJSONString(sid) {
		return `["` + mid + `","` + sid + `"]` // json.Marshal's bytes, in one allocation rather than four
	}
	b, _ := json.Marshal([2]string{mid, sid})
	return string(b)
}

// ListID is runtimeListID for adapters outside this package: the composite id of one machine's session.
func ListID(mid, sid string) string { return runtimeListID(mid, sid) }

// plainJSONString reports whether json.Marshal writes s between quotes as it is (printable ASCII that is not
// escaped).
func plainJSONString(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return false
		}
	}
	return true
}

// runtimeRowSummary is the bounded transport projection of one session for the paged list. It deliberately excludes
// transcript/task arrays and chat-only configuration. The normal info/items routes remain the source for chat detail.
//
// The type stays unexported: its JSON field shape is the wire contract, and the exported RuntimeSummary constructor
// returns it for adapters to marshal and read the promoted Session fields through.
type runtimeRowSummary struct {
	proto.Session
	PaneSource       string `json:"pane_source"`
	Waiting          bool   `json:"waiting"`
	BackgroundCount  int    `json:"background_count,omitempty"`
	RunningSubagents int    `json:"running_subagents,omitempty"`
	RunningWorkflows int    `json:"running_workflows,omitempty"`
	// Independent count: background_count is the legacy raw count and can include workflows.
	BackgroundTasksCount int             `json:"background_tasks_count"`
	WorkflowProgress     *proto.Workflow `json:"workflow_progress,omitempty"`
}

// RuntimeRowSummary is the exported name adapters use to name the summary projection (for example a typed slice in
// a wire fixture). The record stays the unexported runtimeRowSummary so the package's exported-record ratchet is
// unchanged; the alias adds no field record.
type RuntimeRowSummary = runtimeRowSummary

// runtimeListFields joins two encoded objects. Embedding proto.Session in a wrapper directly would promote its
// compatibility MarshalJSON and hide all sibling fields. Both objects here are produced by our own JSON encoders.
func runtimeListFields(session json.RawMessage, fields any) json.RawMessage {
	extra, _ := json.Marshal(fields)
	out := make([]byte, 0, len(session)+len(extra))
	out = append(out, session[:len(session)-1]...)
	out = append(out, ',')
	out = append(out, extra[1:]...)
	return out
}

// ListFields is runtimeListFields for adapters that encode a row and add the list-only sibling fields.
func ListFields(session json.RawMessage, fields any) json.RawMessage {
	return runtimeListFields(session, fields)
}

func (s runtimeRowSummary) MarshalJSON() ([]byte, error) {
	raw, err := json.Marshal(s.Session)
	if err != nil {
		return nil, err
	}
	return runtimeListFields(raw, struct {
		PaneSource           string          `json:"pane_source"`
		Waiting              bool            `json:"waiting"`
		BackgroundCount      int             `json:"background_count,omitempty"`
		RunningSubagents     int             `json:"running_subagents,omitempty"`
		RunningWorkflows     int             `json:"running_workflows,omitempty"`
		BackgroundTasksCount int             `json:"background_tasks_count"`
		WorkflowProgress     *proto.Workflow `json:"workflow_progress,omitempty"`
	}{s.PaneSource, s.Waiting, s.BackgroundCount, s.RunningSubagents, s.RunningWorkflows, s.BackgroundTasksCount, s.WorkflowProgress}), nil
}

// MarshalJSONTo shadows the promoted (*proto.Session).MarshalJSONTo, which encoding/json prefers for an addressable
// summary (a pointer, a slice element) and which would drop the fields beside the session.
func (s *runtimeRowSummary) MarshalJSONTo(enc *jsontext.Encoder) error {
	b, err := s.MarshalJSON()
	if err != nil {
		return err
	}
	return enc.WriteValue(b)
}

// RuntimeSummary projects one complete session row into the bounded list summary the paged API encodes. It is the
// same projection the hub root used before the rules converged here; the JSON output is byte for byte unchanged.
func RuntimeSummary(s proto.Session) runtimeRowSummary {
	out := proto.Session{
		Manager: s.Manager, MachineID: s.MachineID, SessionID: s.SessionID,
		Title: proto.BoundedListText(s.Title, proto.TitleMax), Cwd: s.Cwd, WorkspaceCwd: s.WorkspaceCwd, RepoRoot: s.RepoRoot, Worktree: s.Worktree, Branch: s.Branch,
		Status: s.Status, State: s.State, UpdatedAt: s.UpdatedAt, StateSince: s.StateSince, SeenAt: s.SeenAt,
		LastText: proto.BoundedListText(s.LastText, 180), Activity: proto.BoundedListText(s.Activity, 120), ActivityAt: s.ActivityAt,
		AwaitsReply: s.AwaitsReply, BackgroundWorking: s.BackgroundWorking, BackgroundWaiting: s.BackgroundWaiting, BackgroundStalledSince: s.BackgroundStalledSince,
		ForegroundStalledSince: s.ForegroundStalledSince,
		Agent:                  s.Agent, AgentLabel: s.AgentLabel, AgentName: s.AgentName, AgentSurface: s.AgentSurface,
		SourceKind: s.SourceKind, SourceThreadID: s.SourceThreadID, SourceInstanceID: s.SourceInstanceID,
		ParentThreadID: s.ParentThreadID, ParentSessionID: s.ParentSessionID, RootSessionID: s.RootSessionID, IsSubagent: s.IsSubagent,
		Capabilities: s.Capabilities, Attached: s.Attached, CanFork: s.CanFork, BypassPending: s.BypassPending, AutoDegraded: s.AutoDegraded,
		SpaceKind: s.SpaceKind, SpaceID: s.SpaceID, SpaceName: s.SpaceName, SpaceIndex: s.SpaceIndex, SpaceRole: s.SpaceRole,
		ParentSpaceID: s.ParentSpaceID, SlotID: s.SlotID, SlotName: s.SlotName, SlotIndex: s.SlotIndex, PaneIndex: s.PaneIndex,
		WorkspaceID: s.WorkspaceID, TabID: s.TabID, PaneID: s.PaneID,
		Assistant: s.Assistant, Archived: s.Archived, ArchiveChangedAt: s.ArchiveChangedAt, Space: s.Space, ModelPick: s.ModelPick,
		Starting: s.Starting, StartError: proto.BoundedListText(s.StartError, proto.ListStartErrorLimit(s)), StartedByPersona: s.StartedByPersona,
		StartErrorCode: s.StartErrorCode, StartErrorArgs: s.StartErrorArgs,
		ReadOnlyReason: proto.BoundedListText(s.ReadOnlyReason, 180), Origin: s.Origin, OriginRef: s.OriginRef, OpenedBy: s.OpenedBy,
		TurnError: proto.BoundedListText(s.TurnError, 180), TurnErrorKind: s.TurnErrorKind, TurnErrorCode: s.TurnErrorCode,
		TurnErrorResetsAt: s.TurnErrorResetsAt, TurnErrorResumes: s.TurnErrorResumes,
		PendingInteractions: s.PendingInteractions, UnseenResult: s.UnseenResult, Rev: s.Rev, Quiet: s.Quiet,
		Model: s.Model, RequestedModel: s.RequestedModel, Effort: s.Effort, PendingEffort: s.PendingEffort, EffortChangeFailed: s.EffortChangeFailed,
		ContextTokens: s.ContextTokens, ContextWindow: s.ContextWindow,
		ContextRestartRecommended: s.ContextRestartRecommended,
		Hierarchy:                 s.Hierarchy, // folded_under, children, started_at: the child cards and the parent's state (#5120)
	}
	// Complete session rows carry context_breakdown, context_sample_at, and output_tokens for usage detail.
	// Summary rows still carry prompt_cache because a list refresh can update a chat's cache warning.
	if h := out.Hierarchy; h != nil && (len(h.BackgroundEnded) != 0 || h.ContextBreakdown != nil || !h.ContextSampleAt.IsZero() || h.OutputTokens != 0) {
		hierarchy := *h
		hierarchy.BackgroundEnded = nil
		hierarchy.ContextBreakdown = nil
		hierarchy.ContextSampleAt = time.Time{}
		hierarchy.OutputTokens = 0
		out.Hierarchy = &hierarchy
	}
	out.SetPendingChanges(nil, s.PendingModelValue())
	if s.Work != nil {
		out.Work = &proto.WorkState{Phase: s.Work.Phase, On: s.Work.On, Line: proto.BoundedListText(s.Work.Line, 180),
			Running: s.Work.Running, NeedsYou: s.Work.NeedsYou, Failed: s.Work.Failed, DoneRecent: s.Work.DoneRecent,
			Wait: proto.BoundedListText(s.Work.Wait, 180), Then: proto.BoundedListText(s.Work.Then, 180), WakeAt: s.Work.WakeAt, ResetsAt: s.Work.ResetsAt,
			Attempts: s.Work.Attempts, Max: s.Work.Max, Deferred: s.Work.Deferred, JustFinished: s.Work.JustFinished, Agent: s.Work.Agent}
		if c := s.Work.Closeout; c != nil { // the row's part of it: where it stands, not the account of what it did
			out.Work.Closeout = &proto.Closeout{Status: c.Status, Merged: c.Merged, Deployed: c.Deployed,
				Waiting: proto.BoundedListText(c.Waiting, 180), Missing: proto.BoundedListText(c.Missing, 180), Checked: c.Checked}
		}
	}
	if s.Todo != nil {
		out.Todo = &proto.TodoRef{ID: s.Todo.ID, Title: proto.BoundedListText(s.Todo.Title, 256)}
	}
	if done := s.CompletedTodo(); done != nil {
		out.SetCompletedTodo(&proto.TodoRef{ID: done.ID, Title: proto.BoundedListText(done.Title, 256)})
	}
	if s.Plan != nil {
		cp := *s.Plan
		cp.Current = proto.BoundedListText(cp.Current, 180)
		cp.Items = proto.SanitizePlanSteps(s.Plan.Items)
		out.Plan = &cp
	}
	if s.Goal != nil {
		cp := *s.Goal
		cp.Objective = proto.BoundedListText(cp.Objective, 180)
		cp.Reason = proto.BoundedListText(cp.Reason, 180)
		out.Goal = &cp
	}
	if s.Loop != nil {
		cp := *s.Loop
		cp.Prompt = ""
		cp.Reason = proto.BoundedListText(cp.Reason, 120)
		out.Loop = &cp
	}
	out.Host = s.Host
	row := runtimeRowSummary{Session: out, PaneSource: sessionorigin.Of(s)}
	for _, sub := range s.Subagents {
		if sub.Running {
			row.RunningSubagents++
		}
	}
	for task := range s.BlockingBackground() {
		row.BackgroundCount++
		// Legacy runtimes can report only a background entry for a workflow or subagent.
		switch task.Kind {
		case proto.BackgroundTaskKindWorkflow:
			if len(s.Workflows) == 0 {
				row.RunningWorkflows++
			}
		case proto.BackgroundTaskKindAgent:
			if len(s.Subagents) == 0 {
				row.RunningSubagents++
			}
		default:
			row.BackgroundTasksCount++
		}
	}
	for _, flow := range s.Workflows {
		if flow.Running {
			row.RunningWorkflows++
			if row.WorkflowProgress == nil {
				// A single bounded projection, newest running run first: no agent, phase or tool arrays.
				row.WorkflowProgress = &proto.Workflow{
					TaskID: flow.TaskID, Name: proto.BoundedListText(flow.Name, 256), Summary: proto.BoundedListText(flow.Summary, 180),
					Status: flow.Status, Running: true, Phase: proto.WorkflowPhase(proto.BoundedListText(flow.Phase.String(), 120)),
					PhaseIndex: flow.PhaseIndex, PhaseCount: flow.PhaseCount,
					AgentsStarted: flow.AgentsStarted, AgentsDone: flow.AgentsDone, AgentsRunning: flow.AgentsRunning,
					StartedAt: flow.StartedAt,
				}
				if row.WorkflowProgress.PhaseCount == 0 {
					row.WorkflowProgress.PhaseCount = len(flow.Phases)
				}
			}
		}
	}
	row.Waiting = s.Loop != nil || row.BackgroundCount > 0 || row.RunningSubagents > 0 || row.RunningWorkflows > 0 ||
		(s.Work != nil && s.Work.Phase == "blocked" && s.Work.On != "user" &&
			(!s.Work.WakeAt.IsZero() || (s.Work.On == "external" && s.Work.Wait == "" && s.Work.Agent == nil)))
	return row
}
