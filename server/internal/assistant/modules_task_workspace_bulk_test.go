package assistant

import (
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestTaskWorkspaceBulkEditsPostgres(t *testing.T) {
	e, st := workspaceOrchestrationPostgres(t)
	ctx := t.Context()
	setSettings(t, e.s, func(v *Settings) { v.Leaders = []string{"dir_release"} })
	parent := e.create("New release parent")
	moving, err := e.s.createTodo(ctx, "Move release checks", "", "conv1", "")
	mustDo(t, err)
	child := e.create("Keep this child")
	sibling := e.create("Move another task")
	_, err = st.LinkTodoAgent(ctx, moving.ID, "box", "release_agent", "Release Agent", "/code/app", "claude", "", time.Now())
	mustDo(t, err)
	e.f.setSessions("box", proto.Session{MachineID: "box", SessionID: "release_agent", Status: proto.StatusWorking})
	reloadTodos(t, e.s)
	e.must(http.MethodPut, taskWorkspacePrefix+"/hierarchy/"+child.ID+"?manager=assistant", fmt.Sprintf(`{"part_of":%q}`, moving.ID))
	linksBefore, err := st.ListAllTodoAgents(ctx)
	mustDo(t, err)
	setTodosV2Enabled(t, e.s, false)

	const reorganize = taskWorkspacePrefix + "/reorganize?manager=assistant"
	body := fmt.Sprintf(`{"ids":[%q,%q],"part_of":%q,"direction_id":"dir_release","include_children":true}`, moving.ID, sibling.ID, parent.ID)
	result := workspaceConfigJSON[assistantwire.WorkspaceReorganizeResult](t, e, http.MethodPost, reorganize, body)
	parents := map[string]string{moving.ID: parent.ID, sibling.ID: parent.ID, child.ID: moving.ID}
	if len(result.Updated) != len(parents) || len(result.TransferredIDs) != 0 {
		t.Fatalf("reorganization returned %+v", result)
	}
	for _, update := range result.Updated {
		if update.PartOf.String() != parents[update.ID.String()] || update.DirectionID != "dir_release" {
			t.Errorf("reorganization returned unexpected update %+v", update)
		}
	}
	for id, wantParent := range parents {
		saved, err := st.GetTodo(ctx, id)
		mustDo(t, err)
		if saved.PartOf != wantParent || saved.DirectionID != "dir_release" {
			t.Errorf("saved task %s has parent %q and direction %q", id, saved.PartOf, saved.DirectionID)
		}
	}
	saved, err := st.GetTodo(ctx, moving.ID)
	mustDo(t, err)
	linksAfter, err := st.ListAllTodoAgents(ctx)
	mustDo(t, err)
	if saved.Origin != moving.Origin || !reflect.DeepEqual(linksBefore, linksAfter) || len(linksAfter) != 1 {
		t.Fatal("reorganization changed the task origin or linked Agent")
	}

	const prompt = "Update the release notes after verifying the staged rollout and explain the known constraints in a short summary."
	old := clip(prompt, 64)
	fromPrompt, err := e.s.createTodo(ctx, old, prompt, "conv1", "")
	mustDo(t, err)
	byHand, err := e.s.createTodo(ctx, old, prompt, "", "")
	mustDo(t, err)
	e.f.mu.Lock()
	e.f.todoTitleReply = "Update release notes"
	e.f.mu.Unlock()
	const retitle = taskWorkspacePrefix + "/retitle?manager=assistant"
	preview := workspaceConfigJSON[assistantwire.WorkspaceRetitleResult](t, e, http.MethodPost, retitle+"&dry_run=1", "")
	want := []assistantwire.WorkspaceRetitledTask{{ID: assistantwire.TaskID(fromPrompt.ID), OldTitle: assistantwire.TaskTitle(old), NewTitle: "Update release notes"}}
	if !preview.DryRun || !reflect.DeepEqual(preview.Todos, want) || e.get(fromPrompt.ID).Title != old {
		t.Fatalf("retitle preview = %+v", preview)
	}
	actual := workspaceConfigJSON[assistantwire.WorkspaceRetitleResult](t, e, http.MethodPost, retitle, "")
	if actual.DryRun || !reflect.DeepEqual(actual.Todos, want) {
		t.Fatalf("retitle = %+v", actual)
	}
	for id, title := range map[string]string{fromPrompt.ID: string(want[0].NewTitle), byHand.ID: old} {
		row, err := st.GetTodo(ctx, id)
		mustDo(t, err)
		if row.Title != title {
			t.Errorf("saved title for %s = %q, want %q", id, row.Title, title)
		}
	}
	legacy := workspaceConfigJSON[assistantwire.WorkspaceRetitleResult](t, e, http.MethodPost, "/api/v1/todos/retitle?dry_run=1", "")
	if !legacy.DryRun || len(legacy.Todos) != 0 {
		t.Fatalf("legacy retitle proposed another mutation after the workspace applied it: %+v", legacy)
	}
}
