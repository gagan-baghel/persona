package autonomy

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/proto"
)

// An extension's entry setting (extension.<id>.<entry>[.<field>]) is the owner's own, on the phone, under either
// orchestration policy: no gate lets its card through, alone or in a batch, while the extension's own switch keeps
// its existing tier.
func TestExtensionEntrySettingNeedsOwner(t *testing.T) {
	for _, policy := range []string{settings.OrchestrationAutonomous, settings.OrchestrationGuided} {
		caller := EvaluateCaller(NewCallerContext(policy, "srv", "main").WithRoles(true, false, false, false))
		for _, key := range []string{"extension.example-agents.a1", "extension.example-agents.a1.assistant_control", " EXTENSION.Example-Agents.A1.Inbox "} {
			item := `{"key":` + jsonString(key) + `,"action":"set","value":"read"}`
			for _, payload := range []string{item, `{"action":"batch","changes":[{"key":"assistant.task_lessons","action":"set","value":true},` + item + `]}`} {
				card := proto.Interaction{Kind: proto.IxPermission, ToolName: settings.ToolName, ToolInput: json.RawMessage(payload)}
				for gate, decision := range map[string]GateDecision{
					"prepared": EvaluatePreparedCard(caller, card, privacy(false), defaultRoutineCommandRisk),
					"hub":      EvaluateHubCard(caller, card, false, privacy(false)),
					"agent":    EvaluateAgentCard(caller, card, false, privacy(false)),
				} {
					if decision.Allowed() {
						t.Errorf("%s %s %s: allowed (%s)", policy, gate, payload, decision.Reason())
					}
				}
			}
		}
	}
}

func TestExtensionEntrySettingKey(t *testing.T) {
	for key, want := range map[string]bool{
		"extension.example-agents.a1":                   true,
		"extension.example-agents.a1.assistant_control": true,
		"extension.example-agents":                      false,
		"extension.example-agents.enabled":              false,
		"extension.":                                    false,
		"assistant.task_lessons":                        false,
	} {
		if got := settings.ExtensionEntrySettingKey(key); got != want {
			t.Errorf("%s: %t, want %t", key, got, want)
		}
		if want {
			if tier := settings.SettingRiskTier(key, "set", false, true); tier != Tier3HardRedLine {
				t.Errorf("%s: tier %v, want the hard red line", key, tier)
			}
			if settings.ReversibleSettingAutoApproved(key) || settings.InternalFleetAutoApproved(key) {
				t.Errorf("%s: auto-approved", key)
			}
		}
	}
}

func jsonString(s string) string { b, _ := json.Marshal(s); return string(b) }
