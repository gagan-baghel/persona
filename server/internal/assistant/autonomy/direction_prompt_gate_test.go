package autonomy

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDirectionPromptNeedsOwnerInAutonomousMode(t *testing.T) {
	callers := map[string]TrustDecision{
		"lead": EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "conv_lead").WithRoles(false, true, false, false)),
		"main": EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main").WithRoles(true, false, false, false)),
	}
	for role, caller := range callers {
		if !caller.Allowed() {
			t.Fatalf("%s caller not autonomous-allowed: %+v", role, caller)
		}
		for _, key := range []string{"direction.conv_lead.prompt", " DIRECTION.CONV_LEAD.PROMPT "} {
			for _, action := range []string{"get", "list", "set", "restore", "reset", ""} {
				item := fmt.Sprintf(`{"key":%q,"action":%q}`, key, action)
				payloads := []string{
					item,
					`{"changes":[` + item + `]}`,
					`{"action":"batch","changes":[{"key":"assistant.task_lessons","action":"set","value":true},` + item + `]}`,
				}
				for _, payload := range payloads {
					card := proto.Interaction{Kind: proto.IxPermission, ToolName: settings.ToolName, ToolInput: json.RawMessage(payload)}
					for gate, decision := range map[string]GateDecision{
						"prepared": EvaluatePreparedCard(caller, card, privacy(false), defaultRoutineCommandRisk),
						"hub":      EvaluateHubCard(caller, card, false, privacy(false)),
						"agent":    EvaluateAgentCard(caller, card, false, privacy(false)),
					} {
						wantAllow := action == "get" || action == "list"
						if decision.Allowed() != wantAllow {
							t.Errorf("%s %s %s: allowed=%t (%s), want %t", role, gate, payload, decision.Allowed(), decision.Reason(), wantAllow)
						}
						if !wantAllow && decision.Reason() != "direction_prompt_owner_approval_required" {
							t.Errorf("%s %s %s: reason=%q, want direction_prompt_owner_approval_required", role, gate, payload, decision.Reason())
						}
					}
				}
			}
		}
	}
}
