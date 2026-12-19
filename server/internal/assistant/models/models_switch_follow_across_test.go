package models

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// A conversation on another kind of agent keeps it unless follow_defaults_across_agents is on; then it follows the
// defaults too (marked, its own model dropped) and is handed off on its next message.
func TestSwitchAllPostgresFollowsAcrossAgentsOnlyWhenOn(t *testing.T) {
	for _, on := range []bool{false, true} {
		r := newOverrideRig(t)
		r.launchers("server", proto.Launcher{Name: "claude", Source: "builtin", Agent: "claude"}, proto.Launcher{Name: "codex", Source: "builtin", Agent: "codex"})
		r.h.acrossAgents = on
		r.put(ModelPicksKey, map[string]ModelPick{"session-1": {MachineID: "server", Launcher: "codex", Model: "codex-mine", At: time.Unix(10, 0).UTC()}})
		result := r.switchResult(r.switchAll(assistantwire.ModelSwitchAllRequest{Provider: "launcher.claude", Model: "claude-new", FollowDefaults: true,
			ExpectedRevision: r.catalog().OverridesRevision}))
		_, skipped := switchSkip(result, assistantwire.ModelSwitchTargetKindConversation, "session-1")
		listed := len(result.Conversations) == 1 && result.Conversations[0].OtherEngine
		if skipped == on || listed != on || r.c.FollowsDefaults(t.Context(), "server", "session-1") != on {
			t.Fatalf("across agents %v: skipped %v, listed %v, result %+v", on, skipped, listed, result)
		}
	}
}
