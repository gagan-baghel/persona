package assistantwire

import "github.com/nwverse/persona/server/internal/wireids"

const (
	CapabilityTaskInbox = "tasks_inbox_v1"

	RouteTaskLinkInbox    = "POST /api/v1/tasks/{id}/inbox-items"
	RouteTaskUnlinkInbox  = "DELETE /api/v1/tasks/{id}/inbox-items/{inbox_id}"
	RouteTaskConfirmInbox = "POST /api/v1/tasks/{id}/inbox-items/{inbox_id}/confirm"
	RouteTaskRebindInbox  = "POST /api/v1/tasks/{id}/inbox-items/{inbox_id}/rebind"
	RouteTaskUndoInbox    = "POST /api/v1/tasks/{id}/inbox-items/undo"
	RouteTaskFromInbox    = "POST /api/v1/tasks/from-inbox"
	RouteTaskBindInbox    = "POST /api/v1/tasks/{id}/inbox-entity-binding"
)

// TaskInboxRoutes are owner commands for Inbox context in the Task Kernel.
var TaskInboxRoutes = []string{
	RouteTaskLinkInbox, RouteTaskUnlinkInbox, RouteTaskConfirmInbox, RouteTaskRebindInbox,
	RouteTaskUndoInbox, RouteTaskFromInbox, RouteTaskBindInbox,
}

type TaskInboxVersion string
type TaskInboxArchiveID string

type TaskInboxSelection struct {
	ID      ExternalInboxItemID `json:"id"`
	Version TaskInboxVersion    `json:"version,omitempty"`
}

type TaskInboxLinkInput struct {
	Items       []TaskInboxSelection `json:"items"`
	MarkDone    bool                 `json:"mark_done,omitempty"`
	ForwardOnce bool                 `json:"forward_once,omitempty"`
}

type TaskFromInboxInput struct {
	Items       []TaskInboxSelection   `json:"items"`
	Title       TaskTitle              `json:"title,omitempty"`
	Notes       string                 `json:"notes,omitempty"`
	DirectionID wireids.ConversationID `json:"direction_id,omitempty"`
	PartOf      TaskID                 `json:"part_of,omitempty"`
	MarkDone    bool                   `json:"mark_done,omitempty"`
	BindEntity  *ExternalRef           `json:"bind_entity,omitempty"`
}

type TaskInboxBindingInput struct {
	ExternalRef ExternalRef    `json:"external_ref"`
	Policy      ExternalPolicy `json:"policy,omitempty"`
	Label       string         `json:"label,omitempty"`
	Detail      string         `json:"detail,omitempty"`
}

type TaskInboxArchive struct {
	TaskInboxSelection
	ArchiveID TaskInboxArchiveID `json:"archive_id"`
}

type TaskInboxUndo struct {
	Items []TaskInboxArchive `json:"items"`
}

type TaskInboxRebindInput struct {
	ToTaskID TaskID `json:"to_task_id"`
}

// TaskInboxFiling reports the Inbox changes after the task links have committed.
type TaskInboxFiling struct {
	Changed []ExternalInboxItemID `json:"changed,omitempty"`
	Skipped []ExternalInboxItemID `json:"skipped,omitempty"`
	Failed  []ExternalInboxItemID `json:"failed,omitempty"`
	Undo    *TaskInboxUndo        `json:"undo,omitempty"`
}

type TaskInboxLinkReply struct {
	Links            []TaskLinkRecord      `json:"links"`
	ForwardScheduled []ExternalInboxItemID `json:"forward_scheduled,omitempty"`
	TaskInboxFiling
}

type TaskFromInboxReply struct {
	Task    TaskWritten      `json:"task"`
	Links   []TaskLinkRecord `json:"links"`
	Binding *ExternalBinding `json:"binding,omitempty"`
	TaskInboxFiling
}

type TaskInboxBindingReply struct {
	Binding ExternalBinding `json:"binding"`
	Link    TaskLinkRecord  `json:"link"`
}
