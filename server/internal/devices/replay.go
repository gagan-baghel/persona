package devices

import (
	"context"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Handing the nodes' unread events to the next manager (hot handover; rpc/replay.go, docs/operations/hub-restart.md).
// A manager that stops for a restart or a slot switch notes, for each machine, where its reading of the node's
// connection stopped (rpc.Peer.ResumePoint: the connection's token and the last frame read), and hands the points to
// the next manager (Postgres settings "devices.replay_points", taken once), as it hands over the machines themselves
// (warm.go). The next manager's connection to the node carries its machine's point in node.info
// (nodeproto.NodeInfoQuery.Replay), and the node writes again, before its answer, the events it wrote on the old
// connection after that point: what the old manager never read is not lost with it. The hub only relays bytes, so the
// points are the manager's to keep, not the hub's. A token is a credential for its connection: never logged.

const replayKey = "devices.replay_points"

// replayStale: points handed over longer ago than this are not used; the node keeps the old connection's unread
// events only nodeproto.ResumeKeepSeconds anyway.
const replayStale = warmStale

type savedReplay struct {
	Points  map[string]nodeproto.ReplayPoint `json:"points"`
	SavedAt time.Time                        `json:"saved_at"`
}

// replayBook is the points noted while this manager stops (out), and the ones the last manager handed over, until the
// connection to each machine takes its own (in).
type replayBook struct {
	mu  sync.Mutex
	out map[string]nodeproto.ReplayPoint
	in  map[string]nodeproto.ReplayPoint
}

// noteReplay notes where this manager's reading of machine id's connection peer stopped, for the next manager.
// Called once the connection ended while the manager stops (Machine.detach), so nothing more is read after it.
func (d *Devices) noteReplay(id string, peer *rpc.Peer) {
	if peer == nil {
		return
	}
	token, read, ok := peer.ResumePoint()
	if !ok {
		return
	}
	d.replay.mu.Lock()
	defer d.replay.mu.Unlock()
	if d.replay.out == nil {
		d.replay.out = map[string]nodeproto.ReplayPoint{}
	}
	d.replay.out[id] = nodeproto.ReplayPoint{Token: token, Read: read}
}

// saveReplay hands the points noted to the next manager (Run, once the machines' connections ended).
func (d *Devices) saveReplay(ctx context.Context) {
	d.replay.mu.Lock()
	points := d.replay.out
	d.replay.out = nil
	d.replay.mu.Unlock()
	if d.opts.Store == nil || len(points) == 0 {
		return
	}
	if err := d.opts.Store.PutSetting(ctx, replayKey, savedReplay{Points: points, SavedAt: time.Now()}); err != nil {
		d.logf("handover: unread events of %d machines: %v", len(points), err)
		return
	}
	d.logf("handover: where %d machines' events were read, for the next manager", len(points))
}

// takeReplay is the point the last manager handed over for machine id, taken once; nil without one. The hand-over is
// read when a connection asks for its point (not only at start: the last manager may hand it over after this one
// started, the edge holding the nodes' connections until this one takes over).
func (d *Devices) takeReplay(ctx context.Context, id string) *nodeproto.ReplayPoint {
	d.replay.mu.Lock()
	defer d.replay.mu.Unlock()
	if p, ok := d.replay.in[id]; ok {
		delete(d.replay.in, id)
		return &p
	}
	if d.opts.Store == nil {
		return nil
	}
	var saved savedReplay
	ok, err := d.opts.Store.TakeSetting(ctx, replayKey, &saved)
	if err != nil {
		d.logf("handover: unread events: %v", err)
		return nil
	}
	if !ok || time.Since(saved.SavedAt) > replayStale || len(saved.Points) == 0 {
		return nil
	}
	if d.replay.in == nil {
		d.replay.in = map[string]nodeproto.ReplayPoint{}
	}
	for mid, p := range saved.Points {
		d.replay.in[mid] = p
	}
	p, ok := d.replay.in[id]
	if !ok {
		return nil
	}
	delete(d.replay.in, id)
	return &p
}

// putBackReplay keeps p for machine id's next connection: the one that took it never asked the node.
func (d *Devices) putBackReplay(id string, p *nodeproto.ReplayPoint) {
	if p == nil {
		return
	}
	d.replay.mu.Lock()
	defer d.replay.mu.Unlock()
	if d.replay.in == nil {
		d.replay.in = map[string]nodeproto.ReplayPoint{}
	}
	if _, ok := d.replay.in[id]; !ok {
		d.replay.in[id] = *p
	}
}
