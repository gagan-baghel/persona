package node

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDecisionScriptSocketStrictEnvelope(t *testing.T) {
	hub := newScriptHub(t, func(context.Context, proto.Interaction) (any, error) { return nil, nil }, func() (any, error) { return nil, nil })
	const action = `{"typed_action":{"target_kind":"todo","target_id":"todo_sample","action":"set_priority","priority":"high","expected_version":1,"idempotency_key":"once"}}`
	const field = `"decision":` + action
	for name, raw := range map[string]string{
		"duplicate":  `{` + field + `,` + field + `}`,
		"escaped":    `{` + field + `,"decisi\u006fn":` + action + `}`,
		"unknown":    `{` + field + `,"unknown":1}`,
		"case":       `{` + field + `,"Decision":` + action + `}`,
		"cwd":        `{` + field + `,"cwd":"first","cwd":"second"}`,
		"nested":     `{"decision":{"typed_action":{"priority":"low","priority":"high"}}}`,
		"missing":    `{"cwd":"work"}`,
		"null":       `{"decision":null}`,
		"non-object": `[]`,
	} {
		t.Run(name, func(t *testing.T) {
			response, err := hub.dial(t.Context(), nodeclient.Request{Kind: assistantwire.MethodDecisionRaise, Input: json.RawMessage(raw)})
			var reply assistantwire.OutsideDecisionReply
			if err != nil || json.Unmarshal(response, &reply) != nil || reply.Code != "invalid_decision" {
				t.Fatalf("unexpected reply: %s, %v", response, err)
			}
		})
	}
	for _, tail := range []string{"{}", "null", "!"} {
		req := sockRequest{Kind: assistantwire.MethodDecisionRaise, Input: json.RawMessage(`{` + field + `}` + tail)}
		if reply := hub.n.handleDecision(t.Context(), req); reply.Code != "invalid_decision" {
			t.Errorf("accepted trailing input %q", tail)
		}
	}
	response, err := hub.dial(t.Context(), nodeclient.Request{Kind: assistantwire.MethodDecisionRaise, Input: json.RawMessage(`{` + field + `,"cwd":"work"}`)})
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if err != nil || len(hub.decisions) != 1 || hub.decisions[0]["decision"] == nil {
		t.Fatalf("expected only the valid request to reach the manager, got %d, %s, %v", len(hub.decisions), response, err)
	}
}

func TestDecisionScriptSocketRejectsMixedAction(t *testing.T) {
	hub := newScriptHub(t, func(context.Context, proto.Interaction) (any, error) { return nil, nil }, func() (any, error) { return nil, nil })
	const field = `"typed_action":{"target_kind":"todo","target_id":"todo_sample","action":"set_priority","priority":"high","expected_version":1,"idempotency_key":"once"}`
	for _, extra := range []string{field, `"ref":""`, `"other":null`} {
		raw := json.RawMessage(`{"decision":{` + field + `,` + extra + `}}`)
		response, err := hub.dial(t.Context(), nodeclient.Request{Kind: assistantwire.MethodDecisionRaise, Input: raw})
		var reply assistantwire.OutsideDecisionReply
		if err != nil || json.Unmarshal(response, &reply) != nil || reply.Code != "invalid_decision" {
			t.Fatalf("invalid envelope: %s, %v", response, err)
		}
	}
	request := nodeclient.DecisionRaiseRequest{Decision: assistantwire.OutsideDecisionRequest{TypedAction: assistantwire.OutsideAction(`{}`), Ref: "other"}}
	if _, err := nodeclient.DecisionRaiseNode(t.Context(), hub.dial, request, ""); err == nil {
		t.Fatal("mixed action serialized")
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if len(hub.decisions) != 0 {
		t.Fatal("invalid decision reached manager")
	}
}

// The local socket forwards one short manager request and attributes the source
// from trusted node context, not a source field in the script's JSON.
func TestDecisionScriptSocketRaisesWithNodeSource(t *testing.T) {
	h := newScriptHub(t, func(context.Context, proto.Interaction) (any, error) { return nil, nil }, func() (any, error) { return nil, nil })
	h.decisionAnswer = assistantwire.OutsideDecisionReply{Inserted: true, Decision: &assistantwire.OutsideDecision{
		ID: "odc_local", AskTodoID: "todo_od_local", State: assistantwire.OutsideDecisionPending,
	}}
	reversible := true
	in := nodeclient.DecisionRaiseRequest{Cwd: "/work/nightly", Decision: assistantwire.OutsideDecisionRequest{
		Ref: "local-1", Title: "Publish?", Background: "Checks passed", WhyOwner: "priority", Recommend: "Hold",
		CostOfWaiting: "The next build waits", Reversible: &reversible,
		Options: []assistantwire.OutsideDecisionOption{{Label: "Hold", LeadsTo: "Nothing goes out"},
			{Label: "Publish", LeadsTo: "Users receive it"}},
	}}
	reply, err := nodeclient.DecisionRaiseNode(context.Background(), h.dial, in, "pane-outside")
	if err != nil || reply.Decision == nil || reply.Decision.ID != "odc_local" || !reply.Inserted {
		t.Fatalf("raise: %+v, %v", reply, err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.decisions) != 1 || h.decisions[0]["source"] != "nightly" {
		t.Fatalf("manager requests: %v", h.decisions)
	}
	decision, _ := h.decisions[0]["decision"].(map[string]any)
	if decision["ref"] != "local-1" {
		t.Fatalf("raise payload: %v", h.decisions[0])
	}
}
