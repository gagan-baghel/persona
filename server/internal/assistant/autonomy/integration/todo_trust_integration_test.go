package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

var todoIDRe = regexp.MustCompile(`todo_[0-9a-f]+`)

// seedOwnerConversations notes the origins the hub writes when it starts a conversation: an ordinary one the owner
// opened (owner-sess), one only a backfill guessed (backfill-sess), one an extension's token opened (ext-sess), a
// channel's (channel-sess), and an owner one on another machine (elsewhere-sess).
func seedOwnerConversations(t *testing.T, hub interface{ addSessions(...proto.Session) }, st interface {
	PutSetting(context.Context, string, any) error
}) {
	t.Helper()
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	origins := map[string]any{
		"owner-sess":     map[string]any{"machine_id": "server", "origin": "user", "by": "start", "at": at},
		"backfill-sess":  map[string]any{"machine_id": "server", "origin": "user", "by": "backfill", "at": at},
		"ext-sess":       map[string]any{"machine_id": "server", "origin": "user", "by": "start", "ext": "ext_demo", "at": at},
		"channel-sess":   map[string]any{"machine_id": "server", "origin": "channel", "by": "start", "at": at},
		"elsewhere-sess": map[string]any{"machine_id": "other-machine", "origin": "user", "by": "start", "at": at},
		"inbox-sess":     map[string]any{"machine_id": "server", "origin": "inbox", "by": "start", "at": at},
	}
	if err := st.PutSetting(context.Background(), "assistant.origins", origins); err != nil {
		t.Fatal(err)
	}
	var rows []proto.Session
	for id := range origins {
		if id != "inbox-sess" {
			rows = append(rows, proto.Session{SessionID: id, Assistant: true, Cwd: "/home/dev/.persona/assistant"})
		}
	}
	hub.addSessions(rows...)
}

func (h *autonomyTestHub) addSessions(rows ...proto.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions["server"] = append(h.sessions["server"], rows...)
}

func createTodo(t *testing.T, svc *assistant.Service, title string) string {
	t.Helper()
	res := svc.Tool(context.Background(), assistant.ToolCall{Name: "todo_create", MachineID: "server", SessionID: "main-sess",
		Arguments: json.RawMessage(`{"title":` + string(mustJSON(t, title)) + `}`)})
	if res.IsError || len(res.Content) == 0 {
		t.Fatalf("todo_create: %+v", res)
	}
	id := todoIDRe.FindString(res.Content[0].Text)
	if id == "" {
		t.Fatalf("no to-do id in %q", res.Content[0].Text)
	}
	return id
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func todoAudit(t *testing.T, svc *assistant.Service) assistantwire.AutonomousAuditList {
	t.Helper()
	rec := doHTTP(t, svc, http.MethodGet, "/api/v1/assistant/autonomy/audit?action_kind=todo_manage", "full", "")
	var list assistantwire.AutonomousAuditList
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil {
		t.Fatalf("audit list status=%d body=%s", rec.Code, rec.Body.String())
	}
	return list
}

// toolWantsCard runs a tool call that must raise a phone card: it answers nothing, so the card times out and the call
// ends without a change.
func toolWantsCard(t *testing.T, svc *assistant.Service, hub *autonomyTestHub, call assistant.ToolCall) proto.Interaction {
	t.Helper()
	callCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan proto.ToolResult, 1)
	go func() { done <- svc.Tool(callCtx, call) }()
	select {
	case card := <-hub.cards:
		cancel()
		<-done
		return card
	case res := <-done:
		t.Fatalf("%s from %s ran without a card: %+v", call.Name, call.SessionID, res)
	case <-time.After(5 * time.Second):
		t.Fatalf("%s from %s raised no card", call.Name, call.SessionID)
	}
	return proto.Interaction{}
}

