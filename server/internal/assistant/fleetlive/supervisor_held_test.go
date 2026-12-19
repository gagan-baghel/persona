package fleetlive

import (
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Moved from assistant/ask_route_screen_test.go: the projection needs no root Service.
func TestSupervisorHeldAgentsAreNotTheUsers(t *testing.T) {
	needs := func(id string) Input {
		return Input{Machine: "Mac", Session: &proto.Session{MachineID: "mac", SessionID: id, Status: proto.StatusBlocked, State: proto.StateNeedsYou}}
	}
	card := func(id, session, kind string, delegating bool) proto.Interaction {
		return proto.Interaction{ID: id, MachineID: "mac", SessionID: session, Kind: kind, Delegating: delegating}
	}
	agents := []Input{needs("held"), needs("mixed"), needs("plain"), needs("deciding"), needs("terminal")}
	ixs := []proto.Interaction{
		card("a", "held", proto.IxScreen, true), card("b", "held", proto.IxPermission, true),
		card("c", "mixed", proto.IxScreen, true), card("d", "mixed", proto.IxQuestion, false),
		card("e", "plain", proto.IxScreen, false), card("f", "deciding", proto.IxQuestion, true),
	}
	if st := BuildFleet(agents, ixs); st.NeedsYou != 4 {
		t.Fatalf("Live Activity needs you = %d, want 4", st.NeedsYou)
	}
	att := LinkAttention(i18n.Default, agents, ixs, map[string]bool{"d": true, "e": true})
	if att.NeedsYou != 4 {
		t.Fatalf("Persona Link needs you = %d, want 4", att.NeedsYou)
	}
	for _, it := range att.Items {
		if it.SessionID == "held" {
			t.Fatalf("supervisor-held agent listed: %+v", it)
		}
	}
}
