package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A side chat goes to a node that opens them, with its question; a node too old for it, or one its manager has not
// reported yet, never gets it (it would make a plain branch and drop the question). A plain branch is relayed whatever
// the node, a side's promotion as a distinct operation (an old node refuses it). None is sent for a session its manager
// says may not be carried into a new one (a private-DM visitor's, #33523), nor while no manager can be asked; an older
// one is not asked. One it lets start is reported to it once the node answers (start_ended: the session made, if any).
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
		{"branch, the node refuses", `{"at_item_id":"busy"}`, "conversation_busy", "yes", oldNode, 1},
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
			// The node's params, and what the manager was asked (agents.forks) and told (start_ended).
			got, asked, ended := []map[string]any(nil), []string(nil), make(chan json.RawMessage, 1)
			pipeNodeRPC(t, h, "box", func(_ context.Context, method string, raw json.RawMessage) (any, error) {
				var p map[string]any
				if _ = json.Unmarshal(raw, &p); method == map[bool]string{true: "session.side_promote", false: "session.fork"}[strings.Contains(c.body, "promote")] {
					mu.Lock()
					got = append(got, p)
					mu.Unlock()
				}
				return map[string]any{"session_id": "side-1"}, map[bool]error{true: &rpc.Error{Code: "conversation_busy"}}[p["at_item_id"] == "busy"]
			})
			if forks := (assistantwire.AgentForksResult{Forks: c.manager == "yes"}); c.manager != "" {
				peer, _ := testRPCPair(t, nil, func(_ context.Context, _ string, raw json.RawMessage) (any, error) {
					mu.Lock()
					defer mu.Unlock()
					asked = append(asked, string(raw))
					return forks, nil
				}, func(_ string, raw json.RawMessage) { ended <- raw })
				h.bus.current = map[string]*busConn{assistantwire.AssistantID: {peer: peer, presence: busPresence{ID: assistantwire.AssistantID,
					Capabilities: []string{map[bool]string{true: assistantwire.CapabilityAgentForks}[c.manager != "old"]}}}}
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
			if c.calls == 1 && (got[0]["session_id"] != "s1" || c.code == "" && body["session_id"] != "side-1" ||
				strings.Contains(c.body, "why?") && got[0]["text"] != "why?") { // the question reaches the node
				t.Fatalf("node params %v: %v", got[0], body)
			}
			starting := !strings.Contains(c.body, "promote")
			if want := fmt.Sprintf(`{"machine_id":"box","session_id":"s1"%s}`, map[bool]string{true: `,"starting":true`}[starting]); (c.manager == "yes" ||
				c.manager == "no") && c.code != "side_unsupported" && (len(asked) != 1 || asked[0] != want) {
				t.Fatalf("the manager was asked %v, want %s", asked, want)
			}
			var e assistantwire.StartEnded // what the node made: a result of no launcher's (no id)
			if c.manager == "yes" && c.calls == 1 && starting && (json.Unmarshal(receiveWithin(t, ended, time.Minute, "start_ended"), &e) != nil ||
				e.Result == nil || e.Result.ID != "" || e.OK != (c.code == "") || string(e.Result.SessionID) != map[bool]string{true: "side-1"}[c.code == ""]) {
				t.Fatalf("the manager was told %+v", e)
			}
		})
	}
}
