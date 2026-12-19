package taskapp_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func TestPageWorkspaceHistoryUsesCursorPosition(t *testing.T) {
	at := time.Date(2026, 12, 4, 3, 0, 0, 1, time.UTC)
	rows := func(yield func(modapi.WorkspaceHistoryItem, []repositorywire.TaskRepository) bool) {
		for _, row := range []modapi.WorkspaceHistoryItem{
			{ID: "todo_older", UpdatedAt: at.Add(-time.Nanosecond)},
			{ID: "todo_c", UpdatedAt: at},
			{ID: "todo_latest", UpdatedAt: at.Add(time.Nanosecond)},
			{ID: "todo_a", UpdatedAt: at},
		} {
			row.Phase = modapi.WorkspaceHistoryDone
			if !yield(row, nil) {
				return
			}
		}
	}
	query := modapi.WorkspaceHistoryQuery{Status: modapi.WorkspaceHistoryDone, Limit: 1,
		After: modapi.WorkspaceHistoryPosition{ID: "todo_b", UpdatedAt: at}}
	page, more := taskapp.PageWorkspaceHistory(query, rows)
	if page.TotalCount != 4 || len(page.Items) != 1 || page.Items[0].ID != "todo_c" || !more {
		t.Fatalf("history after a removed row = %+v, more = %v", page, more)
	}
	query.After = modapi.WorkspaceHistoryPosition{ID: "todo_older", UpdatedAt: at.Add(-time.Nanosecond)}
	page, more = taskapp.PageWorkspaceHistory(query, rows)
	if page.TotalCount != 4 || page.Items == nil || len(page.Items) != 0 || more {
		t.Fatalf("history past the last row = %+v, more = %v", page, more)
	}
}
