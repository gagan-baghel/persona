package fleetinventory

import (
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// SessionListSource is the minimal device registry surface needed to read a machine's
// physical session list and its connection freshness.
type SessionListSource interface {
	Summary(string) (devices.Summary, bool)
	Shown(string) (devices.Shown, bool)
	Sessions(string) ([]proto.Session, bool)
	AppendSessions([]proto.Session, string) ([]proto.Session, bool)
}

// AtomicSessionSnapshotter is an opt-in interface for test doubles that return a session
// list and its completeness under one lock. Production *devices.Devices is dispatched by
// concrete type so test wrappers embedding *devices.Devices never inherit its methods.
type AtomicSessionSnapshotter interface {
	AtomicSessionsSnapshot([]proto.Session, string) ([]proto.Session, bool, bool)
}

// CurrentConnectionFresh reports whether machine has a live node connection that has
// listed sessions outside any reconnect/warm/reload grace window.
func CurrentConnectionFresh(devs SessionListSource, machine string) bool {
	if devs == nil || machine == "" {
		return true
	}
	if real, ok := devs.(*devices.Devices); ok {
		return real.CurrentConnectionListed(machine)
	}
	sum, ok := devs.Summary(machine)
	if !ok || !sum.Reachable {
		return false
	}
	shown, hasShown := devs.Shown(machine)
	return !hasShown || (shown.Listed && shown.Until.IsZero())
}

// SnapshotDeviceSessions reads machine's sessions and whether that exact snapshot is complete
// enough to prune absent state marks. Production *devices.Devices is dispatched by exact type
// so both values come from one lock acquisition without letting embedding wrappers bypass
// overridden Sessions methods; when machine is absent (removed), complete is true so callers
// can prune marks for deleted sessions.
func SnapshotDeviceSessions(devs SessionListSource, dst []proto.Session, machine string) ([]proto.Session, bool, bool) {
	if real, ok := devs.(*devices.Devices); ok {
		var list []proto.Session
		var found, complete bool
		if dst == nil {
			list, found, complete = real.SessionsSnapshot(machine)
		} else {
			list, found, complete = real.AppendSessionsSnapshot(dst, machine)
		}
		return list, found, !found || complete
	}
	if snap, ok := devs.(AtomicSessionSnapshotter); ok {
		list, found, complete := snap.AtomicSessionsSnapshot(dst, machine)
		return list, found, !found || complete
	}
	var list []proto.Session
	var found bool
	if dst == nil {
		list, found = devs.Sessions(machine)
	} else {
		list, found = devs.AppendSessions(dst, machine)
	}
	if !found {
		return list, false, true
	}
	return list, true, CurrentConnectionFresh(devs, machine)
}
