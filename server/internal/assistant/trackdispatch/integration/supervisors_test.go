package integration_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/webpublishadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestSupervisorRoutes(t *testing.T) {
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
	store, err := db.Open(ctx, url, db.ManagerSet)
	check(err)
	defer store.Close()
	book := assistantwire.RulebookConfig{Slug: "lead-common", Title: "Shared rules", Audience: assistantwire.RulebookAudience{Roles: []string{"leader"}, InjectSnapshot: true}}
	check(store.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "node-a", Main: "main-1", Leaders: []string{"lead-dir-1"}, Rulebooks: []assistantwire.RulebookConfig{book}}))
	const rule = "Check the review date before dispatch."
	_, err = store.AppendAssistantEntry(ctx, proto.AssistantEntry{ID: "rule-alpha", At: time.Now().UTC(), Type: "rule", Text: rule, By: "agent", Trust: "agent", Status: "active", Scope: proto.AssistantEntryScope{Executor: "assistant"}, Rule: &proto.AssistantEntryRule{Rulebook: book.Slug, Key: "review"}})
	check(err)
	check(store.InsertTrack(ctx, db.Track{Slug: "space-alpha", Title: "Alpha", Kind: "orchestration", Template: "space"}))
	check(store.NoteConversationSpaces(ctx, []db.ConversationSpace{
		{MachineID: "node-a", SessionID: "lead-space-1", Space: "space-alpha"},
		{MachineID: "node-a", SessionID: "side-1", Space: "space-alpha"},
	}))
	hub := newDispatchSpyHub()
	hub.sessions = append(hub.sessions, proto.Session{MachineID: "node-a", SessionID: "side-1", Assistant: true, Space: "space-alpha", Status: proto.StatusIdle})
	service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Logf: t.Logf})
	now := time.Now().UTC()
	const work = "todo_space_review"
	check(store.CreateTodo(ctx, db.TodoRow{ID: work, Title: "Review the draft", Origin: "member-1", CreatedAt: now, UpdatedAt: now}))
	check(store.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: work, Supervisor: "side-1", SupervisorSource: "plan", DoneWhen: []string{"Draft checked"}, UpdatedAt: now}))
	const path = "/api/v1/assistant/spaces/space-alpha/supervisor"
	const tracks = "/api/v1/assistant/tracks"
	const assign = `{"conversation_id":"side-1"}`
	request := func(method, path, body string, status int) string {
		t.Helper()
		w := serveReq(service, "full", method, path, body)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if w := serveReq(service, "scoped", "PUT", path, assign); w.Code != 403 {
		t.Fatal(w.Code)
	}
	request("PUT", path, `{}`, 400)
	request("PUT", path, `{"conversation_id":null}`, 400)
	request("PUT", path, `{"conversation_id":"missing-1"}`, 409)
	before := request("GET", tracks, "", 200)
	if strings.Contains(before, `"supervisor":`) {
		t.Fatal(before)
	}
	body := request("PUT", tracks+"/space-alpha", `{"revision":1,"config_override":{"supervisor":"lead-space-1"}}`, 200)
	var track assistantwire.Track
	check(json.Unmarshal([]byte(body), &track))
	assertSupervisor := func(track assistantwire.Track, id string) {
		t.Helper()
		want := assistantwire.TrackSupervisor{ConversationID: wireids.ConversationID(id), Name: "Alpha", State: "active"}
		if track.Supervisor == nil || *track.Supervisor != want {
			t.Fatalf("supervisor: got %+v, want %+v", track.Supervisor, want)
		}
	}
	assertSupervisor(track, "lead-space-1")
	t.Run("USM02SpaceRules", func(t *testing.T) {
		for _, id := range []string{"lead-space-1", "side-1"} {
			text := service.Context(ctx, assistant.ContextParams{MachineID: "node-a", SessionID: id}).Text
			if !strings.Contains(text, "Alpha") || strings.Contains(text, rule) != (id == "lead-space-1") {
				t.Fatalf("%s space context: %q", id, text)
			}
		}
	})
	rows, err := store.Tracks(ctx)
	check(err)
	if strings.Contains(string(rows[0].ConfigOverride), "supervisor") {
		t.Fatal("legacy key persisted")
	}
	request("PUT", path, assign, 200)
	assertSupervisor(findTrack(t, service, "space-alpha"), "side-1")
	// A second writer records the external origin after the service cached its origin book.
	var origins webpublishadapt.ExternalAgentOriginStore
	check(origins.Record(ctx, store, t.Logf, "node-a", assistantwire.AgentExternalOriginParams{MachineID: "node-a", SessionID: "lead-space-1", Role: assistantwire.AgentExternalRoleScoped}))
	request("PUT", path, `{"conversation_id":"lead-space-1"}`, 409)
	assertSupervisor(findTrack(t, service, "space-alpha"), "side-1")
	const leaders = "/api/v1/assistant/leaders"
	for query, want := range map[string]int{"": 1, "?scope=direction": 1, "?scope=space": 1, "?scope=all": 2} {
		body = request("GET", leaders+query, "", 200)
		var list struct {
			Leaders []struct {
				ID    string
				Scope string
			}
		}
		check(json.Unmarshal([]byte(body), &list))
		if len(list.Leaders) != want || (query == "?scope=space" && list.Leaders[0].ID != "side-1") || (query == "" && list.Leaders[0].ID != "lead-dir-1") {
			t.Fatal(body)
		}
	}
	request("GET", leaders+"?scope=other", "", 400)
	t.Run("USM10Archive", func(t *testing.T) {
		ledgers, err := store.ListTodoSupervision(ctx)
		check(err)
		if len(ledgers) != 1 || ledgers[0].Supervisor != "side-1" {
			t.Fatal(ledgers)
		}
		request("POST", "/api/v1/assistant/conversations/side-1/archive", "{}", 200)
		ledgers, err = store.ListTodoSupervision(ctx)
		check(err)
		if len(ledgers) != 1 || ledgers[0].Supervisor != "main-1" {
			t.Fatal(ledgers)
		}
		notice, err := store.FeedItem(ctx, "side_handover_"+work+"_side-1_main-1")
		check(err)
		if notice == nil || notice.Conversation != "main-1" || notice.Ref != work {
			t.Fatal(notice)
		}
		if got := findTrack(t, service, "space-alpha"); got.Supervisor != nil {
			t.Fatal(got.Supervisor)
		}
		request("PUT", path, assign, 409)
		request("POST", "/api/v1/assistant/conversations/side-1/unarchive", "{}", 200)
		request("PUT", path, assign, 200)
	})
	request("PUT", tracks+"/space-alpha", `{"revision":2,"archived":true}`, 200)
	if got := findTrack(t, service, "space-alpha"); !got.Archived || got.Supervisor != nil {
		t.Fatalf("archived track: %+v", got)
	}
	request("PUT", path, assign, 409)
	request("PUT", path, `{"conversation_id":""}`, 200)
	request("PUT", tracks+"/space-alpha", `{"revision":3,"archived":false,"config_override":{"supervisor":"side-1"}}`, 200)
	assertSupervisor(findTrack(t, service, "space-alpha"), "side-1")
	request("PUT", path, `{"conversation_id":""}`, 200)
	if body = request("GET", tracks, "", 200); strings.Contains(body, `"supervisor":`) {
		t.Fatal(body)
	}
	t.Run("USM10Delete", func(t *testing.T) {
		request("PUT", path, assign, 200)
		request("DELETE", "/api/v1/assistant/conversations/side-1", `{"machine_id":"node-a"}`, 200)
		if got := findTrack(t, service, "space-alpha"); got.Supervisor != nil {
			t.Fatal(got.Supervisor)
		}
		request("PUT", path, assign, 409)
	})
}

