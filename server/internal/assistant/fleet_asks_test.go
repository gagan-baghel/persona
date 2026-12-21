//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/assistant/spaceorder/spaceorderadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/closeout"
	"github.com/nwverse/persona/server/internal/proto"
)

// A list decorated with what its sessions asked in the lists before is the list decorated afresh, for the same inputs,
// as sessions' last words change, appear and go and their node starts reading them; only changed words are read
// again. The list told the hub is json.Marshal's, and an unchanged one is not told again.
func TestDecoratedListsAnswerAsAfresh(t *testing.T) {
	s, f, d := boxInventory()
	reads := 0
	s.fleet.asks.askOf = func(text string) string { reads++; return closeout.AskOf(text) }

	row := func(id, text string) proto.Session {
		return proto.Session{SessionID: id, Cwd: "/code/example", Agent: "claude", Status: proto.StatusDone, LastText: text}
	}
	read := func(sess proto.Session, asks string) proto.Session {
		sess.AsksRead, sess.Asks = true, asks
		return sess
	}
	first := []proto.Session{row("a", "改好了。要合并吗？"), row("b", "Tests pass. Should I push it?"), row("c", "Done."),
		row("cut", "要合并吗？还有很多…"), read(row("node", "要合并吗？"), ""), read(row("asked", "Merge?"), "Merge?"), row("empty", ""),
		row("dup", "Which one do you want?"), row("dup", "All done.")}
	changed := slices.Clone(first)
	changed[0].LastText, changed[2].LastText = "改好了。", "Done. Want me to open the PR?"
	gone := slices.Delete(slices.Clone(changed), 1, 2)
	back := append(slices.Clone(gone), first[1]) // the same words: read again, as it was forgotten
	nodeReads := slices.Clone(back)
	nodeReads[0] = read(nodeReads[0], "")
	lists := func() (out [][]byte) { // the lists told the hub
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, t := range f.told {
			if t.event == assistantwire.EventFleetSessions {
				out = append(out, t.params)
			}
		}
		return out
	}
	var last []byte // the list told last
	for _, c := range []struct {
		name  string
		list  []proto.Session
		reads int // AskOf runs for the list, the memo kept from the lists before
	}{
		{"first list", first, 5},    // a, b, c and dup twice
		{"the same list", first, 2}, // dup's two rows take turns
		{"two sessions' words change", changed, 4},
		{"a session goes", gone, 2},
		{"it comes back", back, 3},
		{"its node reads one now", nodeReads, 2},
	} {
		d.setSessions("box", slices.Clone(c.list))
		reads = 0
		got, _ := s.decoratedUnarchived("box", true)
		if reads != c.reads {
			t.Errorf("%s: AskOf ran %d times, want %d", c.name, reads, c.reads)
		}
		kept := swapAsks(s, nil) // afresh
		want, _ := s.decoratedUnarchived("box", true)
		swapAsks(s, kept)
		clearReadStateTimes(got)
		clearReadStateTimes(want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: decorated with the memo\n%+v\nafresh\n%+v", c.name, got, want)
		}
		if c.name == "first list" && want[0].Asks != "要合并吗？" {
			t.Fatalf("a asks %q", want[0].Asks)
		}

		before := len(lists())
		list := s.publishList("box")
		wantTold, _ := json.Marshal(s.toldList("box", list, new(spaceorderadapt.Orders)))
		told := lists()
		if n := len(told); bytes.Equal(wantTold, last) && n != before || !bytes.Equal(wantTold, last) &&
			(n != before+1 || !bytes.Equal(told[n-1], wantTold)) {
			t.Fatalf("%s: told %d lists, not json.Marshal's once it changed", c.name, n-before)
		}
		last = wantTold
		if s.publishList("box"); len(lists()) != len(told) {
			t.Fatalf("%s: an unchanged list was told again", c.name)
		}
	}
}

// swapAsks puts asks in s's place for its memo of what sessions ask, and returns the one it had.
func swapAsks(s *Service, asks *fleetstate.Asks) *fleetstate.Asks {
	s.fleet.asks.mu.Lock()
	defer s.fleet.asks.mu.Unlock()
	s.fleet.asks.m, asks = asks, s.fleet.asks.m
	return asks
}
