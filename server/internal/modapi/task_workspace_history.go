package modapi

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type WorkspaceHistoryPhase = assistantwire.CoreTaskPhase

const (
	WorkspaceHistoryDone      = assistantwire.CoreTaskPhaseDone
	WorkspaceHistoryCancelled = assistantwire.CoreTaskPhaseCancelled
)

// WorkspaceHistoryQuery selects a page of closed tasks, including children folded on the board.
type WorkspaceHistoryQuery struct {
	Status       WorkspaceHistoryPhase
	Direction    WorkspaceDirectionID
	Repositories []WorkspaceRepositoryID
	Search       string
	Limit        int
	After        WorkspaceHistoryPosition
}

// WorkspaceHistoryPosition identifies the last row of a previous page. An empty ID starts a new read.
type WorkspaceHistoryPosition struct {
	UpdatedAt time.Time
	ID        WorkspaceTaskID
}

// WorkspaceHistoryItem has the effective direction and direct parent of a closed task.
type WorkspaceHistoryItem struct {
	ID             WorkspaceTaskID         `json:"id"`
	Title          assistantwire.TaskTitle `json:"title"`
	Phase          WorkspaceHistoryPhase   `json:"phase"`
	UpdatedAt      time.Time               `json:"updated_at"`
	DirectionID    WorkspaceDirectionID    `json:"direction_id"`
	DirectionLabel string                  `json:"direction_label"`
	PartOf         WorkspaceTaskID         `json:"part_of"`
	ParentTitle    string                  `json:"parent_title"`
}

// WorkspaceHistoryPage counts all matching tasks across pages.
type WorkspaceHistoryPage struct {
	Items      []WorkspaceHistoryItem `json:"items"`
	TotalCount int                    `json:"total_count"`
	NextCursor string                 `json:"next_cursor,omitempty"`
}
