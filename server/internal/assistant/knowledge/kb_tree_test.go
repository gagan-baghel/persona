package knowledge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/kb"
)

// The project tree over HTTP and in what the assistant's tools say of it (#12927): the list carries each project's
// parent and milestones, the detail its tree, a refused parent a code, and each change the update that undoes it.
// Moved from the root package (#22701); the kb tools hand ProjectTreeSaved and ProjectTreeText on as they are
// (internal/assistant/kbtools, TestKBProjectTreeTools there).
func TestKBProjectTreeHTTPAndTools(t *testing.T) {
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	// update writes a project as kb_update does (internal/assistant/kbtools) and says what it says of the tree.
	update := func(raw string) string {
		t.Helper()
		var a struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			kb.UserUpdate
		}
		if err := DecodeParams("kb_update", json.RawMessage(raw), &a); err != nil {
			t.Fatalf("kb_update %s: %v", raw, err)
		}
		undo := e.TreeUndo(a.ID, a.UserUpdate)
		id, err := e.ApplyUser(a.Kind, a.ID, a.UserUpdate)
		if err != nil {
			t.Fatalf("kb_update %s: %v", raw, err)
		}
		return ProjectTreeSaved(e, id, undo)
	}
	for _, name := range []string{"Garden app", "Seeds", "Docs site"} {
		update(`{"kind":"projects","id":"` + name + `","goal":"x"}`)
	}
	out := update(`{"kind":"projects","id":"Seeds","parent":"Garden app"}`)
	if !strings.Contains(out, "Now under Garden app (garden-app), level 2.") || !strings.Contains(out, `To undo, if the user asks: kb_update {"id":"seeds","kind":"projects","parent":""}`) {
		t.Fatalf("kb_update said: %s", out)
	}
	out = update(`{"kind":"projects","id":"seeds","milestone":{"title":"Beta out","target":"2026-12-15"}}`)
	if !strings.Contains(out, "Beta out [open]") || !strings.Contains(out, `"milestones":[]`) {
		t.Fatalf("milestone said: %s", out)
	}
	if tree, ok := e.ProjectTreeOf("garden-app"); !ok || !strings.Contains(ProjectTreeText(tree), "- child: seeds · Seeds [active]") {
		t.Fatalf("kb_get's tree: %v %s", ok, ProjectTreeText(tree))
	}

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	var list struct {
		Items []struct {
			ID         string `json:"id"`
			Parent     string `json:"parent"`
			Milestones []struct {
				Title, State string
			} `json:"milestones"`
		} `json:"items"`
	}
	w := do(http.MethodGet, "/api/v1/kb/projects", "")
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	parents := map[string]string{}
	for _, x := range list.Items {
		parents[x.ID] = x.Parent
		if x.ID == "seeds" && (len(x.Milestones) != 1 || x.Milestones[0].State != "open") {
			t.Fatalf("seeds' milestones: %+v", x.Milestones)
		}
	}
	if parents["seeds"] != "garden-app" || parents["garden-app"] != "" || len(parents) != 3 {
		t.Fatalf("parents = %v", parents)
	}
	var detail struct {
		Tree struct {
			Parent     *struct{ ID, Name string }   `json:"parent"`
			Children   []struct{ ID string }        `json:"children"`
			Milestones []struct{ ID, Title string } `json:"milestones"`
			Depth      int                          `json:"depth"`
		} `json:"tree"`
	}
	w = do(http.MethodGet, "/api/v1/kb/projects/garden-app", "")
	if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil || len(detail.Tree.Children) != 1 || detail.Tree.Depth != 1 || detail.Tree.Parent != nil {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	w = do(http.MethodPut, "/api/v1/kb/projects/garden-app", `{"parent":"seeds"}`)
	var refused struct{ Code, Error string }
	if err := json.Unmarshal(w.Body.Bytes(), &refused); err != nil || w.Code != http.StatusBadRequest || refused.Code != "parent_cycle" || refused.Error == "parent_cycle" {
		t.Fatalf("cycle: %d %s", w.Code, w.Body)
	}
	w = do(http.MethodPut, "/api/v1/kb/projects/docs-site", `{"parent":"garden-app"}`)
	var moved struct {
		Undo struct {
			Parent *string `json:"parent"`
		} `json:"undo"`
		Tree struct{ Depth int } `json:"tree"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &moved); err != nil || w.Code != http.StatusOK || moved.Undo.Parent == nil || *moved.Undo.Parent != "" || moved.Tree.Depth != 2 {
		t.Fatalf("move: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), `"relevance"`) {
		t.Fatalf("the undo carries more than the tree: %s", w.Body)
	}
}
