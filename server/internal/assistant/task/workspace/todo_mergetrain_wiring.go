package workspace

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/todo/mergetrain"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// MergeTrainTask is an open to-do with an observed PR, as the merge train reads it (the root's mergeTrainTodo answers
// it).
type MergeTrainTask interface {
	ID() string
	// Entries are the to-do's open PRs as merge train entries, less those whose PR key excluded holds.
	Entries(excluded map[string]bool) []mergetrain.Entry
}

// ProjectMergeTrain is the merge train's queues over the open to-dos' open PRs, less those a to-do links in a role
// other than delivery.
func (c *Component) ProjectMergeTrain(ctx context.Context) (mergetrain.Snapshot, error) {
	if _, err := c.host.LoadTodoInventory(ctx); err != nil {
		return mergetrain.Snapshot{}, err
	}

	todos := c.host.MergeTrainTasks()

	ids := make([]string, 0, len(todos))
	for _, todo := range todos {
		ids = append(ids, todo.ID())
	}
	exclusions, err := c.host.PRExclusions(ctx, ids)
	if err != nil {
		return mergetrain.Snapshot{}, err
	}
	var entries []mergetrain.Entry
	for _, todo := range todos {
		entries = append(entries, todo.Entries(exclusions[todo.ID()])...)
	}
	return mergetrain.Project(entries), nil
}

func mergeTrainItemView(e mergetrain.Entry, pos int) assistantwire.MergeTrainQueueItem {
	policy := assistantwire.MergeTrainHumanReviewRequired
	if e.Approved {
		policy = assistantwire.MergeTrainApproved
	}
	return assistantwire.MergeTrainQueueItem{
		TodoID:    assistantwire.TaskID(e.TodoID),
		PRNumber:  e.PRNumber,
		PRURL:     e.PRURL,
		State:     assistantwire.MergeTrainState(e.State),
		Policy:    policy,
		Approved:  e.Approved,
		Position:  pos,
		Conflicts: e.Conflicts,
		HeadOID:   assistantwire.MergeTrainHeadOID(e.HeadOID),
		CheckedAt: e.CheckedAt,
	}
}

// MergeTrainSnapshotResponse is snap as the merge train's view answers it, without the to-dos hidden holds.
func MergeTrainSnapshotResponse(snap mergetrain.Snapshot, hidden map[string]bool) assistantwire.MergeTrainSnapshot {
	resp := assistantwire.MergeTrainSnapshot{
		Repos:  make([]assistantwire.MergeTrainRepoQueue, 0, len(snap.Repos)),
		ByTodo: make(map[assistantwire.TaskID]assistantwire.MergeTrainTodoBadge),
	}
	addBadge := func(todoID assistantwire.TaskID, next assistantwire.MergeTrainTodoBadge) {
		current, exists := resp.ByTodo[todoID]
		if !exists || next.Position < current.Position {
			resp.ByTodo[todoID] = next
		}
	}
	for _, rs := range snap.Repos {
		rv := assistantwire.MergeTrainRepoQueue{
			RepoKey: rs.RepoKey,
			Queue:   make([]assistantwire.MergeTrainQueueItem, 0, len(rs.Queue)),
		}
		if rs.Head != nil && !hidden[rs.Head.TodoID] {
			item := mergeTrainItemView(*rs.Head, 1)
			rv.Head = &item
			addBadge(item.TodoID, assistantwire.MergeTrainTodoBadge{
				RepoKey:  rs.RepoKey,
				Position: 1,
				State:    item.State,
			})
		}
		basePos := 1
		if rs.Head != nil {
			basePos = 2
		}
		for i, e := range rs.Queue {
			if hidden[e.TodoID] {
				continue
			}
			pos := basePos + i
			aheadURL := ""
			if i == 0 {
				if rs.Head != nil && !hidden[rs.Head.TodoID] {
					aheadURL = rs.Head.PRURL
				}
			} else if !hidden[rs.Queue[i-1].TodoID] {
				aheadURL = rs.Queue[i-1].PRURL
			}
			item := mergeTrainItemView(e, pos)
			rv.Queue = append(rv.Queue, item)
			addBadge(item.TodoID, assistantwire.MergeTrainTodoBadge{
				RepoKey:    rs.RepoKey,
				Position:   pos,
				AheadPRURL: aheadURL,
				State:      item.State,
			})
		}
		if rv.Head != nil || len(rv.Queue) > 0 {
			resp.Repos = append(resp.Repos, rv)
		}
	}
	return resp
}

// MergeTrainRoutes serves the legacy queue view using observed forge facts.
func (c *Component) MergeTrainRoutes() {
	c.host.Handle("GET /api/v1/todos/mergetrain", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		snap, err := c.ProjectMergeTrain(ctx)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, err)
			return
		}
		var hidden map[string]bool
		if r.Header.Get(assistantwire.RoleHeader) == roleExtension {
			if err := c.host.EnsureTodosLoaded(ctx); err != nil {
				apierr.Write(w, http.StatusServiceUnavailable, c.host.TodosUnavailable())
				return
			}
			var ids []string
			for _, rs := range snap.Repos {
				if rs.Head != nil {
					ids = append(ids, rs.Head.TodoID)
				}
				for _, e := range rs.Queue {
					ids = append(ids, e.TodoID)
				}
			}
			if len(ids) > 0 {
				hidden = c.host.TodosHidden(ctx, ids, nil)
			}
		}
		apierr.WriteJSON(w, MergeTrainSnapshotResponse(snap, hidden))
	})
}
