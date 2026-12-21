package integration_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSupervisorWireTreeAndScope(t *testing.T) {
	ctx := t.Context()
	base := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("database fixture unavailable")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	url, release, err := dbtest.Own(ctx, base)
	check(err)
	defer release()
	st, err := db.Open(ctx, url, db.ManagerSet)
	check(err)
	defer st.Close()
	check(st.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: "main-1", Leaders: []string{"lead-dir-1"}}))
	check(st.InsertTrack(ctx, db.Track{Slug: "space-alpha", Title: "Alpha", Kind: "orchestration", Template: "space"}))
	check(st.InsertTrack(ctx, db.Track{Slug: "space-beta", Title: "Private name", Kind: "orchestration", Template: "space", ConfigOverride: json.RawMessage(`{"space_privacy":true}`)}))
	check(st.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: "lead-space-1", Space: "space-alpha"}, {MachineID: "server", SessionID: "lead-space-2", Space: "space-beta"}, {MachineID: "server", SessionID: "side-1", Space: "space-alpha"}}))
	hub := newDispatchSpyHub()
	hub.sessions = []proto.Session{{MachineID: "server", SessionID: "main-1", Assistant: true, Status: proto.StatusIdle}, {MachineID: "server", SessionID: "lead-dir-1", Assistant: true, Status: proto.StatusIdle}, {MachineID: "server", SessionID: "lead-space-1", Space: "space-alpha", Assistant: true, Status: proto.StatusIdle}, {MachineID: "server", SessionID: "lead-space-2", Space: "space-beta", Assistant: true, Status: proto.StatusIdle}, {MachineID: "server", SessionID: "side-1", Space: "space-alpha", Assistant: true, Status: proto.StatusIdle}}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Logf: t.Logf})
	read := func(method, path, body string) []byte {
		t.Helper()
		w := serveReq(s, "full", method, path, body)
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	const treePath = "/api/v1/assistant/directions/tree"
	var before struct {
		Directions       json.RawMessage                  `json:"directions"`
		SpaceSupervisors []wire.SpaceSupervisorProjection `json:"space_supervisors"`
	}
	check(json.Unmarshal(read("GET", treePath, ""), &before))
	if len(before.SpaceSupervisors) != 0 {
		t.Fatal(before)
	}
	for slug, id := range map[string]string{"space-alpha": "lead-space-1", "space-beta": "lead-space-2"} {
		read("PUT", "/api/v1/assistant/spaces/"+slug+"/supervisor", `{"conversation_id":"`+id+`"}`)
	}
	var after struct {
		Directions       json.RawMessage                  `json:"directions"`
		SpaceSupervisors []wire.SpaceSupervisorProjection `json:"space_supervisors"`
	}
	check(json.Unmarshal(read("GET", treePath, ""), &after))
	if !reflect.DeepEqual(before.Directions, after.Directions) || len(after.SpaceSupervisors) != 2 {
		t.Fatalf("existing directions changed or missing space supervisors: %s", read("GET", treePath, ""))
	}
	// HTTP default and explicit direction responses remain identical.
	if a, b := read("GET", "/api/v1/assistant/leaders", ""), read("GET", "/api/v1/assistant/leaders?scope=direction", ""); string(a) != string(b) {
		t.Fatalf("legacy directions differ: %s / %s", a, b)
	}
	spaces := read("GET", "/api/v1/assistant/leaders?scope=space", "")
	if strings.Contains(string(spaces), "Private name") || strings.Contains(string(spaces), "lead-dir-1") {
		t.Fatal(string(spaces))
	}
	for _, row := range after.SpaceSupervisors {
		check(wire.Validate("SpaceSupervisorProjection", row))
		if row.SpaceSlug == "space-beta" && (!row.Private || row.Name != "" || len(row.Tasks) != 0 || row.Progress != nil) {
			t.Fatal(row)
		}
	}
	// Both public and private recent progress are present in the durable report book.
	check(st.PutSetting(ctx, "assistant.leader_reports", map[string]any{"since": time.Now().UTC(), "space_progress": map[string]any{"space-alpha/lead-space-1": map[string]any{"doing": "Reviewing the draft", "at": time.Now().UTC()}, "space-beta/lead-space-2": map[string]any{"doing": "Private progress", "at": time.Now().UTC()}}}))
	// Real private work must disappear from every home, including the legacy secretary fold.
	check(st.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: "server", SessionID: "private-chat-1", Space: "space-beta"}, {MachineID: "server", SessionID: "private-agent-1", Space: "space-beta"}}))
	hub.sessions = append(hub.sessions, proto.Session{MachineID: "server", SessionID: "private-chat-1", Title: "Private conversation payload", Space: "space-beta", Assistant: true, Status: proto.StatusIdle}, proto.Session{MachineID: "server", SessionID: "private-agent-1", Title: "Private agent payload", Space: "space-beta", Agent: "claude", Status: proto.StatusWorking, State: proto.StateWorking})
	// Add work after the first cached read; restart only the fixture Service to load the new task.
	now := time.Now().UTC()
	check(st.CreateTodo(ctx, db.TodoRow{ID: "todo-space-1", Title: "Check the draft", Origin: "side-1", CreatedAt: now, UpdatedAt: now}))
	check(st.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: "todo-space-1", Supervisor: "lead-space-1", SupervisorSource: "plan", DoneWhen: []string{"Draft checked"}, UpdatedAt: now}))
	check(st.CreateTodo(ctx, db.TodoRow{ID: "private-todo-1", Title: "Private task payload", Origin: "private-chat-1", CreatedAt: now, UpdatedAt: now}))
	check(st.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: "private-todo-1", Supervisor: "lead-space-2", SupervisorSource: "plan", DoneWhen: []string{"Private criteria"}, UpdatedAt: now}))
	_, err = st.LinkTodoAgentWithSource(ctx, "private-todo-1", "server", "private-agent-1", "Private agent payload", "/example", "claude", "", "manual", "", now)
	check(err)
	s = assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Logf: t.Logf})
	check(json.Unmarshal(read("GET", treePath, ""), &after))
	found := false
	for _, row := range after.SpaceSupervisors {
		if row.SpaceSlug == "space-alpha" {
			found = len(row.Tasks) == 1 && row.Tasks[0].Title == "Check the draft" && row.Counts.Planned+row.Counts.Working+row.Counts.Stuck+row.Counts.Waiting+row.Counts.Review+row.Counts.NeedsYou == 1 && row.Progress != nil && row.Progress.Doing == "Reviewing the draft"
		}
	}
	for _, path := range []string{treePath, treePath + "?conversation_homes=1"} {
		body := string(read("GET", path, ""))
		for _, secret := range []string{"private-todo-1", "Private task payload", "private-chat-1", "Private conversation payload", "private-agent-1", "Private agent payload", "Private progress"} {
			if strings.Contains(body, secret) {
				t.Fatalf("private data %q in %s: %s", secret, path, body)
			}
		}
	}
	for _, query := range []string{"space", "all"} {
		body := string(read("GET", "/api/v1/assistant/leaders?scope="+query, ""))
		for _, secret := range []string{"lead-space-2", "space-beta", "Private name"} {
			if strings.Contains(body, secret) {
				t.Fatalf("private leader identity %q: %s", secret, body)
			}
		}
	}
	if !found {
		t.Fatal(string(read("GET", treePath, "")))
	}
	if w := serveReq(s, "scoped", "DELETE", "/api/v1/assistant/spaces/space-alpha/supervisor", ""); w.Code != 403 {
		t.Fatal(w.Code, w.Body)
	}
	for _, slug := range []string{"health", "missing-space"} {
		if w := serveReq(s, "full", "DELETE", "/api/v1/assistant/spaces/"+slug+"/supervisor", ""); w.Code != 404 {
			t.Fatal(w.Code, w.Body)
		}
	}
	read("DELETE", "/api/v1/assistant/spaces/space-alpha/supervisor", "")
	read("DELETE", "/api/v1/assistant/spaces/space-alpha/supervisor", "")
	check(json.Unmarshal(read("GET", treePath, ""), &after))
	if len(after.SpaceSupervisors) != 1 || after.SpaceSupervisors[0].SpaceSlug != "space-beta" {
		t.Fatal(after.SpaceSupervisors)
	}
}
