package source

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/proto"
)

func finishTestScan(r *Reader, n int, bytes int, limited bool) *ownerScan {
	key := ownerScanKey{from: ownerT0.Add(time.Duration(n) * time.Hour)}
	sc := &ownerScan{done: make(chan struct{}), cancel: func() {}, limited: limited,
		unread: []ownerGap{{text: strings.Repeat("x", bytes)}}}
	r.mu.Lock()
	r.scans[key] = sc
	r.mu.Unlock()
	r.finishScan(key, sc)
	return sc
}

func TestOwnerCacheMovesOversizedAndLimitedScansToHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		finishTestScan(r, 0, ownerRetainBytes+1, false)
		finishTestScan(r, 1, 32, true)
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.scans) != 0 || len(r.handoffs) != 1 || r.timer == nil {
			t.Fatalf("oversized/limited results did not get one handoff: scans=%d handoffs=%d timer=%v",
				len(r.scans), len(r.handoffs), r.timer)
		}
		if _, newest := r.handoffs[ownerScanKey{from: ownerT0.Add(time.Hour)}]; !newest {
			t.Fatal("the handoff slot did not keep the newest result")
		}
	})
}

func TestOwnerHandoffRefusesResultsOverItsByteCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		finishTestScan(r, 0, ownerRetainBytes+1, false)
		finishTestScan(r, 1, ownerHandoffBytes+1, false)
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.scans) != 0 {
			t.Fatalf("a result over the handoff cap stayed in the cache: %d", len(r.scans))
		}
		if _, over := r.handoffs[ownerScanKey{from: ownerT0.Add(time.Hour)}]; over {
			t.Fatal("a result over ownerHandoffBytes took the handoff slot")
		}
		if _, kept := r.handoffs[ownerScanKey{from: ownerT0}]; !kept || len(r.handoffs) != 1 {
			t.Fatalf("a refused result displaced the newest one that fits: %d handoffs", len(r.handoffs))
		}
	})
}

func TestOwnerHandoffExpiresAfterIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		finishTestScan(r, 0, ownerRetainBytes+1, false)
		finishTestScan(r, 1, ownerRetainBytes+1, false)
		time.Sleep(ownerHandoffIdle - time.Second) // sleep-ok: advances only the synctest clock, never wall time
		synctest.Wait()
		r.mu.Lock()
		_, kept := r.handoffs[ownerScanKey{from: ownerT0.Add(time.Hour)}]
		n := len(r.handoffs)
		r.mu.Unlock()
		if !kept || n != 1 {
			t.Fatalf("before its idle lease ended the slot held %d results, newest kept=%v", n, kept)
		}
		time.Sleep(2 * time.Second) // sleep-ok: advances only the synctest clock, never wall time
		synctest.Wait()
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.handoffs) != 0 || r.timer != nil {
			t.Fatalf("an idle handoff outlived ownerHandoffIdle without another request: %d, timer %v", len(r.handoffs), r.timer)
		}
	})
}

func TestOwnerCacheExpiresWithoutAnotherRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		if sc := finishTestScan(r, 0, 32, false); sc.cancel != nil {
			t.Fatal("finished scan retained its context")
		}
		time.Sleep(ownerCacheTTL / 2) // sleep-ok: advances only the synctest clock, never wall time
		finishTestScan(r, 1, 32, false)
		time.Sleep(ownerCacheTTL / 2) // sleep-ok: advances only the synctest clock, never wall time
		synctest.Wait()
		r.mu.Lock()
		if len(r.scans) != 1 || r.timer == nil {
			t.Errorf("first deadline: %d scans", len(r.scans))
		}
		r.mu.Unlock()
		time.Sleep(ownerCacheTTL / 2) // sleep-ok: advances only the synctest clock, never wall time
		synctest.Wait()
		r.mu.Lock()
		defer r.mu.Unlock()
		if len(r.scans) != 0 || r.timer != nil {
			t.Fatalf("idle results/timer remain: %d", len(r.scans))
		}
	})
}

func TestOwnerCacheEvictsByTotalBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		for i := 0; i < 3; i++ {
			finishTestScan(r, i, ownerCacheBytes/2-1024, false)
			time.Sleep(time.Second) // sleep-ok: advances only the synctest clock, never wall time
		}
		if len(r.scans) != 2 || r.cacheBytes() > ownerCacheBytes {
			t.Fatalf("bytes=%d entries=%d", r.cacheBytes(), len(r.scans))
		}
		if _, ok := r.scans[ownerScanKey{from: ownerT0}]; ok {
			t.Fatal("oldest scan survived byte eviction")
		}
	})
}

func TestOwnerCacheCountAndInflightBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		defer r.Close()
		for i := 0; i < ownerCacheMax; i++ {
			r.scans[ownerScanKey{from: ownerT0.Add(time.Duration(i) * time.Hour)}] = &ownerScan{done: make(chan struct{})}
		}
		if _, err := r.scanCached(context.Background(), ownerScanKey{}, func() []ownerTarget { return nil }); err != errStillReading {
			t.Fatalf("in-flight cache should refuse another read: %v", err)
		}
		if len(r.scans) != ownerCacheMax {
			t.Fatalf("entries=%d", len(r.scans))
		}
		clear(r.scans)
		for i := 0; i < ownerCacheMax; i++ {
			finishTestScan(r, i, 10, false)
			time.Sleep(time.Second) // sleep-ok: advances only the synctest clock, never wall time
		}
		r.mu.Lock()
		if !r.dropOldest() {
			t.Fatal("no completed scan evicted")
		}
		r.mu.Unlock()
		finishTestScan(r, ownerCacheMax, 10, false)
		if len(r.scans) != ownerCacheMax {
			t.Fatalf("entries=%d", len(r.scans))
		}
	})
}

func TestOwnerCacheStopsAndCancelsReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := New(nil)
		finishTestScan(r, 0, 32, false)
		ctx, cancel := context.WithCancel(context.Background())
		sc := &ownerScan{done: make(chan struct{}), cancel: cancel}
		key := ownerScanKey{}
		r.scans[key] = sc
		r.reads.Add(1)
		go func() {
			defer r.reads.Done()
			<-ctx.Done()
			r.finishScan(key, sc)
		}()
		r.Close()
		synctest.Wait()
		if !r.closed || len(r.scans) != 0 || len(r.handoffs) != 0 || r.timer != nil || ctx.Err() == nil {
			t.Fatal("service shutdown did not release the reader")
		}
		r.Close()
		if _, err := r.scanCached(context.Background(), key, func() []ownerTarget { t.Fatal("listed targets after shutdown"); return nil }); err == nil {
			t.Fatal("stopped reader accepted another scan")
		}
	})
}

func TestOwnerModuleUsesSynchronousStopHook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := (&fakeHost{owners: true}).start(t)
		ports := struct {
			seam.RouteTable
			seam.Access
			seam.BodyErrors
			seam.Defects
		}{}
		reg := seam.NewRegistry(ports, ports, ports, ports)
		reg.Register(NewModule(h))
		reg.Seal()
		reg.Stopped()
		_, ok, err := reg.RunTool(context.Background(), ToolName, []byte(`{"since":"2026-11-10","until":"2026-11-11"}`))
		if !ok || err == nil || !strings.Contains(err.Error(), "reader stopped") {
			t.Fatalf("stop hook did not close reader: %v, %v", ok, err)
		}
	})
}

func TestOwnerHandoffRenewalNeverExtendsPastAbsoluteAge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := (&fakeHost{owners: true}).start(t)
		r := New(h)
		defer r.Close()
		key := ownerScanKey{from: ownerT0}
		sc := finishTestScan(r, 0, ownerRetainBytes+1, false)
		for range 4 {
			time.Sleep(2 * time.Minute) // sleep-ok: advances only the synctest clock, never wall time
			got, err := r.scanCached(context.Background(), key, func() []ownerTarget {
				t.Fatal("a renewed handoff listed the fleet again")
				return nil
			})
			if err != nil || got != sc {
				t.Fatalf("handoff retry: %v %v", got, err)
			}
		}
		// Minute 9.5: one more idle renewal before the absolute deadline.
		time.Sleep(90 * time.Second) // sleep-ok: advances only the synctest clock, never wall time
		if _, err := r.scanCached(context.Background(), key, func() []ownerTarget {
			t.Fatal("the handoff expired before its absolute age")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// Just past minute 10; renewal must not move this deadline.
		time.Sleep(31 * time.Second) // sleep-ok: advances only the synctest clock, never wall time
		synctest.Wait()
		r.mu.Lock()
		_, kept := r.handoffs[key]
		r.mu.Unlock()
		if kept {
			t.Fatal("a handoff outlived its absolute age because callers kept renewing it")
		}

		listed := 0
		if _, err := r.scanCached(context.Background(), key, func() []ownerTarget {
			listed++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if listed != 1 {
			t.Fatalf("after absolute expiry the next call listed the fleet %d times", listed)
		}
	})
}

func TestOwnerTimedOutCallerRetriesAndPagesFromHandoff(t *testing.T) {
	from := ownerT0
	hold := make(chan struct{})
	h := (&fakeHost{owners: true,
		machines: []fakeMachine{
			{id: "mac", name: "Mac", reachable: true,
				sessions: []proto.Session{{SessionID: "s", Title: "S", UpdatedAt: from.Add(time.Hour)}}},
			// A huge gap makes the finished scan exceed the normal retain limit without a large transcript fixture.
			{id: "off", name: strings.Repeat("x", ownerRetainBytes+1)},
		},
		pages: &ownerPages{items: map[string][]proto.Item{
			"mac/s": {ownerText(1, from.Add(time.Minute), "A complete owner line for the retry test.")},
		}, hold: hold},
		senders: map[string]func(proto.SendersRequest) (proto.SendersResult, error){"mac": completeSearch},
	}).start(t)
	r := New(h)
	defer r.Close()
	key := ownerScanKey{from: from, until: from.Add(24 * time.Hour)}
	targets := func() []ownerTarget { return r.targets(context.Background(), from) }

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.scanCached(ctx, key, targets); !errors.Is(err, errStillReading) {
		t.Fatalf("the first call did not time out into the background read: %v", err)
	}
	r.mu.Lock()
	sc := r.scans[key]
	r.mu.Unlock()
	if sc == nil {
		t.Fatal("the background scan is missing")
	}
	close(hold)
	<-sc.done

	reads := h.pages.calls.Load()
	for range 2 { // the timed-out caller's retry and the following page request
		got, err := r.scanCached(context.Background(), key, targets)
		if err != nil || got != sc {
			t.Fatalf("retry did not reuse the handoff: got %p want %p, err %v", got, sc, err)
		}
	}
	if h.pages.calls.Load() != reads {
		t.Fatalf("the handoff reread the fleet: %d page calls before, %d after", reads, h.pages.calls.Load())
	}
}
