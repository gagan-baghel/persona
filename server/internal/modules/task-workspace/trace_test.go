package taskworkspace

import (
	"context"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/modapi"
)

func TestTraceKeepsEveryBranchAndStopsAtTheDepthLimit(t *testing.T) {
	task := func(id string) modapi.WorkspaceTaskCauseRef {
		return modapi.WorkspaceTaskCauseRef{Kind: modapi.WorkspaceTaskCauseTask, ID: modapi.WorkspaceTaskCauseID(id)}
	}
	event := func(cause modapi.WorkspaceTaskCauseRef) modapi.WorkspaceTaskEvent {
		return modapi.WorkspaceTaskEvent{Kind: "created", CauseRef: &cause}
	}
	gate := modapi.WorkspaceTaskCauseRef{Kind: "gate", ID: "shared"}
	events := map[modapi.WorkspaceTaskID][]modapi.WorkspaceTaskEvent{
		"root":   {{Kind: "created"}, event(task("depth-1")), event(task("shared")), event(task("missing")), event(gate)},
		"shared": {event(task("root"))},
	}
	for i := 1; i <= maxTraceDepth; i++ {
		id := modapi.WorkspaceTaskID(fmt.Sprintf("depth-%d", i))
		events[id] = []modapi.WorkspaceTaskEvent{event(task(fmt.Sprintf("depth-%d", i+1)))}
	}
	events["depth-1"] = append(events["depth-1"], event(task("shared")))
	reads := map[modapi.WorkspaceTaskID]int{}
	got, err := traceTask(t.Context(), "root", func(_ context.Context, id modapi.WorkspaceTaskID) (modapi.WorkspaceTaskTimeline, bool, error) {
		reads[id]++
		items, ok := events[id]
		return modapi.WorkspaceTaskTimeline{ID: id, Manager: "assistant", Events: items}, ok, nil
	})
	if err != nil || got.Manager != "assistant" || !got.Truncated || len(got.Nodes) != maxTraceDepth+5 || len(got.Edges) != maxTraceDepth+6 {
		t.Fatalf("trace = %+v, %v", got, err)
	}
	limit := modapi.WorkspaceTaskID(fmt.Sprintf("depth-%d", maxTraceDepth+1))
	if len(reads) != maxTraceDepth+3 || reads[limit] != 0 {
		t.Fatalf("trace read past the depth limit or missed a branch: %v", reads)
	}
	for id, count := range reads {
		if count != 1 {
			t.Errorf("trace read %s %d times", id, count)
		}
	}
	for _, node := range got.Nodes {
		if node.Kind != modapi.WorkspaceTaskCauseTask || node.ID == "missing" || node.ID == modapi.WorkspaceTaskCauseID(limit) {
			if node.Events != nil {
				t.Errorf("reference-only node %+v includes events", node)
			}
			continue
		}
		if want := events[modapi.WorkspaceTaskID(node.ID)]; len(node.Events) != len(want) {
			t.Errorf("node %+v does not contain all %d events", node, len(want))
		}
	}
	for _, edge := range got.Edges {
		row := events[edge.TaskID]
		if edge.EventIndex >= len(row) || row[edge.EventIndex].CauseRef == nil || *row[edge.EventIndex].CauseRef != edge.Cause {
			t.Errorf("edge %+v does not identify its recorded event", edge)
		}
	}
}
