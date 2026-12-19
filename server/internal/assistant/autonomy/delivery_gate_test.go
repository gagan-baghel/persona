package autonomy

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDeliveryGateNeedsOwnerEvenWithoutDecisionClass(t *testing.T) {
	caller := EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main").WithRoles(true, false, false, false))
	for _, key := range []string{"assistant.delivery_gate", "assistant.done_needs_delivery", " ASSISTANT.DELIVERY_GATE "} {
		for _, action := range []string{"get", "list", "set", "restore", "reset", ""} {
			item := fmt.Sprintf(`{"key":%q,"action":%q}`, key, action)
			for _, payload := range []string{item, `{"changes":[{"key":"assistant.task_lessons","action":"set","value":true},` + item + `]}`} {
				card := proto.Interaction{Kind: proto.IxPermission, ToolName: settings.ToolName, ToolInput: json.RawMessage(payload)}
				for gate, decision := range map[string]GateDecision{
					"prepared": EvaluatePreparedCard(caller, card, privacy(false), defaultRoutineCommandRisk),
					"hub":      EvaluateHubCard(caller, card, false, privacy(false)),
					"agent":    EvaluateAgentCard(caller, card, false, privacy(false)),
				} {
					if want := action == "get" || action == "list"; decision.Allowed() != want {
						t.Errorf("%s %s: allowed=%t (%s), want %t", gate, payload, decision.Allowed(), decision.Reason(), want)
					}
				}
			}
		}
	}
}
