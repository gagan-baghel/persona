package devices

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDevicesReadPriorityGateBackfillYieldsToForeground(t *testing.T) {
	d := &Devices{}
	m := &Machine{d: d}

	// Acquire backfill slot 1 on machine m.
	rel1, err := d.acquireBackfillRead(context.Background(), m)
	if err != nil {
		t.Fatalf("acquire first backfill: %v", err)
	}

	// Second backfill on the same machine must wait behind rel1.
	bg2Acquired := make(chan func(), 1)
	go func() {
		rel, err := d.acquireBackfillRead(context.Background(), m)
		if err != nil {
			t.Errorf("bg2 acquire: %v", err)
			return
		}
		bg2Acquired <- rel
	}()

	// Foreground read enters immediately without waiting for bg1.
	leaveFG := d.enterForegroundRead(m)

	// Releasing bg1 while foreground is active must keep bg2 blocked.
	rel1()
	select {
	case rel := <-bg2Acquired:
		rel()
		t.Fatal("bg2 acquired while foreground read was active")
	default:
	}

	// A cancelled waiter exits promptly.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.acquireBackfillRead(cctx, m); err == nil {
		t.Fatal("cancelled context should fail acquireBackfillRead")
	}

	// Ending foreground immediately unblocks bg2.
	leaveFG()
	select {
	case rel2 := <-bg2Acquired:
		rel2()
	case <-time.After(3 * time.Second):
		t.Fatal("bg2 did not unblock after foreground ended")
	}
}

func TestDevicesReadPriorityRaceAndGlobalLimit(t *testing.T) {
	d := &Devices{}
	machines := []*Machine{{d: d}, {d: d}, {d: d}}
	var active atomic.Int32
	var peak atomic.Int32
	entered := make(chan struct{}, 3)
	release := make(chan struct{})

	var wg sync.WaitGroup
	for _, m := range machines {
		machine := m
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, err := d.acquireBackfillRead(context.Background(), machine)
			if err != nil {
				t.Errorf("acquire: %v", err)
				return
			}
			cur := active.Add(1)
			for {
				prev := peak.Load()
				if cur <= prev || peak.CompareAndSwap(prev, cur) {
					break
				}
			}
			entered <- struct{}{}
			<-release
			active.Add(-1)
			rel()
		}()
	}

	for range devicesBackfillLimit {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("expected global backfill slots to enter")
		}
	}
	close(release)
	wg.Wait()
	if got := peak.Load(); got > devicesBackfillLimit {
		t.Fatalf("global backfill peak = %d, want <= %d", got, devicesBackfillLimit)
	}
}

func TestDevicesReadClassification(t *testing.T) {
	if !isBackfillItemsParams(json.RawMessage(`{"session_id":"s1","after_seq":0,"limit":500,"lazy_images":true}`)) {
		t.Fatal("expected after_seq=0 limit=500 to be classified as backfill")
	}
	if isBackfillItemsParams(json.RawMessage(`{"session_id":"s1","turns":15,"fold_work":true}`)) {
		t.Fatal("turns=15 must not be classified as backfill")
	}
	if !isForegroundCallNodeRead("session.items", json.RawMessage(`{"session_id":"s1","turns":15,"fold_work":true}`)) {
		t.Fatal("turns=15 must be foreground")
	}
	if isForegroundCallNodeRead("session.items", json.RawMessage(`{"session_id":"s1","before_seq":1,"limit":1}`)) {
		t.Fatal("before_seq=1 generation probe must not block backfills as foreground")
	}
	if !isForegroundCallNodeRead("session.watch", json.RawMessage(`{"session_id":"s1"}`)) {
		t.Fatal("session.watch must be foreground")
	}
	if isForegroundRelayMethod("session.items", json.RawMessage(`{"session_id":"s1","before_seq":1,"limit":1,"lazy_images":true}`)) {
		t.Fatal("relayed before_seq=1 generation probe must not enter foreground gate")
	}
	if !isForegroundRelayMethod("session.items", json.RawMessage(`{"session_id":"s1","turns":15,"fold_work":true}`)) {
		t.Fatal("relayed turns=15 read must enter foreground gate")
	}
	if !isForegroundRelayMethod("session.item", json.RawMessage(`{"session_id":"s1","item_id":"1#0"}`)) {
		t.Fatal("relayed session.item must enter foreground gate")
	}
}
