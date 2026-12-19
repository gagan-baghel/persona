package taskworkspace

import (
	"context"

	"github.com/nwverse/persona/server/internal/modapi"
)

const maxTraceDepth = 8

func traceTask(ctx context.Context, id modapi.WorkspaceTaskID,
	read func(context.Context, modapi.WorkspaceTaskID) (modapi.WorkspaceTaskTimeline, bool, error),
) (modapi.WorkspaceTaskTrace, error) {
	root := modapi.WorkspaceTaskCauseRef{Kind: modapi.WorkspaceTaskCauseTask, ID: modapi.WorkspaceTaskCauseID(id)}
	out := modapi.WorkspaceTaskTrace{
		TaskID: id,
		Nodes:  []modapi.WorkspaceTraceNode{{TaskCauseRef: root}},
		Edges:  []modapi.WorkspaceTraceEdge{},
	}
	seen := map[modapi.WorkspaceTaskCauseRef]bool{root: true}
	type visit struct{ node, depth int }
	queue := []visit{{node: 0, depth: 0}}
	// Visit breadth first so a task reachable by several paths uses the shortest one's depth.
	for i := 0; i < len(queue); i++ {
		v := queue[i]
		taskID := modapi.WorkspaceTaskID(out.Nodes[v.node].ID)
		timeline, found, err := read(ctx, taskID)
		if err != nil {
			return modapi.WorkspaceTaskTrace{}, err
		}
		if i == 0 {
			if !found {
				return modapi.WorkspaceTaskTrace{}, modapi.ErrWorkspaceTraceTaskNotFound
			}
			out.Manager = timeline.Manager
		}
		if !found { // a recorded cause may point to a task that has since been deleted
			continue
		}
		out.Nodes[v.node].Events = timeline.Events
		for eventIndex, event := range timeline.Events {
			if event.CauseRef == nil {
				continue
			}
			cause := *event.CauseRef
			out.Edges = append(out.Edges, modapi.WorkspaceTraceEdge{Cause: cause, TaskID: taskID, EventIndex: eventIndex})
			if seen[cause] {
				continue
			}
			seen[cause] = true
			index := len(out.Nodes)
			out.Nodes = append(out.Nodes, modapi.WorkspaceTraceNode{TaskCauseRef: cause})
			if cause.Kind == modapi.WorkspaceTaskCauseTask {
				if v.depth < maxTraceDepth {
					queue = append(queue, visit{node: index, depth: v.depth + 1})
				} else {
					out.Truncated = true
				}
			}
		}
	}
	return out, nil
}
