package cardpolicy

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAskUserDecisionClassAndOwnerSource(t *testing.T) {
	classCases := []struct {
		why, action string
		want        proto.DecisionClass
	}{
		{"", "personal_unlock", proto.DecisionInPerson},
		{"", "login", proto.DecisionInPerson},
		{"", "second_factor", proto.DecisionInPerson},
		{"", "experience_check", proto.DecisionInPerson},
		{"", "spending", proto.DecisionMoney},
		{"priority", "", proto.DecisionDirection},
		{"acceptance", "", proto.DecisionDirection},
		{"only_owner_knows", "", proto.DecisionOwnerKnows},
		{"visible_to_others", "", proto.DecisionOutward},
		{"irreversible", "", proto.DecisionIrreversible},
		{"", "", ""},
	}
	for _, tc := range classCases {
		if got := AskUserDecisionClass(tc.why, tc.action); got != tc.want {
			t.Errorf("AskUserDecisionClass(%q, %q) = %q, want %q", tc.why, tc.action, got, tc.want)
		}
	}

	internalWithKey := proto.Interaction{
		ToolInput: json.RawMessage(`{"decision_scope":"internal","questions":[{"question":"Proceed without private key access?"}]}`),
	}
	if got := QuestionOwnerSource(internalWithKey); got != "" {
		t.Fatalf("internal question with key constraint = %q, want empty", got)
	}
	legacySecret := proto.Interaction{
		ToolInput: json.RawMessage(`{"questions":[{"question":"Unlock 1Password?"}]}`),
	}
	if got := QuestionOwnerSource(legacySecret); got != "secret_form" {
		t.Fatalf("legacy 1Password question = %q, want secret_form", got)
	}
}

func TestStandalonePermissionToolCoversChainSources(t *testing.T) {
	for _, tool := range []string{
		"agent_permission", "agent_question", "agent_plan", "device_control",
		"extension_approval", "park_watch_approval", "tool_permission", "ask_user", "confirm_outbound",
	} {
		if !StandalonePermissionTool(tool) {
			t.Errorf("StandalonePermissionTool(%q) = false, want true", tool)
		}
	}
	for _, tool := range []string{"", "outbound_write", "secret_form", "supervise"} {
		if StandalonePermissionTool(tool) {
			t.Errorf("StandalonePermissionTool(%q) = true, want false", tool)
		}
	}
}

func TestHubDispatchedClientMsgIDAndValidInternalAnswer(t *testing.T) {
	for _, id := range []string{proto.A2ADeliveryPrefix + "1", "wait_1", "task-start:1", "leader-note:1", "health-tell:1", "model-retry:1", "sentinel-recovery:t1:k1:1"} {
		if !IsHubDispatchedClientMsgID(id) {
			t.Errorf("IsHubDispatchedClientMsgID(%q) = false, want true", id)
		}
	}
	if IsHubDispatchedClientMsgID("ios-user-msg-1") {
		t.Fatal("user client_msg_id treated as hub-dispatched")
	}

	now := time.Now().UTC()
	yes := true
	ix := proto.Interaction{ToolName: "agent_send", ExpiresAt: now.Add(time.Minute)}
	if !ValidInternalAnswer(ix, proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant}, now) {
		t.Fatal("fresh assistant allow for agent_send rejected")
	}
	if ValidInternalAnswer(ix, proto.Resolution{Allow: &yes, AnsweredBy: proto.AnsweredByAssistant, Remembered: true}, now) {
		t.Fatal("remembered assistant allow accepted")
	}
}

func TestDecisionSourcesAndPushLevel(t *testing.T) {
	if DecisionCardSource("only_owner_knows") != "decision_owner_knows" || DecisionCardSource("") != "decision" {
		t.Fatal("DecisionCardSource mismatch")
	}
	if EscalatedCardSource("irreversible") != "ask_escalated_irreversible" || EscalatedCardSource("") != "ask_escalated" {
		t.Fatal("EscalatedCardSource mismatch")
	}
	if SettingsDecisionCardSource(proto.DecisionMoney) != "settings_money" || DecisionClassCardSource(proto.DecisionOutward) != "outbound_write" {
		t.Fatal("DecisionClass source mapping mismatch")
	}
	prioAsk := proto.Interaction{ToolName: "ask_user", ToolInput: json.RawMessage(`{"why_owner":"priority"}`)}
	if PushLevelForSource("decision_direction", 1, prioAsk) != assistantwire.LevelP1 {
		t.Fatal("priority ask_user must be P1")
	}
	if PushLevelForSource("owner_in_person", 6, proto.Interaction{}) != assistantwire.LevelP0 {
		t.Fatal("category-6 card must be P0")
	}
	if PushLevelForSource("device_control", 0, proto.Interaction{}) != assistantwire.LevelP1 {
		t.Fatal("category-0 card must be P1")
	}
}

// TestDirectUserInteraction is the main conversation's card rule: agent plans, ordinary permissions and terminal
// dialogs belong to the supervisor; an owner proposal, a detachable command-gate permission, or a six-class owner
// permission is the owner's own.
func TestDirectUserInteraction(t *testing.T) {
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
		want bool
	}{
		{name: "question", ix: proto.Interaction{Kind: proto.IxQuestion}, want: true},
		{name: "elicitation", ix: proto.Interaction{Kind: proto.IxElicitation}, want: true},
		{name: "owner proposal", ix: proto.Interaction{Kind: proto.IxPermission, OwnerProposal: true}, want: true},
		{name: "detachable command permission", ix: proto.Interaction{Kind: proto.IxPermission, Detachable: true}, want: true},
		{name: "in-person decision class permission", ix: proto.Interaction{Kind: proto.IxPermission, DecisionClass: proto.DecisionInPerson}, want: true},
		{name: "outward write permission", ix: proto.Interaction{Kind: proto.IxPermission, OutwardWrite: true}, want: true},
		{name: "secret permission", ix: proto.Interaction{Kind: proto.IxPermission, Secret: true}, want: true},
		{name: "fields permission", ix: proto.Interaction{Kind: proto.IxPermission, Fields: []proto.Field{{Key: "k", Label: "L"}}}, want: true},
		{name: "delegating in-person permission", ix: proto.Interaction{Kind: proto.IxPermission, DecisionClass: proto.DecisionInPerson, Delegating: true}},
		{name: "delegating detachable permission", ix: proto.Interaction{Kind: proto.IxPermission, Detachable: true, Delegating: true}},
		{name: "agent permission", ix: proto.Interaction{Kind: proto.IxPermission}},
		{name: "plan", ix: proto.Interaction{Kind: proto.IxPlan}},
		{name: "terminal dialog", ix: proto.Interaction{Kind: proto.IxScreen}},
		{name: "delegating question", ix: proto.Interaction{Kind: proto.IxQuestion, Delegating: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DirectUserInteraction(tc.ix); got != tc.want {
				t.Fatalf("DirectUserInteraction=%v, want %v", got, tc.want)
			}
		})
	}
}
