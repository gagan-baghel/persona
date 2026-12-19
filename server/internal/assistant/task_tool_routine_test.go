//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSavedRoutinesKeepLegacyTodoTools(t *testing.T) {
	for _, tc := range []struct {
		name     string
		hasGrant bool
	}{
		{name: "saved routine"},
		{name: "saved routine with start grant", hasGrant: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, st := topologyPostgres(t)
			attachTaskMCPNode(t, e.s, e.f)
			ctx := t.Context()
			parent := e.create("Audit request")
			done := e.create("Audit completed")
			e.must(http.MethodPatch, "/api/v1/todos/"+done.ID, `{"done":true}`)
			e.create("Other work")
			const listArg = `{"status":"all","query":"Audit","with_agents":false}`
			before := callAssistantMCP(t, ctx, e.s, "server", "owner", "todo_list", listArg)
			if before.IsError || !strings.Contains(before.Content[0].Text, parent.ID) || !strings.Contains(before.Content[0].Text, done.ID) ||
				strings.Contains(before.Content[0].Text, "Other work") {
				t.Fatalf("unexpected legacy list scope: %+v", before)
			}
			routine := schedule.Task{
				ID: "saved-audit", Title: "Audit routine", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, CreatedBy: "assistant",
				Prompt: "Use todo_list to find the request, then use todo_create with part_of " + parent.ID,
			}
			if tc.hasGrant {
				routine.StartGrant = &schedule.StartGrant{Kinds: []string{"server|/work|edit"}, Basis: routine.GrantBasis(), GrantedAt: time.Now()}
			}
			if err := st.PutSetting(ctx, schedule.TasksKey, []schedule.Task{routine}); err != nil {
				t.Fatal(err)
			}
			restarted := newServiceOn(t, e.f, st)
			attachTaskMCPNode(t, restarted, e.f)
			enableCoreTaskReads(t, restarted)
			saved, ok := taskByID(restarted, routine.ID)
			if !ok || saved.Prompt != routine.Prompt || (saved.StartGrant != nil) != tc.hasGrant {
				t.Fatalf("persisted routine: %+v", saved)
			}
			now := time.Now()
			session, err := restarted.schedule().RunTask(saved, now, now, true, false)
			if err != nil {
				t.Fatal(err)
			}
			if restarted.schedule().CleanRoundSession(session.SessionID) != tc.hasGrant {
				t.Fatalf("unexpected clean-round state for %s", session.SessionID)
			}
			query, err := json.Marshal(map[string]any{"assistant": true, "session_id": session.SessionID})
			if err != nil {
				t.Fatal(err)
			}
			raw, handled, err := restarted.NodeRequest(ctx, session.MachineID, assistantwire.NodeMCPTools, query)
			if err != nil || !handled {
				t.Fatalf("routine discovery: handled=%v, error=%v", handled, err)
			}
			tools, _ := discoveryTools(t, raw.(map[string]any))
			for _, name := range []string{"todo_list", "todo_create"} {
				index := slices.IndexFunc(tools, func(tool proto.Tool) bool { return tool.Name == name })
				if index < 0 || !tools[index].DeferLoading {
					t.Errorf("routine tool %s must be discoverable and deferred", name)
				}
			}
			call := func(name, args string) proto.ToolResult {
				t.Helper()
				return callAssistantMCP(t, ctx, restarted, session.MachineID, session.SessionID, name, args)
			}
			if list := call("todo_list", listArg); list.IsError || list.Content[0].Text != before.Content[0].Text {
				t.Fatalf("routine list changed scope: %+v\noriginal: %+v", list, before)
			}
			if plain := call("todo_create", `{"title":"Remember the audit"}`); plain.IsError {
				t.Fatalf("plain legacy create: %+v", plain)
			}
			if collision := call("todo_create", `{"title":"Remember the audit","part_of":"`+parent.ID+`"}`); !collision.IsError ||
				!strings.Contains(collision.Content[0].Text, "part_of") {
				t.Fatalf("a title match masked the requested parent: %+v", collision)
			}
			pieceArgs := `{"title":"Check totals","part_of":"` + parent.ID + `"}`
			if piece := call("todo_create", pieceArgs); piece.IsError {
				t.Fatalf("legacy create with part_of: %+v", piece)
			}
			if replay := call("todo_create", pieceArgs); replay.IsError || !strings.Contains(replay.Content[0].Text, "Already there") {
				t.Fatalf("legacy create replay with the same parent: %+v", replay)
			}
			rows, err := st.ListTodos(ctx)
			if err != nil {
				t.Fatal(err)
			}
			plain := slices.IndexFunc(rows, func(row db.TodoRow) bool { return row.Title == "Remember the audit" })
			piece := slices.IndexFunc(rows, func(row db.TodoRow) bool { return row.Title == "Check totals" })
			if plain < 0 || rows[plain].PartOf != "" || piece < 0 || rows[piece].PartOf != parent.ID {
				t.Fatalf("legacy writes did not preserve their parent identities: %+v", rows)
			}
		})
	}
}
