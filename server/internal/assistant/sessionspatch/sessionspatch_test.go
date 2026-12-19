package sessionspatch_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/sessionspatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestFleetSessionsPatchFields(t *testing.T) {
	first := assistantwire.FleetSessions{
		MachineID: "box", Sessions: []proto.Session{{SessionID: "a"}, {SessionID: "é<&"}, {SessionID: "ó<&"}},
		Muted: []string{"é<&"}, Spaces: []assistantwire.FleetSpace{{Group: "é<&", Key: "one"}},
	}
	patch := func(next assistantwire.FleetSessions) assistantwire.FleetSessionsPatch {
		t.Helper()
		var h sessionspatch.History
		if event, _ := h.Prepare(first, true); event != assistantwire.EventFleetSessions {
			t.Fatalf("first list must go whole, got %q", event)
		}
		event, payload := h.Prepare(next, true)
		var p assistantwire.FleetSessionsPatch
		if err := json.Unmarshal(payload, &p); err != nil || event != assistantwire.EventFleetSessionsPatch ||
			p.Base == nil || *p.Base != 0 {
			t.Fatalf("first patch: %q %s, %v", event, payload, err)
		}
		return p
	}
	mutedOnly := first
	mutedOnly.Muted = []string{"ó<&"}
	if p := patch(mutedOnly); p.Muted == nil || !slices.Equal(*p.Muted, mutedOnly.Muted) ||
		p.Spaces != nil || p.Order != nil || len(p.Rows) != 0 {
		t.Fatalf("muted-only patch: %+v", p)
	}
	spacesOnly := first
	spacesOnly.Spaces = []assistantwire.FleetSpace{{Group: "é<&", Key: "two"}}
	if p := patch(spacesOnly); p.Spaces == nil || !slices.Equal(*p.Spaces, spacesOnly.Spaces) ||
		p.Muted != nil || p.Order != nil || len(p.Rows) != 0 {
		t.Fatalf("spaces-only patch: %+v", p)
	}
	reordered := first
	reordered.Sessions = []proto.Session{first.Sessions[2], first.Sessions[0], first.Sessions[1]}
	if p := patch(reordered); p.Order == nil || !slices.Equal(*p.Order, []wireids.SessionID{"ó<&", "a", "é<&"}) ||
		p.Muted != nil || p.Spaces != nil || len(p.Rows) != 0 {
		t.Fatalf("order-only patch: %+v", p)
	}
	next := assistantwire.FleetSessions{MachineID: "box", Sessions: []proto.Session{}}
	if p := patch(next); p.Order == nil || p.Muted == nil || p.Spaces == nil ||
		!reflect.DeepEqual(*p.Order, []wireids.SessionID{}) || !reflect.DeepEqual(*p.Muted, []string{}) ||
		!reflect.DeepEqual(*p.Spaces, []assistantwire.FleetSpace{}) || len(p.Rows) != 0 {
		t.Fatalf("empty order and cleared fields: %+v", p)
	}
}

func sessionRows(n int) []proto.Session {
	rows := make([]proto.Session, n)
	for i := range rows {
		rows[i] = proto.Session{
			SessionID: fmt.Sprintf("s%03d", i), Cwd: "/code/app", Agent: "claude",
			Status: proto.StatusDone, PaneID: fmt.Sprintf("p%d", i), SpaceName: "app", Title: "a <b>session</b> & more",
			LastText: "the last words of the turn",
		}
	}
	return rows
}

func TestFleetSessionsPatchOneChangedRow(t *testing.T) {
	first := assistantwire.FleetSessions{MachineID: "box00", Sessions: sessionRows(300)}
	var h sessionspatch.History
	event, initial := h.Prepare(first, true)
	if event != assistantwire.EventFleetSessions {
		t.Fatalf("first list event: %s", event)
	}
	next := first
	next.Sessions = slices.Clone(first.Sessions)
	const changed = 150
	next.Sessions[changed].Title = "a <b>changed</b> & more"
	event, delta := h.Prepare(next, true)
	var p assistantwire.FleetSessionsPatch
	if err := json.Unmarshal(delta, &p); err != nil || event != assistantwire.EventFleetSessionsPatch {
		t.Fatalf("one changed row: %s %s, %v", event, delta, err)
	}
	full, err := json.Marshal(next)
	if err != nil {
		t.Fatal(err)
	}
	if len(full) != len(initial) {
		t.Fatal("the edit should exercise the digest comparison for lists of equal length")
	}
	_, rows, ok := proto.ScanSessionList(full)
	if !ok {
		t.Fatalf("cannot scan whole list: %s", full)
	}
	id := wireids.SessionID(next.Sessions[changed].SessionID)
	if p.MachineID != next.MachineID || p.Base == nil || *p.Base != 0 || len(p.Rows) != 1 ||
		!bytes.Equal(p.Rows[id], rows[changed]) || p.Order != nil || p.Muted != nil || p.Spaces != nil {
		t.Fatalf("one row's change: %s", delta)
	}
	// Include the bus envelope in the one-row budget.
	lineBytes := len(delta) + assistantwire.FleetSessionsEnvelopeBytes + len(assistantwire.EventFleetSessionsPatch) - len(assistantwire.EventFleetSessions)
	if lineBytes > len(rows[changed])+128 || len(delta)*50 >= len(initial) {
		t.Fatalf("one changed row: %d-byte event for a %d-byte row in a %d-byte list", lineBytes, len(rows[changed]), len(initial))
	}
}

