package hub

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// A side chat goes to a node that opens them, with its question; a node too old for it, or one its manager has not
// reported yet, never gets it (it would make a plain branch and drop the question). A plain branch is relayed as
// before whatever the node, and a side's promotion as a distinct operation (an old node refuses it, not makes a plain
// fork). None is sent for a session its manager says may not be carried into a new one (a private-DM visitor's,
// #33523), nor while no manager can be asked; an older manager is not asked.
func TestForkSideNeedsANodeThatTakesSides(t *testing.T) {
	newNode := proto.NodeInfo{Version: "t", Protocol: nodeproto.Version, Capabilities: []string{nodeproto.SessionSide}}
	oldNode := proto.NodeInfo{Version: "t", Protocol: nodeproto.Version, Capabilities: []string{nodeproto.Sessions}}
	for _, c := range []struct {
		name, body, code, manager string // manager: whether it says the session forks (yes, no), an older one, or none
		info                      proto.NodeInfo
		calls                     int
	}{
		{"side, new node", `{"side":true,"text":"why?"}`, "", "yes", newNode, 1},
		{"side, old node", `{"side":true,"text":"why?"}`, "side_unsupported", "yes", oldNode, 0},
		{"side, not reported", `{"side":true,"text":"why?"}`, "side_unsupported", "yes", proto.NodeInfo{}, 0},
		{"branch, old node", `{"at_item_id":"u#0"}`, "", "yes", oldNode, 1},
		{"side, a visitor's session", `{"side":true,"text":"why?"}`, "visitor_session", "no", newNode, 0},
		{"branch, a visitor's session", `{"at_item_id":"u#0"}`, "visitor_session", "no", oldNode, 0},
		{"promotion", `{"promote_side":true}`, "", "yes", newNode, 1},
		{"promotion, a visitor's side", `{"promote_side":true}`, "visitor_session", "no", newNode, 0},
		{"branch, no manager", `{"at_item_id":"u#0"}`, "visitor_session", "", oldNode, 0},
		{"branch, an older manager", `{"at_item_id":"u#0"}`, "", "old", oldNode, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newTestHub(t)
			var mu sync.Mutex
			var got []map[string]any
			pipeNodeRPC(t, h, "box", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
				var p map[string]any
				if _ = json.Unmarshal(raw, &p); method == map[bool]string{true: "session.side_promote", false: "session.fork"}[strings.Contains(c.body, "promote")] {
					mu.Lock()
					got = append(got, p)
					mu.Unlock()
				}
				return map[string]any{"session_id": "side-1"}, nil
			})
			if forks := (assistantwire.AgentForksResult{Forks: c.manager == "yes"}); c.manager != "" {
				poolTestManager(t, h, assistantwire.AssistantID, func(context.Context, string, json.RawMessage) (any, error) { return forks, nil },
					map[bool]string{true: assistantwire.CapabilityAgentForks}[c.manager != "old"])
			}
			m := h.byID["box"]
			m.mu.Lock()
			m.info = c.info
			m.mu.Unlock()
			code, body := call(t, h.routes(), "POST", "/api/v1/sessions/box/s1/fork", h.cfg.Token, c.body)
			if want := map[bool]int{true: 200, false: 409}[c.code == ""]; code != want || c.code != "" && body["code"] != c.code {
				t.Fatalf("code %d %v, want %d %s: %s", code, body["code"], want, c.code, body)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(got) != c.calls {
				t.Fatalf("node asked %d times, want %d", len(got), c.calls)
			}
			if c.calls == 1 && (got[0]["session_id"] != "s1" || body["session_id"] != "side-1") {
				t.Fatalf("node params %v", got[0])
			}
			if c.calls == 1 && strings.Contains(c.body, "why?") && got[0]["text"] != "why?" {
				t.Fatalf("the question did not reach the node: %v", got[0])
			}
		})
	}
}
