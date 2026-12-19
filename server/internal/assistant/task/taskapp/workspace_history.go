package taskapp

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

// PageWorkspaceHistory filters and pages the board's closed-task membership before folding.
func PageWorkspaceHistory(query modapi.WorkspaceHistoryQuery, rows iter.Seq2[modapi.WorkspaceHistoryItem, []repositorywire.TaskRepository]) (modapi.WorkspaceHistoryPage, bool) {
	page := modapi.WorkspaceHistoryPage{Items: make([]modapi.WorkspaceHistoryItem, 0, query.Limit)}
	selectedRepos := WorkspaceRepositorySet("", query.Repositories)
	direction := query.Direction
	if direction == "__uncategorized__" {
		direction = ""
	}
	search := strings.ToLower(query.Search)
	for row, repos := range rows {
		if row.Phase != query.Status || (query.Direction != "" && row.DirectionID != direction) ||
			!WorkspaceRepositoryMatches(repos, selectedRepos) || (search != "" && !workspaceHistoryMatchesText(row, repos, search)) {
			continue
		}
		page.TotalCount++
		if query.After.ID == "" || compareWorkspaceHistory(row, query.After.UpdatedAt, query.After.ID) > 0 {
			page.Items = append(page.Items, row)
		}
	}
	slices.SortFunc(page.Items, func(a, b modapi.WorkspaceHistoryItem) int {
		return compareWorkspaceHistory(a, b.UpdatedAt, b.ID)
	})
	more := len(page.Items) > query.Limit
	if more {
		page.Items = page.Items[:query.Limit]
	}
	return page, more
}

func compareWorkspaceHistory(row modapi.WorkspaceHistoryItem, at time.Time, id modapi.WorkspaceTaskID) int {
	return cmp.Or(at.Compare(row.UpdatedAt), cmp.Compare(row.ID, id))
}

func workspaceHistoryMatchesText(row modapi.WorkspaceHistoryItem, repos []repositorywire.TaskRepository, search string) bool {
	return strings.Contains(strings.ToLower(string(row.Title)), search) ||
		strings.Contains(strings.ToLower(row.ParentTitle), search) ||
		strings.Contains(strings.ToLower(row.DirectionLabel), search) ||
		slices.ContainsFunc(repos, func(repo repositorywire.TaskRepository) bool {
			return strings.Contains(strings.ToLower(WorkspaceRepositoryLabel(repo)), search)
		})
}
