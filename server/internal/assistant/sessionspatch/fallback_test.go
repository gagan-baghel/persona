package sessionspatch

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestFleetSessionsPatchFallbacks(t *testing.T) {
	first := assistantwire.FleetSessions{
		MachineID: "box", Sessions: []proto.Session{{SessionID: "a"}, {SessionID: "é<&"}, {SessionID: "ó<&"}},
		Muted: []string{"é<&"}, Spaces: []assistantwire.FleetSpace{{Group: "é<&", Key: "one"}},
	}
	encode := func(p assistantwire.FleetSessions) []byte {
		t.Helper()
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	base, patch := patchFleetSessions(first, encode(first), nil)
	if base == nil || patch != nil {
		t.Fatal("first list must set a base and go whole")
	}
	for _, tc := range []struct {
		name string
		rows []proto.Session
	}{
		{"null list", nil},
		{"empty id", []proto.Session{{}}},
		{"duplicate id", []proto.Session{{SessionID: "a"}, {SessionID: "a"}}},
		{"invalid UTF-8 id", []proto.Session{{SessionID: "\xff"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := assistantwire.FleetSessions{MachineID: "box", Sessions: tc.rows}
			if saved, patch := patchFleetSessions(msg, encode(msg), base); saved != nil || patch != nil {
				t.Fatal("unindexable list must go whole and cannot be a base")
			}
		})
	}
	// The size check runs before reading any JSON. A space-padded but otherwise usable list exercises that check.
	over := make([]byte, bus.MaxMessage-assistantwire.FleetSessionsEnvelopeBytes+1)
	n := copy(over, encode(first))
	for i := n; i < len(over); i++ {
		over[i] = ' '
	}
	if saved, patch := patchFleetSessions(first, over, base); saved != nil || patch != nil {
		t.Fatal("a patch would bypass the whole list's bus limit")
	}
}

// The history keeps a digest per machine and one buffer bounded by the longest list.
func TestSentKeepsNoList(t *testing.T) {
	var h History
	longest := 0
	const machines = 20
	for i := range machines {
		msg := assistantwire.FleetSessions{
			MachineID: wireids.MachineID(fmt.Sprintf("host-%02d", i)),
			Sessions:  make([]proto.Session, 50),
		}
		for j := range msg.Sessions {
			msg.Sessions[j] = proto.Session{SessionID: fmt.Sprintf("s%03d", j), Title: "A session"}
		}
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		h.Prepare(msg, false)
		longest = max(longest, len(b))
	}
	if len(h.sent) != machines {
		t.Fatalf("%d machines kept", len(h.sent))
	}
	for id, l := range h.sent {
		if l.n == 0 {
			t.Fatalf("%s kept nothing of its list", id)
		}
	}
	if c := h.enc.Cap(); c > 2*longest {
		t.Fatalf("the buffer holds %d bytes for lists of at most %d", c, longest)
	}
}
