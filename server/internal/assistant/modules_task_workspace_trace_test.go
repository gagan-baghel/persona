package assistant

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestTaskWorkspaceTracePostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	ctx := t.Context()
	first := e.create("Plan the release")
	middle := e.create("Prepare the package")
	root := e.create("Publish the package")
	now := time.Now().UTC()
	brief, err := e.s.putTaskBrief(ctx, briefRecord{Goal: "Release the package"}, "")
	mustDo(t, err)
	for id, cause := range map[string]string{root.ID: middle.ID, middle.ID: first.ID, first.ID: root.ID} {
		linked, err := st.LinkTaskBriefTodo(ctx, db.TaskBriefTodoRow{TodoID: id, BriefID: brief.ID, Continues: cause, LinkedAt: now})
		if err != nil || !linked {
			t.Fatalf("link %s to brief: %v, %v", id, linked, err)
		}
	}
	_, err = st.SetTodoExternalRun(ctx, root.ID, assistantwire.TodoExternalRun{
		Source: "runner", RunID: "release-41", Status: assistantwire.TodoExternalRunStatusDone, UpdatedAt: now,
	}, now)
	mustDo(t, err)
	// The graph must come from saved Core lifecycle facts after a restart.
	e = taskWorkspaceEnv(t, st)
	rootID := assistantwire.TaskID(root.ID)
	tracePath := taskWorkspacePrefix + "/tasks/" + root.ID + "/trace"
	trace := workspaceConfigJSON[assistantwire.WorkspaceTaskTrace](t, e, http.MethodGet, tracePath, "")
	if trace.TaskID != rootID || trace.Manager != "assistant" || trace.Truncated || len(trace.Nodes) != 4 || len(trace.Edges) != 4 {
		t.Fatalf("trace = %+v", trace)
	}
	want := map[assistantwire.TaskID]assistantwire.TaskTimeline{}
	readTimeline := func(id assistantwire.TaskID) assistantwire.TaskTimeline {
		t.Helper()
		return workspaceConfigJSON[assistantwire.TaskTimeline](t, e, http.MethodGet, "/api/v1/tasks/"+id.String()+"/timeline", "")
	}
	for _, row := range []Todo{root, middle, first} {
		id := assistantwire.TaskID(row.ID)
		want[id] = readTimeline(id)
	}
	external := assistantwire.TaskCauseRef{Kind: assistantwire.TaskCauseExternalRun, ID: "runner/release-41"}
	task := func(id string) assistantwire.TaskCauseRef {
		return assistantwire.TaskCauseRef{Kind: assistantwire.TaskCauseTask, ID: assistantwire.TaskCauseID(id)}
	}
	expectedNodes := map[assistantwire.TaskCauseRef]bool{task(root.ID): true, task(first.ID): true, task(middle.ID): true, external: true}
	for _, node := range trace.Nodes {
		if !expectedNodes[node.TaskCauseRef] {
			t.Fatalf("unexpected or duplicate trace node %+v", node)
		}
		delete(expectedNodes, node.TaskCauseRef)
		if timeline := want[assistantwire.TaskID(node.ID)]; !reflect.DeepEqual(node.Events, timeline.Events) {
			t.Errorf("node %s omitted or changed Core timeline events: %+v vs %+v", node.ID, node.Events, timeline.Events)
		}
	}
	expectedEdges := map[assistantwire.WorkspaceTraceEdge]bool{
		{Cause: task(middle.ID), TaskID: rootID, EventIndex: 0}:                         true,
		{Cause: task(first.ID), TaskID: assistantwire.TaskID(middle.ID), EventIndex: 0}: true,
		{Cause: task(root.ID), TaskID: assistantwire.TaskID(first.ID), EventIndex: 0}:   true,
		{Cause: external, TaskID: rootID, EventIndex: 1}:                                true,
	}
	for _, edge := range trace.Edges {
		if !expectedEdges[edge] {
			t.Errorf("unexpected or duplicate causal edge %+v", edge)
		}
		delete(expectedEdges, edge)
	}
	if len(expectedNodes) != 0 || len(expectedEdges) != 0 {
		t.Errorf("trace missed nodes %v or edges %v", expectedNodes, expectedEdges)
	}
	if w := e.do(http.MethodGet, taskWorkspacePrefix+"/tasks/missing/trace", ""); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), assistantwire.CodeTaskNotFound) {
		t.Fatalf("unknown trace root: %d %s", w.Code, w.Body)
	}

	mustDo(t, st.PutSetting(ctx, modulesKey, ModuleSwitch{Disabled: []string{taskWorkspaceID}}))
	e = taskWorkspaceEnv(t, st)
	for _, route := range []struct{ method, path string }{
		{http.MethodGet, tracePath}, {http.MethodGet, taskWorkspacePrefix + "/decisions/groups"},
		{http.MethodPost, taskWorkspacePrefix + "/decisions/batch"}, {http.MethodPost, taskWorkspacePrefix + "/reorganize"},
		{http.MethodPost, taskWorkspacePrefix + "/retitle"},
	} {
		if w := e.do(route.method, route.path+"?manager=assistant", `{}`); w.Code != http.StatusNotFound {
			t.Errorf("module off %s %s = %d %s, want 404", route.method, route.path, w.Code, w.Body)
		}
	}
	if after := readTimeline(rootID); !reflect.DeepEqual(after, want[rootID]) {
		t.Errorf("module off changed Core timeline: %+v", after)
	}
	if legacy := e.get(root.ID); legacy == nil || legacy.Title != root.Title {
		t.Fatalf("module off lost the legacy task: %+v", legacy)
	}
}
