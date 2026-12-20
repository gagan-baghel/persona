package devices

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Test-only complete-defaulting wrappers around the explicit completeness entry points.
func (m *Machine) setSessions(list []proto.Session) bool {
	return m.setSessionsState(list, true, true)
}

func (m *Machine) setInitialSessions(peer *rpc.Peer, revision uint64, list []proto.Session) bool {
	accepted, _ := m.installSessionsSnapshot(&sessionSnapshot{peer: peer, revision: revision}, list, true, false)
	return accepted
}

func (m *Machine) acceptSessionsList(snapshot *sessionSnapshot, list []proto.Session, forward bool) ([]proto.Session, bool) {
	return m.acceptSessionsListWithCompleteness(snapshot, list, true, forward)
}

// ListedMachinesWithSessions is listedMachines with rows sessions listed on each, for the benchmarks outside the
// package (devices_test) that drive the devices as another package does.
func ListedMachinesWithSessions(tb testing.TB, n, rows int) *Devices {
	tb.Helper()
	d := listedMachines(tb, n)
	for _, m := range d.machinesNow() {
		m.setSessions(sessionRows(m.cfg.ID, rows))
	}
	return d
}

// sessionRows are rows sessions as a node lists them.
func sessionRows(machine string, rows int) []proto.Session {
	list := make([]proto.Session, rows)
	for i := range list {
		list[i] = proto.Session{MachineID: machine, SessionID: fmt.Sprintf("%s-s%03d", machine, i), Cwd: "/code/app",
			Agent: "claude", Status: proto.StatusDone, Title: "a session", LastText: "the last words of the turn"}
	}
	return list
}
