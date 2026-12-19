//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAsideInheritsSourceVisibility(t *testing.T) {
	s, _ := asideService(t)
	policy := &assistantwire.ToolVisibilityPolicies{Sessions: []assistantwire.SessionToolVisibility{{
		AgentRef: assistantwire.SessionToolVisibility{}.AgentRef,
	}}}
	policy.Sessions[0].Machine = "server"
	policy.Sessions[0].Session = "main1"
	policy.Sessions[0].Denylist = []string{"agent_start", "kb_update"}
	s.toolVisibility.current.Store(policy)
	for _, id := range []string{"main1", "side1"} {
		tools := s.sessionMCPToolsSince(t.Context(), "server", id, true, false, "")
		for _, tool := range tools["tools"].([]proto.Tool) {
			if slices.Contains(policy.Sessions[0].Denylist, tool.Name) {
				t.Fatalf("%s discovered denied tool %s", id, tool.Name)
			}
		}
		res := s.mcpCall(t.Context(), "server", id, "kb_update", json.RawMessage(`{"path":"test","text":"no"}`), true)
		if !res.IsError {
			t.Fatalf("%s bypassed the source's tool restriction", id)
		}
	}
}

func TestAsidePermissionProofStaysBoundToCall(t *testing.T) {
	args := json.RawMessage(`{"title":"test"}`)
	proof := proto.SourcePermission{At: time.Now(), Session: "side", Generation: "proc-1", Class: "bypass", Digest: proto.SourceCallDigest("todo_create", args)}
	ctx := devicewire.WithSourcePermission(t.Context(), proof)
	got := devicewire.SourcePermissionFrom(asideSourceContext(ctx, "side", "main", "todo_create", args))
	if !got.Matches("main", "todo_create", args) || got.Class != "bypass" {
		t.Fatalf("exact call lost permission proof: %+v", got)
	}
	for _, bad := range []struct{ side, tool string }{{"another", "todo_create"}, {"side", "agent_start"}} {
		got = devicewire.SourcePermissionFrom(asideSourceContext(ctx, bad.side, "main", bad.tool, args))
		if got.Valid() {
			t.Fatal("unrelated call acquired permission proof")
		}
	}
}
