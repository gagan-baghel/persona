package devices

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func replayDevices(st *memStore) *Devices {
	return &Devices{opts: Options{Store: st}, logf: func(string, ...any) {}}
}

func TestResumePointSurvivesManagerShutdown(t *testing.T) {
	old := newTestDevices(t)
	node := &residentNode{}
	old.opts.DialNode = func(string) func(context.Context) (net.Conn, error) { return node.dial }
	old.cfg.Machines = []json.RawMessage{json.RawMessage(`{"id":"box","name":"box","kind":"ssh"}`)}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = old.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("manager did not stop")
		}
	})

	var token string
	var read uint64
	eventually(t, 10*time.Second, "manager read framed traffic", func() bool {
		m := old.cfgMachine("box")
		if m == nil {
			return false
		}
		m.mu.Lock()
		peer := m.peer
		m.mu.Unlock()
		if peer == nil {
			return false
		}
		token, read, _ = peer.ResumePoint()
		return token != "" && read > 0
	})
	stop()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("manager did not save its handover")
	}
	next := replayDevices(old.opts.Store.(*memStore))
	point := next.takeReplay(t.Context(), "box")
	if point == nil || point.Token != token || point.Read < read {
		t.Fatal("the next manager could not recover the stopped connection's replay point")
	}
}

// A stopping manager hands the next one where it read each machine's connection; the next one's connection to each
// machine takes its own point, once, whenever it connects, and keeps it for the next connection when the node was
// never asked.
func TestReplayPointsGoToTheNextManager(t *testing.T) {
	ctx, st := context.Background(), newMemStore()
	old := replayDevices(st)
	old.noteReplay("m0", nil)                       // no connection
	old.noteReplay("m0", rpc.New("m0", io.Discard)) // a connection never agreed resumable
	if len(old.replay.out) != 0 {
		t.Fatalf("noted without a resumable connection: %v", len(old.replay.out))
	}
	old.replay.out = map[string]nodeproto.ReplayPoint{"m1": {Token: "t1", Read: 7}, "m2": {Token: "t2", Read: 9}}
	old.saveReplay(ctx)

	next := replayDevices(st)
	if p := next.takeReplay(ctx, "m1"); p == nil || p.Token != "t1" || p.Read != 7 {
		t.Fatalf("m1: %+v", p)
	}
	if p := next.takeReplay(ctx, "m1"); p != nil {
		t.Fatalf("m1 taken twice: %+v", p)
	}
	if p := next.takeReplay(ctx, "m0"); p != nil {
		t.Fatalf("m0 had no point to hand over: %+v", p)
	}
	p2 := next.takeReplay(ctx, "m2")
	if p2 == nil || p2.Token != "t2" || p2.Read != 9 {
		t.Fatalf("m2: %+v", p2)
	}
	next.putBackReplay("m2", p2) // the handshake failed before the node answered
	if p := next.takeReplay(ctx, "m2"); p == nil || p.Token != "t2" {
		t.Fatalf("m2 after the failed handshake: %+v", p)
	}
	if _, ok := st.kv[replayKey]; ok {
		t.Fatal("the hand-over is still in the settings once taken")
	}
}

// Points handed over too long ago are not used; a manager with none to hand over leaves the last one's alone.
func TestReplayPointsStaleOrNone(t *testing.T) {
	ctx, st := context.Background(), newMemStore()
	if err := st.PutSetting(ctx, replayKey, savedReplay{Points: map[string]nodeproto.ReplayPoint{"m1": {Token: "t", Read: 1}},
		SavedAt: time.Now().Add(-replayStale - time.Second)}); err != nil {
		t.Fatal(err)
	}
	if p := replayDevices(st).takeReplay(ctx, "m1"); p != nil {
		t.Fatalf("a stale hand-over used: %+v", p)
	}
	if err := st.PutSetting(ctx, replayKey, savedReplay{Points: map[string]nodeproto.ReplayPoint{"m1": {Token: "t", Read: 1}},
		SavedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	replayDevices(st).saveReplay(ctx) // nothing noted
	if p := replayDevices(st).takeReplay(ctx, "m1"); p == nil {
		t.Fatal("a manager with nothing to hand over wrote over the last one's points")
	}
	if p := (&Devices{logf: func(string, ...any) {}}).takeReplay(ctx, "m1"); p != nil {
		t.Fatalf("no store: %+v", p)
	}
}