func TestSpaceSupervisorReadonlyReview(t *testing.T) {
	base := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("database fixture unavailable")
	}
	const (
		member    = "example-member"
		lead      = "example-lead"
		main      = "main-0000-0000"
		space     = "example-space"
		worker    = "example-worker"
		todo      = "todo_example_review"
		plan      = "plan_example_review"
		criterion = "Compare the totals"
	)
	for _, tc := range []struct {
		name, origin, audience string
		accept                 bool
	}{
		{"adopted member task", member, "", true},
		{"explicit human delivery", member, db.AudienceHuman, false},
		{"delegated main task", main, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			url, release, err := dbtest.Own(ctx, base)
			check(err)
			defer release()
			store, err := db.Open(ctx, url, db.ManagerSet)
			check(err)
			defer store.Close()
			check(store.PutSetting(ctx, "assistant", assistant.Settings{MachineID: "server", Main: main}))
			check(store.PutSetting(ctx, "assistant.titles", map[string]any{lead: map[string]string{"title": "Example\nsupervisor"}}))
			check(store.InsertTrack(ctx, db.Track{Slug: space, Title: "Example space", Kind: "orchestration", Template: "space"}))
			check(store.NoteConversationSpaces(ctx, []db.ConversationSpace{
				{MachineID: "server", SessionID: lead, Space: space},
				{MachineID: "server", SessionID: member, Space: space},
				{MachineID: "server", SessionID: main, Space: ""},
			}))
			hub := newDispatchSpyHub()
			for _, id := range []string{member, lead} {
				hub.sessions = append(hub.sessions, proto.Session{MachineID: "server", SessionID: id, Title: "Opening prompt excerpt", Space: space, Assistant: true, Status: proto.StatusIdle})
			}
			now := time.Now().UTC().Add(-time.Minute)
			hub.sessions = append(hub.sessions, proto.Session{MachineID: "server", SessionID: worker, Space: space, Agent: "claude", Cwd: "/example", Status: proto.StatusDone, UpdatedAt: now})
			service := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }})
			// Seed a started assignment so review must resolve its execution binding after transfer.
			tasks, err := json.Marshal([]assistant.PlanTask{{Title: criterion, TodoID: todo, Machine: "server", Readonly: true, UserRequested: true, Audience: tc.audience}})
			check(err)
			check(store.CreateTaskPlan(ctx, db.TaskPlanRow{ID: plan, Conversation: tc.origin, State: "started", Tasks: tasks, CreatedAt: now, UpdatedAt: now}))
			check(store.CreateTodo(ctx, db.TodoRow{ID: todo, Title: criterion, Origin: tc.origin, PlanID: plan, Audience: tc.audience, CreatedAt: now, UpdatedAt: now}))
			_, err = store.LinkTodoAgent(ctx, todo, "server", worker, criterion, "/example", "claude", "", now)
			check(err)
			supervisor := tc.origin
			if tc.origin == main {
				supervisor = lead // Exercise an existing cross-space assignment.
			}
			check(store.PutTodoSupervision(ctx, db.TodoSupervisionRow{TodoID: todo, Supervisor: supervisor, SupervisorSource: "plan", DoneWhen: []string{criterion}, UpdatedAt: now}))
			role := func(id string) string {
				t.Helper()
				text := service.Context(ctx, assistant.ContextParams{MachineID: "server", SessionID: id}).Text
				_, rest, ok := strings.Cut(text, "\n- 角色：")
				if !ok || strings.Contains(text, main) {
					t.Fatalf("unexpected space context: %q", text)
				}
				line, _, _ := strings.Cut(rest, "\n")
				return line
			}
			if got := role(member); !strings.Contains(got, "暂无空间主管") {
				t.Fatal(got)
			}
			w := serveReq(service, "full", "PUT", "/api/v1/assistant/spaces/"+space+"/supervisor", `{"conversation_id":"example-lead"}`)
			if w.Code != 200 {
				t.Fatalf("appoint: %d %s", w.Code, w.Body.String())
			}
			if got := role(lead); !strings.HasPrefix(got, "本空间主管") || strings.Contains(got, lead) {
				t.Fatal(got)
			}
			if got := role(member); !strings.Contains(got, "Example supervisor") || !strings.Contains(got, lead) {
				t.Fatal(got)
			}
			call := func(name string, args map[string]any) proto.ToolResult {
				t.Helper()
				raw, err := json.Marshal(args)
				check(err)
				return service.Tool(ctx, assistant.ToolCall{Name: name, MachineID: "server", SessionID: lead, Arguments: raw})
			}
			if tc.origin == member {
				if r := call("agent_supervise", map[string]any{"machine": "server", "session_id": worker}); r.IsError {
					t.Fatalf("adopt: %+v", r)
				}
			}
			rows, err := store.ListTodoSupervision(ctx)
			check(err)
			if len(rows) != 1 || rows[0].Supervisor != lead {
				t.Fatalf("unexpected supervision: %+v", rows)
			}
			const evidence = "Both totals equal 42."
			r := call("task_review", map[string]any{"todo_id": todo, "verdict": "accepted", "reason": evidence,
				"checks": []assistantwire.ReviewCheck{{Criterion: criterion, Met: true, Evidence: evidence}}})
			row, err := store.GetTodo(ctx, todo)
			check(err)
			if row == nil || row.Origin != tc.origin || row.Audience != tc.audience || (row.DoneAt != nil) != tc.accept || r.IsError == tc.accept {
				t.Fatalf("review: %+v, task: %+v", r, row)
			}
			if tc.accept && row.DoneBy != db.DoneByReview {
				t.Fatalf("expected a completed review, got %q", row.DoneBy)
			}
			if tc.accept {
				select {
				case send := <-hub.sendCh:
					text, _ := send["text"].(string)
					if send["session_id"] != member || !strings.Contains(text, "Example supervisor") || strings.Contains(text, "Opening prompt excerpt") {
						t.Fatalf("unexpected acceptance notice: %+v", send)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("missing acceptance notice in the originating conversation")
				}
			}
			if !tc.accept && (len(r.Content) == 0 || !strings.Contains(r.Content[0].Text, "the owner needs this task's result")) {
				t.Fatalf("unexpected refusal: %+v", r)
			}
		})
	}
}
