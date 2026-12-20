package hub

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPromoteSideRelaysDistinctNodeOperation(t *testing.T) {
	h, called := newTestHub(t), false
	poolTestManager(t, h, assistantwire.AssistantID, func(context.Context, string, json.RawMessage) (any, error) {
		return assistantwire.AgentForksResult{Forks: true}, nil // the manager says the side may be carried (session_side.go)
	}, assistantwire.CapabilityAgentForks)
	pipeNodeRPC(t, h, "box", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		if method != "session.side_promote" {
			return map[string]any{}, nil
		}
		var p map[string]string
		_ = json.Unmarshal(raw, &p)
		if p["session_id"] != "side-1" {
			t.Fatalf("wrong promotion target: %v", p)
		}
		called = true
		return map[string]string{"session_id": "side-1"}, nil
	})
	code, body := call(t, h.routes(), "POST", "/api/v1/sessions/box/side-1/fork", h.cfg.Token, `{"promote_side":true}`)
	if code != 200 || !called || body["session_id"] != "side-1" {
		t.Fatalf("promotion: %d %v, called=%v", code, body, called)
	}
}
