package autonomy

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestWebPublishConfirmCardNeverAutonomous pins that no autonomy gate answers a web_publish confirmation card, in
// any tier, even for a clean verified main conversation with no warnings. The hub publishes a draft only from a
// human owner's device credential (hub artifactInteractionGate), so a manager answer could never publish; the card
// stays the owner's.
func TestWebPublishConfirmCardNeverAutonomous(t *testing.T) {
	payload, _ := json.Marshal(assistantwire.ArtifactConfirmCardPayload{Title: "Trip plan", FileCount: 1})
	card := proto.Interaction{
		ID:           "art_0123456789abcdef",
		Kind:         proto.IxQuestion,
		MachineID:    "srv",
		SessionID:    "main-1",
		ToolName:     assistantwire.ArtifactToolName,
		ToolInput:    payload,
		OutwardWrite: true,
		Questions:    []proto.Question{{Header: "Publish", Question: "Publish this page?", Options: []proto.QuestionOption{{Label: "Publish"}, {Label: "Don't publish"}}}},
	}
	noPrivacy := func() bool { return false }
	callers := map[string]TrustDecision{}
	for _, policy := range []string{settings.OrchestrationGuided, settings.OrchestrationAutonomous} {
		callers[policy] = EvaluateCaller(NewCallerContext(policy, "srv", "main-1").WithRoles(true, false, false, false))
	}
	callers["autonomous_external_data_turn"] = EvaluateCaller(NewCallerContext(settings.OrchestrationAutonomous, "srv", "main-1").
		WithExternalDataTurn(true).WithRoles(true, false, false, false))
	if !callers[settings.OrchestrationAutonomous].Allowed() {
		t.Fatal("fixture: a verified autonomous main caller must be allowed, or this test proves nothing")
	}
	for name, caller := range callers {
		if g := EvaluatePreparedCard(caller, card, noPrivacy, defaultRoutineCommandRisk); g.Allowed() {
			t.Errorf("%s: EvaluatePreparedCard allowed the web_publish card (%s)", name, g.Reason())
		}
		if g := EvaluateHubCard(caller, card, false, noPrivacy); g.Allowed() {
			t.Errorf("%s: EvaluateHubCard allowed the web_publish card (%s)", name, g.Reason())
		}
		if g := EvaluateAgentCard(caller, card, false, noPrivacy); g.Allowed() {
			t.Errorf("%s: EvaluateAgentCard allowed the web_publish card (%s)", name, g.Reason())
		}
	}
}
