package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTaskWorkspaceOrchestrationRelayed(t *testing.T) {
	h := newTestHub(t)
	manager := connectAssistant(t, h)
	const prefix = assistantwire.TaskWorkspacePath
	if !slices.Contains(manager.svc.Routes(), "GET "+prefix+"/mergetrain") {
		t.Skip("task-workspace is excluded from this build")
	}
	parent, child := plainTodo(t, h, "Release the service"), plainTodo(t, h, "Run the smoke tests")
	path := prefix + "/hierarchy/" + child.ID + "?manager=" + assistantwire.AssistantID
	body := fmt.Sprintf(`{"part_of":%q}`, parent.ID)
	if w := hubCall(h, http.MethodPut, path, body); w.Code != http.StatusOK {
		t.Fatalf("hub hierarchy PUT: %d %s", w.Code, w.Body)
	}
	w := hubCall(h, http.MethodGet, prefix+"/hierarchy/"+parent.ID, "")
	var got assistantwire.WorkspaceHierarchy
	if err := json.Unmarshal(w.Body.Bytes(), &got); w.Code != http.StatusOK || err != nil ||
		!slices.Equal(got.Children, []assistantwire.TaskID{assistantwire.TaskID(child.ID)}) || len(got.ChildItems) != 1 ||
		got.ChildItems[0].ID.String() != child.ID || got.ChildItems[0].Title != "Run the smoke tests" ||
		got.ChildItems[0].Manager.String() != assistantwire.AssistantID {
		t.Fatalf("hub hierarchy GET: %d %s (%v)", w.Code, w.Body, err)
	}
}
