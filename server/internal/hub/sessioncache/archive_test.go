package sessioncache

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestCollectArchiveRowsCompositeMachineSessionKey pins the hub's session identity for archived rows to the
// composite (machine_id, session_id) key. PR #35646 moved archive collection into this package but de-duplicated by
// session id across every source, which swallowed a row when two machines archived the same session id.
func TestCollectArchiveRowsCompositeMachineSessionKey(t *testing.T) {
	type pair struct{ machine, session string }
	archived := func(id string) proto.Session {
		return proto.Session{SessionID: id, Archived: true}
	}
	notHidden := func(proto.Session) bool { return false }
	sources := []ArchiveSource{
		{
			MachineID: "machine-a",
			Owner:     "mgr-a",
			Hidden:    notHidden,
			Archived:  []proto.Session{archived("shared-sess")},
			// The kept list re-names the archived row on the same machine: it must collapse to one row.
			Kept: []proto.Session{archived("shared-sess"), archived("a-only")},
		},
		{
			MachineID: "machine-b",
			Owner:     "mgr-b",
			Hidden:    notHidden,
			Archived:  []proto.Session{archived("shared-sess")},
			Kept:      []proto.Session{archived("b-only")},
		},
	}

	got := CollectArchiveRows(sources, "", nil)
	gotPairs := make([]pair, 0, len(got))
	for _, row := range got {
		gotPairs = append(gotPairs, pair{row.MachineID, row.SessionID})
	}

	// Visit order: machine-a archived, then kept, then machine-b archived, then kept.
	want := []pair{
		{"machine-a", "shared-sess"},
		{"machine-a", "a-only"},
		{"machine-b", "shared-sess"},
		{"machine-b", "b-only"},
	}
	if len(got) != len(want) {
		t.Fatalf("CollectArchiveRows returned %v, want %v", gotPairs, want)
	}
	for i, w := range want {
		if got[i].MachineID != w.machine || got[i].SessionID != w.session {
			t.Fatalf("row %d = (%q, %q), want (%q, %q); got pairs=%v",
				i, got[i].MachineID, got[i].SessionID, w.machine, w.session, gotPairs)
		}
	}

	// Explicit membership assertion: the same session id must survive once per machine.
	byKey := map[pair]int{}
	for _, p := range gotPairs {
		byKey[p]++
	}
	if byKey[pair{"machine-a", "shared-sess"}] != 1 {
		t.Fatalf("machine-a shared-sess count = %d, want exactly 1 (archived/kept duplicate)", byKey[pair{"machine-a", "shared-sess"}])
	}
	if byKey[pair{"machine-b", "shared-sess"}] != 1 {
		t.Fatalf("machine-b shared-sess missing or duplicated: %v", byKey)
	}
}
