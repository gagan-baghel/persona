package assistant

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBehaviorPrivacyAndAccess(t *testing.T) {
	database := todoTestDB(t)
	service := newTodoEnv(t, database).s
	ctx := t.Context()
	card := proto.Interaction{MachineID: "private-machine", SessionID: "private-session", Kind: proto.IxQuestion, Questions: []proto.Question{{Question: "private-question"}}}
	answer := proto.Resolution{Answers: map[string]string{"private-question": "private-answer"}, Reason: "private-reason"}
	for _, by := range []string{"", proto.AnsweredByDefault, proto.AnsweredByAssistant, proto.AnsweredByTerminal} {
		card.ID = "private-card-" + by
		answer.AnsweredBy = by
		if err := service.ledgerCardDecisions(ctx, card, answer, "resolved"); err != nil {
			t.Fatal(err)
		}
	}
	read := func(role, device, query string, want int) string {
		request := httptest.NewRequest("GET", "/api/v1/assistant/entries?behavior_after="+query, nil)
		request.Header.Set(RoleHeader, role)
		request.Header.Set(assistantwire.DeviceIDHeader, device)
		response := httptest.NewRecorder()
		service.ServeHTTP(response, request)
		body := response.Body.String()
		if response.Code != want || strings.Contains(body, "private-") {
			t.Fatalf("response %d %s", response.Code, body)
		}
		return body
	}
	for _, role := range []string{"", roleExtension, "answer_only", "unknown"} {
		read(role, "phone", "0", 403)
	}
	read("full", "", "0", 403)
	for _, bad := range []string{"-1", "0&limit=0", "0&behavior_after=1", "0&by=user"} {
		read("full", "phone", bad, 400)
	}
	body := read("full", "phone", "0&limit=200", 200)
	var result struct {
		Events []struct {
			Actor, Event string
			Round        string `json:"ask_round"`
		}
	}
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, event := range result.Events {
		if event.Event == "answer" && event.Round != "" {
			seen[event.Actor] = true
		}
	}
	for _, actor := range []string{"owner", "default", "agent", "system"} {
		if !seen[actor] {
			t.Fatalf("missing %s in %s", actor, body)
		}
	}
}
