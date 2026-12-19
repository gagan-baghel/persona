//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// fleet.sessions tells the hub the order of the machine's spaces (sessions_space_order, docs/protocol/agent-states.md
// "Space order"), read off the views the same list carries: a finished result nobody has seen ahead of work, work
// ahead of the seen ones, a stopped session left out; and a list that changes the order is told again.
func TestFleetSessionsTellTheSpaceOrder(t *testing.T) {
	var wire bytes.Buffer
	h := newLineHub(&wire, true)
	d := newFleetDevs()
	d.add("mac", "Mac")
	s := New(Options{Hub: &hubOver{Hub: h.Hub, tell: h.tell}, Logf: func(string, ...any) {}, Devices: d})
	now := time.Now().UTC()
	rows := func(doneSpace string) []proto.Session {
		return []proto.Session{
			{SessionID: "s1", Agent: "claude", PaneID: "p1", Status: proto.StatusWorking, SpaceID: "work", UpdatedAt: now},
			{SessionID: "s2", Agent: "claude", PaneID: "p2", Status: proto.StatusDone, SpaceID: doneSpace, UpdatedAt: now.Add(-time.Hour)},
			{SessionID: "s3", Agent: "claude", PaneID: "p3", Status: proto.StatusIdle, SpaceID: "quiet", UpdatedAt: now.Add(time.Minute)},
			{SessionID: "s4", Agent: "claude", Status: proto.StatusOffline, SpaceID: "gone", UpdatedAt: now.Add(time.Hour)},
		}
	}
	last := func() assistantwire.FleetSessions {
		t.Helper()
		h.mu.Lock()
		defer h.mu.Unlock()
		for i := len(h.values) - 1; i >= 0; i-- {
			if h.events[i] != assistantwire.EventFleetSessions {
				continue
			}
			var p assistantwire.FleetSessions
			if err := json.Unmarshal(h.values[i].(rpc.Marshaled), &p); err != nil {
				t.Fatal(err)
			}
			return p
		}
		t.Fatal("no fleet.sessions told")
		return assistantwire.FleetSessions{}
	}
	groups := func(p assistantwire.FleetSessions) []string {
		var out []string
		for _, sp := range p.Spaces {
			out = append(out, sp.Group)
		}
		return out
	}
	d.setSessions("mac", rows("done"))
	s.publishSessions("mac")
	told := last()
	if got := groups(told); len(got) != 3 || got[0] != "done" || got[1] != "work" || got[2] != "quiet" {
		t.Fatalf("spaces %v (rows %+v)", got, told.Sessions)
	}
	for i := 1; i < len(told.Spaces); i++ {
		if told.Spaces[i-1].Key >= told.Spaces[i].Key {
			t.Errorf("keys out of order: %+v", told.Spaces)
		}
	}
	// The unseen result moves to the quiet space: that space goes first now.
	d.setSessions("mac", rows("quiet"))
	s.publishSessions("mac")
	if got := groups(last()); len(got) != 2 || got[0] != "quiet" || got[1] != "work" {
		t.Fatalf("after the move: %v", got)
	}

	// A pinned session counts for no space, as the iPhone builds its spaces from the unpinned rows: the pins push alone
	// tells the list again, the unseen result pinned no longer lifts its space, and unpinned it does again. Pinning a
	// space orders nothing, so nothing is told for it.
	pins := func(spaces, sessions []string) {
		t.Helper()
		raw, err := json.Marshal(assistantwire.FleetPins{Pins: &assistantwire.Pins{Spaces: spaces, Sessions: sessions}})
		if err != nil {
			t.Fatal(err)
		}
		s.FleetEvent(t.Context(), assistantwire.EventPins, raw)
	}
	before := h.toldOf(assistantwire.EventFleetSessions)
	pins([]string{}, []string{"mac/s2"})
	if got := groups(last()); h.toldOf(assistantwire.EventFleetSessions) != before+1 || len(got) != 2 || got[0] != "work" || got[1] != "quiet" {
		t.Fatalf("pinned: told %d more, spaces %v", h.toldOf(assistantwire.EventFleetSessions)-before, got)
	}
	before = h.toldOf(assistantwire.EventFleetSessions)
	pins([]string{"mac/quiet"}, []string{"mac/s2"})
	if n := h.toldOf(assistantwire.EventFleetSessions); n != before {
		t.Fatalf("a pinned space told the list again (%d more)", n-before)
	}
	pins([]string{"mac/quiet"}, []string{})
	if got := groups(last()); h.toldOf(assistantwire.EventFleetSessions) != before+1 || len(got) != 2 || got[0] != "quiet" || got[1] != "work" {
		t.Fatalf("unpinned: told %d more, spaces %v", h.toldOf(assistantwire.EventFleetSessions)-before, got)
	}
}
