package kbhistory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

// Stop a live run between pages. A subsequent manager must find neither a
// busy driver nor a stale lease and must resume at the durable cursor.
func TestHistoryWaitReleasesDriverOnStopShutdownOrRevocation(t *testing.T) {
	for _, action := range []string{"stop", "shutdown", "revoke"} {
		t.Run(action, func(t *testing.T) {
			ht := newHistoryTest(t, directChat(30))
			p := ht.plan(true, nil).(*testPlan)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			waiting, release := make(chan struct{}), make(chan struct{})
			ht.d.sleep = func(ctx context.Context, d time.Duration) error {
				if ht.src.count("page") == 1 {
					select {
					case <-waiting:
					default:
						close(waiting)
					}
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-release:
					}
				}
				return ht.clock.Sleep(ctx, d)
			}
			done := make(chan error, 1)
			go func() { done <- ht.d.runOnce(ctx) }()
			select {
			case <-waiting:
			case err := <-done:
				t.Fatalf("ended before the second page wait: %v", err)
			}
			if !ht.driver.BusyElsewhere(ht.data) {
				t.Fatal("active driver reported idle")
			}
			switch action {
			case "stop":
				if _, err := ht.driver.Call(ctx, "kb_history_stop", nil); err != nil {
					t.Fatal(err)
				}
			case "shutdown":
				cancel()
			case "revoke":
				// The host withdraws approval without changing the listing.
				p.Approved = nil
				if err := writeJSONFile(p.path(), p); err != nil {
					t.Fatal(err)
				}
			}
			close(release)
			err := <-done
			if action == "shutdown" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("shutdown: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			st := ht.state("a")
			if ht.src.pages != 1 || st.Cursor != "15" || st.Written != 15 {
				t.Fatalf("progress after %s: calls %v state %+v", action, ht.src.calls, st)
			}
			if ht.driver.BusyElsewhere(ht.data) || ht.src.inflight.Load() != 0 || ht.d.lock != nil || ht.d.pollDeferred != nil {
				t.Fatal("driver still owns work after returning")
			}
			if !ht.driver.calls.TryLock() {
				t.Fatal("call lock not released")
			}
			ht.driver.calls.Unlock()
			fresh := NewDriver(ht.driver.host, "test-2")
			ht.d = fresh.newRun(ht.data)
			ht.d.now, ht.d.sleep = ht.clock.Now, ht.clock.Sleep
			if action != "shutdown" {
				before := len(ht.src.calls)
				ht.run()
				if len(ht.src.calls) != before {
					t.Fatalf("restart contacted a blocked source: %v", ht.src.calls)
				}
				if _, err := fresh.Call(t.Context(), "kb_history_resume", []byte(`{"source":"chat"}`)); err != nil {
					t.Fatal(err)
				}
			}
			ht.run()
			if ht.src.pages != 2 || ht.src.queries[1].Before != "15" || ht.state("a").State != history.HistoryDone || len(ht.kept("a")) != 30 || fresh.BusyElsewhere(ht.data) {
				t.Fatalf("failed to resume once: queries %+v, state %+v", ht.src.queries, ht.state("a"))
			}
		})
	}
}

type stopDuringDiscovery struct {
	testHost
	cancel context.CancelFunc
}

func (h stopDuringDiscovery) Archives(ctx context.Context) ([]history.ArchiveSource, error) {
	if h.cancel != nil {
		h.cancel()
	} else if err := h.ht.e.WriteStop(history.KBHistoryStop{Code: "asked", By: "tool"}); err != nil {
		return nil, err
	}
	return h.testHost.Archives(ctx)
}

func TestHistoryStopDuringDiscoveryPreventsListing(t *testing.T) {
	ht := newHistoryTest(t, directChat(1))
	d := NewDriver(stopDuringDiscovery{testHost: testHost{ht.src, ht}}, "listing")
	_, err := d.ListChats(t.Context(), ht.data, testSource)
	var h *Halt
	if !errors.As(err, &h) || h.why.Code != "asked" || ht.src.count("chats") != 0 {
		t.Fatalf("listed after STOP: calls %v err %v", ht.src.calls, err)
	}
	if !d.calls.TryLock() {
		t.Fatal("listing held the call lock")
	}
	d.calls.Unlock()
}

func TestHistoryShutdownDuringDiscoveryPreventsListing(t *testing.T) {
	ht := newHistoryTest(t, directChat(1))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	d := NewDriver(stopDuringDiscovery{testHost{ht.src, ht}, cancel}, "listing")
	_, err := d.ListChats(ctx, ht.data, testSource)
	if !errors.Is(err, context.Canceled) || ht.src.count("chats") != 0 {
		t.Fatalf("listed after shutdown: calls %v err %v", ht.src.calls, err)
	}
	if !d.calls.TryLock() {
		t.Fatal("listing held the call lock")
	}
	d.calls.Unlock()
}
