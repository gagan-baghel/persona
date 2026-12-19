package hub

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestIsBackfillItemsParams(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"after_seq zero", `{"session_id":"s1","after_seq":0,"limit":500,"lazy_images":true}`, true},
		{"after_seq mid large limit", `{"session_id":"s1","after_seq":500,"limit":500,"lazy_images":true}`, true},
		{"after_seq zero default limit", `{"session_id":"s1","after_seq":0,"lazy_images":true}`, true},
		{"ws backlog after_seq no limit", `{"session_id":"s1","after_seq":120,"lazy_images":true}`, false},
		{"foreground turns", `{"session_id":"s1","turns":15,"fold_work":true,"lazy_images":true}`, false},
		{"generation probe", `{"session_id":"s1","before_seq":1,"limit":1,"lazy_images":true}`, false},
		{"paging older", `{"session_id":"s1","before_seq":200,"turns":10}`, false},
		{"fold open", `{"session_id":"s1","from_seq":10,"through_seq":20}`, false},
		{"user inputs index", `{"session_id":"s1","user_inputs":true,"meta_only":true}`, false},
		{"strict read", `{"session_id":"s1","after_seq":0,"limit":500,"strict_read":true}`, false},
	}
	for _, tc := range cases {
		if got := isBackfillItemsParams(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("%s: isBackfillItemsParams = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestHubBackfillSerializedAndYieldsToForeground(t *testing.T) {
	var bgActive atomic.Int32
	var bgPeak atomic.Int32
	bg1Entered := make(chan struct{})
	bg1Release := make(chan struct{})
	fgEntered := make(chan struct{})
	fgRelease := make(chan struct{})
	var bg2Entered atomic.Bool
	var bg1Once, fgOnce sync.Once

	m := wireNode(t, func(raw json.RawMessage) any {
		var p struct {
			SessionID string `json:"session_id"`
			Turns     int    `json:"turns"`
		}
		_ = json.Unmarshal(raw, &p)
		if p.Turns > 0 {
			fgOnce.Do(func() { close(fgEntered) })
			<-fgRelease
			return map[string]any{"items": []any{}, "history": "h1", "to_seq": 10}
		}
		cur := bgActive.Add(1)
		for {
			prev := bgPeak.Load()
			if cur <= prev || bgPeak.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer bgActive.Add(-1)
		switch p.SessionID {
		case "s-bg-1":
			bg1Once.Do(func() { close(bg1Entered) })
			<-bg1Release
		case "s-bg-2":
			bg2Entered.Store(true)
		}
		return map[string]any{"items": []any{}, "history": "h1", "from_seq": 0, "to_seq": 500, "more_after": true}
	})
	h := &Hub{byID: map[string]*Machine{"m1": m}, machines: []*Machine{m}}
	m.hub = h
	m.cfg.ID = "m1"

	bgCall := func(ctx context.Context, sid string) error {
		_, err := assistantLink{h}.deviceCallFrom(ctx, devicesOwner, assistantwire.DeviceCall{
			Device: "m1",
			Method: "session.items",
			Params: json.RawMessage(`{"session_id":"` + sid + `","after_seq":0,"limit":500,"lazy_images":true}`),
		})
		return err
	}

	errCh := make(chan error, 3)
	go func() { errCh <- bgCall(context.Background(), "s-bg-1") }()
	<-bg1Entered

	// Second backfill on the same machine must serialize behind bg1.
	bg2Done := make(chan error, 1)
	go func() { bg2Done <- bgCall(context.Background(), "s-bg-2") }()

	// Third backfill cancels while waiting and must return immediately without leaking.
	cancelCtx, cancel := context.WithCancel(context.Background())
	bg3Done := make(chan error, 1)
	go func() { bg3Done <- bgCall(cancelCtx, "s-bg-3") }()

	// Start a foreground HTTP /items?turns=15 request while bg1 is running: it must NOT wait for bg1.
	fgDone := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("GET", "/api/v1/sessions/m1/s-fg/items?turns=15&fold_work=1&lazy_images=1", nil)
		r.SetPathValue("sid", "s-fg")
		w := httptest.NewRecorder()
		h.sessionItems(w, r, m)
		fgDone <- w.Code
	}()
	select {
	case <-fgEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("foreground /items was blocked behind background backfill")
	}

	cancel()
	select {
	case err := <-bg3Done:
		if err == nil {
			t.Fatal("cancelled waiting backfill should fail")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancelled waiting backfill did not exit promptly")
	}

	// Release bg1 while foreground is still active: bg2 must still yield until foreground finishes.
	close(bg1Release)
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("bg1 failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("bg1 did not finish")
	}
	if bg2Entered.Load() {
		t.Fatal("bg2 entered while foreground /items was still active")
	}

	// Finish foreground; bg2 must immediately proceed and finish.
	close(fgRelease)
	select {
	case code := <-fgDone:
		if code != 200 {
			t.Fatalf("foreground /items code = %d, want 200", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("foreground /items did not finish")
	}
	select {
	case err := <-bg2Done:
		if err != nil {
			t.Fatalf("bg2 failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("bg2 starved after foreground finished")
	}
	if peak := bgPeak.Load(); peak != 1 {
		t.Fatalf("per-machine backfill peak concurrency = %d, want 1", peak)
	}
}

func TestHubGlobalBackfillCapAcrossMachines(t *testing.T) {
	var globalActive atomic.Int32
	var globalPeak atomic.Int32
	entered := make(chan string, 3)
	release := make(chan struct{})

	h := &Hub{byID: map[string]*Machine{}}
	for _, id := range []string{"m1", "m2", "m3"} {
		mid := id
		m := wireNode(t, func(json.RawMessage) any {
			cur := globalActive.Add(1)
			for {
				prev := globalPeak.Load()
				if cur <= prev || globalPeak.CompareAndSwap(prev, cur) {
					break
				}
			}
			defer globalActive.Add(-1)
			entered <- mid
			<-release
			return map[string]any{"items": []any{}, "history": "h1", "from_seq": 0, "to_seq": 10}
		})
		m.hub = h
		m.cfg.ID = mid
		h.byID[mid] = m
		h.machines = append(h.machines, m)
	}

	done := make(chan error, 3)
	for _, id := range []string{"m1", "m2", "m3"} {
		mid := id
		go func() {
			_, err := assistantLink{h}.deviceCallFrom(context.Background(), devicesOwner, assistantwire.DeviceCall{
				Device: mid,
				Method: "session.items",
				Params: json.RawMessage(`{"session_id":"s1","after_seq":0,"limit":500,"lazy_images":true}`),
			})
			done <- err
		}()
	}

	for range hubBackfillLimit {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("expected backfill slots to enter")
		}
	}
	// Release all; peak must never exceed hubBackfillLimit (2).
	close(release)
	for range 3 {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("backfill call failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("backfill call timed out")
		}
	}
	if peak := globalPeak.Load(); peak > hubBackfillLimit {
		t.Fatalf("global backfill peak = %d, want <= %d", peak, hubBackfillLimit)
	}
}
