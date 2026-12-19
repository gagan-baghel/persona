package knowledge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// An extension places one Agent session in a project (#19980): the session leaves the Agents of its directory's
// project and joins the placed project's, which lists Agents although it has no directory; the finished turn's
// timeline line goes there too; an empty list puts the directory answer back.
func TestKBRouteAgentPlacement(t *testing.T) {
	f := newFakeHub()
	f.SetSessions("server", proto.Session{SessionID: "a1", Cwd: "/code/work", Status: proto.StatusIdle},
		proto.Session{SessionID: "a2", Cwd: "/code/work", Status: proto.StatusIdle})
	f.SetDevices(assistantwire.Device{ID: "server"}) // the machine the root's fake lists for its sessions
	s := newKBService(t, f)
	e := kbEng(t, s)
	if _, err := e.Apply(kb.KindProject, "Tools", kb.Update{Dirs: []string{"server:/code/work"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Apply(kb.KindProject, "Refunds", kb.Update{Goal: "fix refunds"}); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		serveHTTP(s, rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rec
	}
	agents := func(project string) []string {
		t.Helper()
		rec := call(http.MethodGet, "/api/v1/kb/projects/"+project, "")
		var out struct {
			Agents []proto.Session `json:"agents"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
			t.Fatalf("%s: %d %s", project, rec.Code, rec.Body)
		}
		var ids []string
		for _, a := range out.Agents {
			ids = append(ids, a.SessionID)
		}
		return ids
	}
	if got := agents("tools"); len(got) != 2 {
		t.Fatalf("before: %v", got)
	}
	if rec := call(http.MethodPut, "/api/v1/kb/agent-projects/server~a1", `{"projects":["nope"]}`); rec.Code != 404 {
		t.Fatalf("unknown project: %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPut, "/api/v1/kb/agent-projects/a1", `{"projects":["refunds"]}`); rec.Code != 400 {
		t.Fatalf("id without a machine: %d %s", rec.Code, rec.Body)
	}
	rec := call(http.MethodPut, "/api/v1/kb/agent-projects/server~a1", `{"projects":["Refunds"]}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"refunds"`) {
		t.Fatalf("place: %d %s", rec.Code, rec.Body)
	}
	if got := agents("tools"); len(got) != 1 || got[0] != "a2" {
		t.Fatalf("directory project after: %v", got)
	}
	if got := agents("refunds"); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("placed project: %v", got)
	}
	var list struct {
		Items []kbwire.AgentPlacement `json:"items"`
	}
	rec = call(http.MethodGet, "/api/v1/kb/agent-projects", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 || list.Items[0].SessionID != "a1" ||
		len(list.Items[0].Projects) != 1 || list.Items[0].Projects[0] != "refunds" {
		t.Fatalf("list: %d %s", rec.Code, rec.Body)
	}
	// the finished turn's line goes to the placed project, not to the directory's
	s.kbFileTurn(e, assistantwire.KBAgentTurn{MachineID: "server", SessionID: "a1", Cwd: "/code/work", Title: "refunds", Line: "fixed the refunds"})
	timeline := func(project string) string {
		raw, _ := os.ReadFile(filepath.Join(e.Store.Dir, kb.KindProject, project, "log.md"))
		return string(raw)
	}
	if !strings.Contains(timeline("refunds"), "fixed the refunds") || strings.Contains(timeline("tools"), "fixed the refunds") {
		t.Fatalf("timelines: placed %q, directory %q", timeline("refunds"), timeline("tools"))
	}
	if rec := call(http.MethodPut, "/api/v1/kb/agent-projects/server~a1", `{"projects":[]}`); rec.Code != 200 {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body)
	}
	if got := agents("tools"); len(got) != 2 {
		t.Fatalf("after removal: %v", got)
	}
}
