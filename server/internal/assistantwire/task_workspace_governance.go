package assistantwire

import (
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

// WorkspacePendingDecision carries the exact round shown in a Task Workspace group.
type WorkspacePendingDecision struct {
	TaskID  TaskID          `json:"task_id"`
	AskID   TodoAskID       `json:"ask_id"`
	AskedAt time.Time       `json:"asked_at"`
	Ask     TodoDecisionAsk `json:"ask"`
}

type WorkspaceDecisionGroup struct {
	Key       string                     `json:"key"`
	CauseKind TodoDecisionCauseKind      `json:"cause_kind"`
	Label     string                     `json:"label"`
	URL       string                     `json:"url,omitempty"`
	Items     []WorkspacePendingDecision `json:"items"`
	Count     int                        `json:"count"`
}

type WorkspaceDecisionGroups struct {
	Groups       []WorkspaceDecisionGroup `json:"groups"`
	TotalPending int                      `json:"total_pending"`
}

// WorkspaceDecisionAnswer requires both the ID and the RFC3339 timestamp of the ask that the owner saw.
type WorkspaceDecisionAnswer struct {
	TaskID          TaskID    `json:"task_id"`
	ExpectedAskID   TodoAskID `json:"expected_ask_id"`
	ExpectedAskedAt string    `json:"expected_asked_at"`
	Option          string    `json:"option,omitempty"`
	Reply           string    `json:"reply,omitempty"`
}

type WorkspaceDecisionBatch struct {
	Items []WorkspaceDecisionAnswer `json:"items"`
}

type WorkspaceDecisionErrorCode string

const (
	WorkspaceDecisionFenceRequired WorkspaceDecisionErrorCode = "ask_fence_required"
	WorkspaceDecisionAskStale      WorkspaceDecisionErrorCode = "ask_stale"
	WorkspaceDecisionSendInDoubt   WorkspaceDecisionErrorCode = CodeSendInDoubt
)

type WorkspaceDecisionFailure struct {
	Status  int                        `json:"status"`
	Code    WorkspaceDecisionErrorCode `json:"code,omitempty"`
	Message string                     `json:"message"`
}

type WorkspaceDecisionResult struct {
	TaskID TaskID                    `json:"task_id"`
	OK     bool                      `json:"ok"`
	Error  *WorkspaceDecisionFailure `json:"error,omitempty"`
}

type WorkspaceDecisionReceipt struct {
	Results   []WorkspaceDecisionResult `json:"results"`
	Succeeded int                       `json:"succeeded"`
	Failed    int                       `json:"failed"`
}

// WorkspaceReorganizeRequest moves entries in the existing task hierarchy.
// Omit a destination to keep it. An empty destination clears it.
type WorkspaceReorganizeRequest struct {
	IDs                 []TaskID                `json:"ids"`
	PartOf              *TaskID                 `json:"part_of,omitempty"`
	DirectionID         *wireids.ConversationID `json:"direction_id,omitempty"`
	IncludeChildren     bool                    `json:"include_children,omitempty"`
	TransferSupervision bool                    `json:"transfer_supervision,omitempty"`
}

type WorkspaceReorganizedTask struct {
	ID          TaskID                 `json:"id"`
	Title       TaskTitle              `json:"title"`
	PartOf      TaskID                 `json:"part_of"`
	DirectionID wireids.ConversationID `json:"direction_id"`
}

type WorkspaceReorganizeResult struct {
	Updated        []WorkspaceReorganizedTask `json:"updated"`
	TransferredIDs []TaskID                   `json:"transferred_ids,omitempty"`
}

type WorkspaceRetitledTask struct {
	ID       TaskID    `json:"id"`
	OldTitle TaskTitle `json:"old_title"`
	NewTitle TaskTitle `json:"new_title"`
}

type WorkspaceRetitleResult struct {
	DryRun bool                    `json:"dry_run"`
	Todos  []WorkspaceRetitledTask `json:"todos"`
}
