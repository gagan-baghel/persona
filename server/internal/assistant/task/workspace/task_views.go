package workspace

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/todo/conflict"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// DecisionGroups attaches the exact ask round from the grouping snapshot to each task in group order.
func DecisionGroups(grouped assistantwire.TodoDecisionGroupsResponse, asks map[wireids.TodoID]assistantwire.TodoDecisionAsk) assistantwire.WorkspaceDecisionGroups {
	out := assistantwire.WorkspaceDecisionGroups{Groups: make([]assistantwire.WorkspaceDecisionGroup, 0, len(grouped.Groups)), TotalPending: grouped.TotalPending}
	for _, g := range grouped.Groups {
		items := make([]assistantwire.WorkspacePendingDecision, 0, len(g.TodoIds))
		for _, id := range g.TodoIds {
			ask := asks[id]
			items = append(items, assistantwire.WorkspacePendingDecision{
				TaskID: assistantwire.TaskID(id), AskID: assistantwire.TodoAskID(projection.DecisionAskID(ask.AskedAt)),
				AskedAt: ask.AskedAt, Ask: ask,
			})
		}
		out.Groups = append(out.Groups, assistantwire.WorkspaceDecisionGroup{
			Key: g.Key, CauseKind: g.CauseKind, Label: g.Label, URL: g.URL, Items: items, Count: g.Count,
		})
	}
	return out
}

// WriteConflicts keeps the detector's order and includes both sides of a task's conflicts.
// An empty task selects every pair.
func WriteConflicts(task assistantwire.TaskID, pairs []conflict.PairConflict) assistantwire.WorkspaceWriteConflicts {
	id := strings.TrimSpace(task.String())
	out := assistantwire.WorkspaceWriteConflicts{Conflicts: make([]assistantwire.WorkspaceWriteConflict, 0, len(pairs))}
	for _, pair := range pairs {
		if id != "" && pair.TodoA != id && pair.TodoB != id {
			continue
		}
		out.Conflicts = append(out.Conflicts, assistantwire.WorkspaceWriteConflict{
			TaskA: assistantwire.TaskID(pair.TodoA), TaskB: assistantwire.TaskID(pair.TodoB), RepoKey: pair.RepoKey,
			Layer: assistantwire.WorkspaceConflictLayer(pair.Layer), Action: assistantwire.WorkspaceConflictAction(pair.Action),
			StaticOverlaps: pair.StaticOverlaps, RuntimeFiles: pair.RuntimeFiles,
		})
	}
	return out
}