func TestAutonomousTodoManageCardlessAuditedOnlyForTrustedCallers(t *testing.T) {
	ctx := context.Background()

	// 1. guided and model_led: todo_delete from the main conversation still asks on the phone, nothing is audited.
	for _, tier := range []string{settings.OrchestrationGuided, settings.LegacyOrchestrationModelLed} {
		t.Run("card_in_"+tier, func(t *testing.T) {
			svc, hub, st := seedTrustedService(t, tier)
			seedOwnerConversations(t, hub, st)
			id := createTodo(t, svc, "Water the plants")
			for _, session := range []string{"main-sess", "owner-sess"} {
				card := toolWantsCard(t, svc, hub, assistant.ToolCall{Name: "todo_delete", MachineID: "server", SessionID: session,
					Arguments: json.RawMessage(`{"id":"` + id + `"}`)})
				if card.ToolName != "todo_delete" {
					t.Fatalf("unexpected card %+v", card)
				}
			}
			if list := todoAudit(t, svc); list.Total != 0 {
				t.Fatalf("%s audited %d to-do writes", tier, list.Total)
			}
		})
	}

	// 2. autonomous: the main conversation and a clean owner conversation delete, reopen and complete cardless.
	svc, hub, st := seedTrustedService(t, settings.OrchestrationAutonomous)
	seedOwnerConversations(t, hub, st)
	first, second := createTodo(t, svc, "Water the plants"), createTodo(t, svc, "Book the dentist")
	for _, step := range []struct{ session, tool, input string }{
		{"owner-sess", "todo_complete", `{"id":"` + first + `"}`}, // a plain to-do completes without a card in every tier
		{"owner-sess", "todo_reopen", `{"id":"` + first + `"}`},
		{"owner-sess", "todo_delete", `{"id":"` + first + `"}`},
		{"main-sess", "todo_delete", `{"ids":["` + second + `"]}`},
	} {
		res := svc.Tool(ctx, assistant.ToolCall{Name: step.tool, MachineID: "server", SessionID: step.session, Arguments: json.RawMessage(step.input)})
		if res.IsError || hub.cardCount() != 0 {
			t.Fatalf("%s from %s: res=%+v cards=%d", step.tool, step.session, res, hub.cardCount())
		}
	}
	list := todoAudit(t, svc)
	if list.Total != 2 {
		t.Fatalf("want the two deletes audited, got %+v", list)
	}
	roles := map[assistantwire.AutonomousCallerRole]string{}
	for _, e := range list.Entries {
		roles[e.CallerRole] = e.Target
		if e.ActionKind != assistantwire.AutonomousActionTodoManage || e.ToolName != "todo_delete" || e.Tier != settings.OrchestrationAutonomous ||
			e.Reversible || e.AfterSummary != "executed_cardless (irreversible)" {
			t.Fatalf("unexpected audit entry %+v", e)
		}
	}
	if roles[assistantwire.AutonomousCallerOwnerConversation] != first || roles[assistantwire.AutonomousCallerMain] != second {
		t.Fatalf("want owner_conversation=%s and main=%s audited, got %v", first, second, roles)
	}
	if got := svc.Tool(ctx, assistant.ToolCall{Name: "todo_get", MachineID: "server", SessionID: "main-sess",
		Arguments: json.RawMessage(`{"id":"` + first + `"}`)}); !got.IsError {
		t.Fatalf("deleted to-do still there: %+v", got)
	}

	// 3. autonomous, untrusted or unverified conversations: the card stays and nothing more is audited.
	third := createTodo(t, svc, "Renew the passport")
	before := todoAudit(t, svc).Total
	for _, session := range []string{"backfill-sess", "ext-sess", "channel-sess", "elsewhere-sess", "stranger-sess", "unregistered-sess"} {
		card := toolWantsCard(t, svc, hub, assistant.ToolCall{Name: "todo_delete", MachineID: "server", SessionID: session,
			Arguments: json.RawMessage(`{"id":"` + third + `"}`)})
		if card.ToolName != "todo_delete" {
			t.Fatalf("%s: unexpected card %+v", session, card)
		}
	}
	if after := todoAudit(t, svc).Total; after != before {
		t.Fatalf("untrusted callers were audited cardless: %d -> %d", before, after)
	}
}

func TestAutonomousOwnerConversationTrustForCoreTools(t *testing.T) {
	ctx := context.Background()
	svc, hub, st := seedTrustedService(t, settings.OrchestrationAutonomous)
	seedOwnerConversations(t, hub, st)

	res := svc.Tool(ctx, assistant.ToolCall{Name: "schedule_followup", MachineID: "server", SessionID: "owner-sess",
		Arguments: json.RawMessage(`{"title":"Owner chat check","prompt":"Check status","every":"60m"}`)})
	if res.IsError || hub.cardCount() != 0 {
		t.Fatalf("owner conversation schedule_followup: res=%+v cards=%d", res, hub.cardCount())
	}
	rec := doHTTP(t, svc, http.MethodGet, "/api/v1/assistant/autonomy/audit?caller_role=owner_conversation", "full", "")
	var list assistantwire.AutonomousAuditList
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || list.Total != 1 || list.Entries[0].CallerSessionID != "owner-sess" {
		t.Fatalf("want one owner_conversation audit entry, got %+v err=%v (status %d)", list, err, rec.Code)
	}

	// The same call from a backfilled or extension-opened conversation keeps its card.
	for _, session := range []string{"backfill-sess", "ext-sess"} {
		toolWantsCard(t, svc, hub, assistant.ToolCall{Name: "schedule_followup", MachineID: "server", SessionID: session,
			Arguments: json.RawMessage(`{"title":"Untrusted check","prompt":"Check status","every":"60m"}`)})
	}
}
