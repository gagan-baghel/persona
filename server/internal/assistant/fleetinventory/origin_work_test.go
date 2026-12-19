package fleetinventory_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestChangedOriginMachinesFindsTheConversationHostWithoutALinkedAgent(t *testing.T) {
	sessions := map[string]assistantwire.SessionView{
		"space-conv": {MachineID: "machine-a", SessionID: "space-conv"},
	}
	old := map[string]proto.WorkState{}
	next := map[string]proto.WorkState{"space-conv": {Running: 1}}
	got := fleetinventory.ChangedOriginMachines(old, next, sessions, "", "", "")
	if len(got) != 1 || got[0] != "machine-a" {
		t.Fatalf("changed machines = %v, want machine-a", got)
	}
	main := fleetinventory.ChangedOriginMachines(old, map[string]proto.WorkState{"main-conv": {Failed: 1}}, nil,
		"main-conv", "", "machine-b")
	if len(main) != 1 || main[0] != "machine-b" {
		t.Fatalf("main fallback machines = %v, want machine-b", main)
	}
}
