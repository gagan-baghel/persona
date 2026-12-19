package fleetinventory_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetinventory"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type atomicSource struct {
	rows     map[string][]proto.Session
	complete map[string]bool
}

func (s *atomicSource) Summary(string) (devices.Summary, bool)     { return devices.Summary{}, false }
func (s *atomicSource) Shown(string) (devices.Shown, bool)         { return devices.Shown{}, false }
func (s *atomicSource) Sessions(id string) ([]proto.Session, bool) { r, ok := s.rows[id]; return r, ok }
func (s *atomicSource) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	r, ok := s.rows[id]
	return append(dst, r...), ok
}
func (s *atomicSource) AtomicSessionsSnapshot(dst []proto.Session, id string) ([]proto.Session, bool, bool) {
	r, ok := s.rows[id]
	if dst != nil {
		r = append(dst, r...)
	}
	return r, ok, s.complete[id]
}

type embeddedDevicesWrapper struct {
	*devices.Devices
	rows map[string][]proto.Session
}

func (w *embeddedDevicesWrapper) Summary(id string) (devices.Summary, bool) {
	_, ok := w.rows[id]
	return devices.Summary{ID: id, Online: true, Reachable: true}, ok
}

func (w *embeddedDevicesWrapper) Sessions(id string) ([]proto.Session, bool) {
	r, ok := w.rows[id]
	return r, ok
}

func (w *embeddedDevicesWrapper) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	r, ok := w.rows[id]
	return append(dst, r...), ok
}

type fallbackSource struct {
	rows  map[string][]proto.Session
	sum   map[string]devices.Summary
	shown map[string]devices.Shown
}

func (s *fallbackSource) Summary(id string) (devices.Summary, bool) { v, ok := s.sum[id]; return v, ok }
func (s *fallbackSource) Shown(id string) (devices.Shown, bool)     { v, ok := s.shown[id]; return v, ok }
func (s *fallbackSource) Sessions(id string) ([]proto.Session, bool) {
	r, ok := s.rows[id]
	return r, ok
}
func (s *fallbackSource) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	r, ok := s.rows[id]
	return append(dst, r...), ok
}

func TestSnapshotDeviceSessions(t *testing.T) {
	src := &atomicSource{
		rows:     map[string][]proto.Session{"box": {{SessionID: "s1"}}, "partial": {{SessionID: "s2"}}},
		complete: map[string]bool{"box": true, "partial": false},
	}
	list, found, complete := fleetinventory.SnapshotDeviceSessions(src, nil, "box")
	if !found || !complete || len(list) != 1 || list[0].SessionID != "s1" {
		t.Fatalf("complete box = (%+v, found=%v, complete=%v)", list, found, complete)
	}
	list, found, complete = fleetinventory.SnapshotDeviceSessions(src, nil, "partial")
	if !found || complete || len(list) != 1 || list[0].SessionID != "s2" {
		t.Fatalf("partial box = (%+v, found=%v, complete=%v)", list, found, complete)
	}
	// A removed machine has no physical node list to be incomplete, so complete=true allows pruning deleted marks.
	list, found, complete = fleetinventory.SnapshotDeviceSessions(src, nil, "removed")
	if found || !complete || len(list) != 0 {
		t.Fatalf("removed box = (%+v, found=%v, complete=%v), want found=false complete=true", list, found, complete)
	}

	fb := &fallbackSource{
		rows:  map[string][]proto.Session{"grace": {{SessionID: "g1"}}},
		sum:   map[string]devices.Summary{"grace": {Online: true, Reachable: true}},
		shown: map[string]devices.Shown{"grace": {Listed: true, Until: time.Now().Add(time.Minute)}},
	}
	_, found, complete = fleetinventory.SnapshotDeviceSessions(fb, nil, "grace")
	if !found || complete {
		t.Fatalf("fallback grace = (found=%v, complete=%v), want found=true complete=false", found, complete)
	}

	wrapped := &embeddedDevicesWrapper{
		Devices: devices.New(devices.Options{}),
		rows:    map[string][]proto.Session{"box": {{SessionID: "w1"}}},
	}
	list, found, complete = fleetinventory.SnapshotDeviceSessions(wrapped, nil, "box")
	if !found || !complete || len(list) != 1 || list[0].SessionID != "w1" {
		t.Fatalf("embedded *devices.Devices wrapper = (%+v, found=%v, complete=%v), want [w1] found=true complete=true", list, found, complete)
	}
	if !fleetinventory.CurrentConnectionFresh(wrapped, "box") {
		t.Fatal("CurrentConnectionFresh bypassed embedded *devices.Devices wrapper overrides")
	}
}
