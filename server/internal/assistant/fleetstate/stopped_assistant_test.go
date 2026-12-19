package fleetstate_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestClearStoppedAgentFromAssistant(t *testing.T) {
	takeover := &proto.ClaudeTakeover{Running: false, CanResume: true}

	t.Run("clears mistaken stopped-agent read-only caps on offline assistant", func(t *testing.T) {
		origCaps := &proto.SessionCapabilities{
			Read:           true,
			Send:           false,
			Interrupt:      false,
			Approve:        false,
			Terminal:       true,
			StopCause:      "exit",
			ClaudeTakeover: takeover,
		}
		row := proto.Session{
			MachineID:      "win",
			SessionID:      "other-mgr-main",
			Assistant:      true,
			Status:         proto.StatusOffline,
			Capabilities:   origCaps,
			ReadOnlyReason: "Agent stopped",
		}
		fleetstate.ClearStoppedAgentFromAssistant(&row)
		if row.Capabilities == origCaps {
			t.Fatal("must clone Capabilities instead of mutating shared pointer")
		}
		if !row.Capabilities.Read || !row.Capabilities.Send || !row.Capabilities.Interrupt || !row.Capabilities.Approve {
			t.Fatalf("assistant caps should allow send/interrupt/approve: %+v", row.Capabilities)
		}
		if row.Capabilities.Terminal || row.Capabilities.StopCause != "" {
			t.Fatalf("assistant caps should clear terminal and stop cause: %+v", row.Capabilities)
		}
		if row.Capabilities.ClaudeTakeover != takeover {
			t.Fatalf("unrelated capability fields should be preserved: %+v", row.Capabilities)
		}
		if row.ReadOnlyReason != "" {
			t.Fatalf("ReadOnlyReason = %q, want empty", row.ReadOnlyReason)
		}
		if origCaps.Send || !origCaps.Terminal {
			t.Fatalf("original shared Capabilities pointer was mutated: %+v", origCaps)
		}
	})

	t.Run("preserves ordinary stopped terminal agent", func(t *testing.T) {
		row := proto.Session{
			MachineID:      "win",
			SessionID:      "coding-agent",
			Assistant:      false,
			Status:         proto.StatusOffline,
			Capabilities:   &proto.SessionCapabilities{Read: true, Terminal: true, StopCause: "exit"},
			ReadOnlyReason: "Agent stopped",
		}
		fleetstate.ClearStoppedAgentFromAssistant(&row)
		if row.Capabilities.Send || !row.Capabilities.Terminal || row.ReadOnlyReason == "" {
			t.Fatalf("ordinary stopped agent must stay read-only: caps=%+v reason=%q", row.Capabilities, row.ReadOnlyReason)
		}
	})

	t.Run("preserves archived or source-backed read-only assistant rows", func(t *testing.T) {
		for _, row := range []proto.Session{
			{
				SessionID:      "archived-assistant",
				Assistant:      true,
				Status:         proto.StatusOffline,
				Capabilities:   &proto.SessionCapabilities{Read: true},
				ReadOnlyReason: "Archived",
			},
			{
				SessionID:      "terminal-pane",
				Assistant:      true,
				PaneID:         "w1:p1",
				Status:         proto.StatusOffline,
				Capabilities:   &proto.SessionCapabilities{Read: true, Terminal: true},
				ReadOnlyReason: "Agent stopped",
			},
			{
				SessionID:      "runtime-readonly",
				Assistant:      true,
				SourceKind:     "runtime",
				Status:         proto.StatusOffline,
				Capabilities:   &proto.SessionCapabilities{Read: true, Terminal: true},
				ReadOnlyReason: "Runtime read-only",
			},
		} {
			got := row
			fleetstate.ClearStoppedAgentFromAssistant(&got)
			if got.Capabilities.Send || got.ReadOnlyReason != row.ReadOnlyReason {
				t.Fatalf("%s should not be modified: caps=%+v reason=%q", row.SessionID, got.Capabilities, got.ReadOnlyReason)
			}
		}
	})
}
