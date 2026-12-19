//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// BenchmarkFleetSnapshot: the live fleet the assistant computes after every session change
// (internal/assistant/fleetlive), for one machine listing 300 sessions.
func BenchmarkFleetSnapshot(b *testing.B) {
	s := fleetOf300(b.Logf)
	b.ReportAllocs()
	for b.Loop() {
		s.fleetLive().FleetSnapshot()
	}
}

// The live fleet leaves out an agent whose space is muted, keeps one turned back on in it and one elsewhere: the
// session's own space decides, as in the node's row.
func TestFleetSnapshotMutedSpace(t *testing.T) {
	ft := newFleetTest(t)
	ft.mutes(Pins{Spaces: []string{"mac/app"}, Sessions: []string{}, Allowed: []string{"mac/s2"}})
	ft.d.setSessions("mac", []proto.Session{
		{SessionID: "s1", Cwd: "/code/app", Agent: "claude", Status: proto.StatusWorking, PaneID: "p1", SpaceName: "app"},
		{SessionID: "s2", Cwd: "/code/app", Agent: "claude", Status: proto.StatusWorking, PaneID: "p2", SpaceName: "app"},
		{SessionID: "s3", Cwd: "/code/web", Agent: "claude", Status: proto.StatusWorking, PaneID: "p3", SpaceName: "web"},
	})
	st := ft.s.fleetLive().FleetSnapshot()
	var ids []string
	for _, it := range st.Items {
		ids = append(ids, string(it.ID))
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"mac/s2", "mac/s3"}) {
		t.Fatalf("items %v", ids)
	}
}
