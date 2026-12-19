package hub

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestHubPersonaSettingsStampsDecisionClass(t *testing.T) {
	h := newTestHub(t)
	h.push.store = newGradingStore()
	var seen []proto.Interaction
	h.askVia = func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
		seen = append(seen, ix)
		allow := false
		return proto.Resolution{Allow: &allow}, nil
	}
	m := &Machine{cfg: MachineConfig{ID: "box"}, hub: h}
	ctx := context.Background()

	args, _ := json.Marshal(map[string]any{
		"action": "set",
		"key":    pushGradingSelfSettingKey,
		"value":  false,
	})
	if _, err := h.toolPersonaSettings(ctx, "assistant", m, "conv1", args, nil); err != nil {
		t.Fatalf("notifications.low_distraction: %v", err)
	}
	if len(seen) != 1 {
		t.Fatalf("saw %d hub persona_settings cards, want 1", len(seen))
	}
	if seen[0].ToolName != "persona_settings" || seen[0].DecisionClass != proto.DecisionOwnerKnows {
		t.Fatalf("card = %+v, want persona_settings with %q", seen[0], proto.DecisionOwnerKnows)
	}
}
