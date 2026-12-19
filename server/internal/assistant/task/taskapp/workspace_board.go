package taskapp

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func WorkspaceBoardFilter(query modapi.WorkspaceBoardQuery) func(modapi.WorkspaceDirectionID, []repositorywire.TaskRepository) bool {
	selected := WorkspaceRepositorySet(query.Repository, query.Repositories)
	return func(direction modapi.WorkspaceDirectionID, repos []repositorywire.TaskRepository) bool {
		return (query.Direction == "" || query.Direction == direction) && WorkspaceRepositoryMatches(repos, selected)
	}
}

// WorkspaceRepositorySet combines the board's single and repeated repository selections.
func WorkspaceRepositorySet(primary modapi.WorkspaceRepositoryID, repositories []modapi.WorkspaceRepositoryID) map[modapi.WorkspaceRepositoryID]struct{} {
	selected := make(map[modapi.WorkspaceRepositoryID]struct{}, len(repositories)+1)
	if primary != "" {
		selected[primary] = struct{}{}
	}
	for _, id := range repositories {
		if id != "" {
			selected[id] = struct{}{}
		}
	}
	return selected
}

// WorkspaceRepositoryMatches reports whether a task has any of the selected repository bindings.
func WorkspaceRepositoryMatches(repos []repositorywire.TaskRepository, selected map[modapi.WorkspaceRepositoryID]struct{}) bool {
	return len(selected) == 0 || slices.ContainsFunc(repos, func(repo repositorywire.TaskRepository) bool {
		_, matched := selected[modapi.WorkspaceRepositoryID(repo.RepoID)]
		return matched
	})
}

// WorkspaceRepositoryLabel is the display label used by the board's repository groups.
func WorkspaceRepositoryLabel(repo repositorywire.TaskRepository) string {
	return cmp.Or(repo.SourceSnapshot.Identity.Path, repo.DirectoryAlias, repo.RepoID)
}

// WorkspaceBoardProgressAt counts only activity from unreleased links. A parked interaction
// can keep a released session in the projection even after it stopped working on this task.
func WorkspaceBoardProgressAt(f *projection.Facts, reported time.Time, hasResponsibleNotes bool) time.Time {
	last := reported
	for _, session := range f.Sessions {
		if strings.TrimSpace(session.Activity) == "" && strings.TrimSpace(session.LastText) == "" {
			continue
		}
		if !slices.ContainsFunc(f.Agents, func(agent projection.Agent) bool {
			return agent.MachineID == session.MachineID && agent.SessionID == session.SessionID && agent.ReleasedAt == nil
		}) {
			continue
		}
		at := cmp.Or(session.UpdatedAt, session.StateSince)
		if session.ActivityAt != nil {
			at = *session.ActivityAt
		}
		if at.After(last) {
			last = at
		}
	}
	if last.IsZero() && hasResponsibleNotes {
		last = f.UpdatedAt
	}
	return cmp.Or(last, f.CreatedAt)
}