func TestSentDigestsTellWhatTheBytesDid(t *testing.T) {
	var h sessionspatch.History
	ids := []wireids.MachineID{"box00", "box01", "box02"}
	first := sessionRows(40)
	ended := slices.Clone(first)
	ended[20].Status, ended[20].LastText = proto.StatusWorking, "working on it"
	lists := [3][]proto.Session{first, ended, slices.Delete(slices.Clone(first), 0, 1)}
	current := map[wireids.MachineID][]proto.Session{}
	kept := map[wireids.MachineID][]byte{} // the old way: each machine's last bytes
	var got []rpc.Marshaled
	var want [][]byte
	publish := func(id wireids.MachineID) {
		t.Helper()
		msg := assistantwire.FleetSessions{MachineID: id, Sessions: current[id]}
		if event, payload := h.Prepare(msg, false); event != "" {
			if event != assistantwire.EventFleetSessions {
				t.Fatalf("sent %q to a hub without patch support", event)
			}
			got = append(got, payload)
		}
		b, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, kept[id]) {
			kept[id] = b
			want = append(want, b)
		}
	}
	steps := []struct {
		id   wireids.MachineID
		list int // -1: the hub reconnects
	}{
		{"box00", 0}, {"box01", 0}, {"box02", 0},
		{"box00", 0}, {"box01", 0},
		{"box00", 1}, {"box00", 1},
		{"box01", 2}, {"box00", 0},
		{"", -1},
		{"box02", 0}, {"box01", 2},
		{"box02", 1}, {"box02", 2}, {"box02", 1},
	}
	for i, st := range steps {
		if st.list < 0 {
			h.Reset()
			clear(kept)
			for _, id := range ids {
				publish(id)
			}
		} else {
			current[st.id] = lists[st.list]
			publish(st.id)
		}
		if len(got) != len(want) {
			t.Fatalf("step %d (%s): told %d lists, the old way %d", i, st.id, len(got), len(want))
		}
		for k := range got {
			if !bytes.Equal(got[k], want[k]) {
				t.Fatalf("step %d: list %d told\n%s\nthe old way\n%s", i, k, got[k], want[k])
			}
		}
	}
}

func TestSentListThatDoesNotEncode(t *testing.T) {
	good := sessionRows(3)
	bad := slices.Clone(good)
	bad[1].UpdatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := json.Marshal(bad); err == nil {
		t.Fatal("the list encodes")
	}
	steps := []struct {
		id   wireids.MachineID
		list []proto.Session
		told string // "": nothing told; "null"; "list": the list
	}{
		{"box01", bad, ""},
		{"box00", good, "list"},
		{"box00", bad, "null"},
		{"box00", bad, ""},
		{"box00", good, "list"},
		{"box00", good, ""},
	}
	var h sessionspatch.History
	for i, st := range steps {
		event, payload := h.Prepare(assistantwire.FleetSessions{MachineID: st.id, Sessions: st.list}, false)
		switch {
		case st.told == "" && (event != "" || payload != nil):
			t.Fatalf("step %d: told %s %q", i, event, payload)
		case st.told != "" && event != assistantwire.EventFleetSessions:
			t.Fatalf("step %d: told event %q, want %q", i, event, assistantwire.EventFleetSessions)
		case st.told == "null" && payload != nil:
			t.Fatalf("step %d: told %q, want null", i, payload)
		case st.told == "list" && !bytes.HasPrefix(payload, []byte(`{"machine_id":"box00"`)):
			t.Fatalf("step %d: told %q", i, payload)
		}
	}
}
