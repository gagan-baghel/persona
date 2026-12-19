package assistantwire

// WorkspaceTraceNode names a task timeline or a cause the timeline refers to.
// A node without a loaded timeline omits events.
type WorkspaceTraceNode struct {
	TaskCauseRef
	Events []TaskLifecycleEvent `json:"events,omitzero"`
}

// WorkspaceTraceEdge runs from Cause to the event in TaskID's timeline at EventIndex.
type WorkspaceTraceEdge struct {
	Cause      TaskCauseRef `json:"cause"`
	TaskID     TaskID       `json:"task_id"`
	EventIndex int          `json:"event_index"`
}

type WorkspaceTaskTrace struct {
	TaskID    TaskID               `json:"task_id"`
	Manager   TaskManagerID        `json:"manager"`
	Nodes     []WorkspaceTraceNode `json:"nodes"`
	Edges     []WorkspaceTraceEdge `json:"edges"`
	Truncated bool                 `json:"truncated,omitempty"`
}
