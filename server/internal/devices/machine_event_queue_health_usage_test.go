package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// TestEventQueueHealthAndUsageUnderFullSessionQueue reproduces #32292:
// while the session queue stays full of incoming session updates, the newest health reading
// ("metrics") must be handled promptly (coalescing superseded readings rather than waiting behind
// or being dropped by session load), all "usage" reports must arrive in their original order without
// loss, and session updates must continue to make progress.
func TestEventQueueHealthAndUsageUnderFullSessionQueue(t *testing.T) {
	type delivery struct{ event, params string }
	var got []delivery
	q := &machineEventQueue{
		maxDepth:  4,
		drainWait: eventQueueDrainWait,
		wake:      make(chan struct{}, 1),
		handle: func(_ *rpc.Peer, event string, params json.RawMessage) {
			got = append(got, delivery{event, string(params)})
		},
	}

	nextSession := 1
	fillSessions := func() {
		for {
			q.mu.Lock()
			depth := len(q.items)
			q.mu.Unlock()
			if depth >= q.maxDepth {
				return
			}
			q.enqueue(nil, "sessions.changed", json.RawMessage(fmt.Sprintf(`{"s":%d}`, nextSession)))
			nextSession++
		}
	}

	// Fill the session queue completely and simulate an initial session event just completed.
	fillSessions()
	q.mu.Lock()
	first, ok := q.popLocked()
	q.mu.Unlock()
	if !ok || first.event != "sessions.changed" {
		t.Fatalf("first pop = (%+v, %v), want sessions.changed", first, ok)
	}
	q.dispatch(first)
	fillSessions()

	// Send multiple health readings and ordered usage reports while the session queue is full.
	for i := 1; i <= 3; i++ {
		if !q.enqueue(nil, "metrics", json.RawMessage(fmt.Sprintf(`{"m":%d}`, i))) {
			t.Fatalf("enqueue metrics #%d fell back to sync", i)
		}
	}
	for i := 1; i <= 5; i++ {
		if !q.enqueue(nil, "usage", json.RawMessage(fmt.Sprintf(`{"u":%d}`, i))) {
			t.Fatalf("enqueue usage #%d fell back to sync", i)
		}
	}
	// Send extra session updates to verify session overflow does not evict health or usage.
	for i := 0; i < 4; i++ {
		q.enqueue(nil, "sessions.changed", json.RawMessage(fmt.Sprintf(`{"s":%d}`, nextSession)))
		nextSession++
	}

	// Pop 1 after session load must promptly handle the newest health reading ({"m":3}),
	// not wait behind the full session queue and not drop metrics.
	q.mu.Lock()
	ev, ok := q.popLocked()
	q.mu.Unlock()
	if !ok {
		t.Fatal("expected event after health and usage arrived")
	}
	q.dispatch(ev)
	if ev.event != "metrics" || string(ev.params) != `{"m":3}` {
		t.Fatalf("first pop under full session queue = %s %s, want metrics {\"m\":3}", ev.event, ev.params)
	}
	fillSessions()

	// Continue pumping while keeping the session queue full and injecting newer health readings.
	var usageSeqs []string
	var metricSeqs []string
	sessionProgress := 0
	for step := 0; step < 12; step++ {
		if step == 3 {
			// Two health readings arrive before the next health turn; newest ({"m":5}) must win.
			q.enqueue(nil, "metrics", json.RawMessage(`{"m":4}`))
			q.enqueue(nil, "metrics", json.RawMessage(`{"m":5}`))
		}
		fillSessions()
		q.mu.Lock()
		next, ok := q.popLocked()
		q.mu.Unlock()
		if !ok {
			t.Fatalf("queue unexpectedly empty at step %d", step)
		}
		q.dispatch(next)
		switch next.event {
		case "usage":
			usageSeqs = append(usageSeqs, string(next.params))
		case "metrics":
			metricSeqs = append(metricSeqs, string(next.params))
		case "sessions.changed":
			sessionProgress++
		}
	}

	wantUsage := []string{`{"u":1}`, `{"u":2}`, `{"u":3}`, `{"u":4}`, `{"u":5}`}
	if !slices.Equal(usageSeqs, wantUsage) {
		t.Fatalf("usage delivery order under full session load = %v, want %v (all deliveries=%v)", usageSeqs, wantUsage, got)
	}
	wantMetrics := []string{`{"m":5}`}
	if !slices.Equal(metricSeqs, wantMetrics) {
		t.Fatalf("subsequent health readings = %v, want %v (newest coalesced reading handled promptly)", metricSeqs, wantMetrics)
	}
	if sessionProgress < 3 {
		t.Fatalf("session updates stalled under health/usage load: progress=%d, want >=3 (deliveries=%v)", sessionProgress, got)
	}
}

// TestEventQueueMetricsCoalescePreservesStatePutAndFlushBarrier verifies that coalesced health
// readings and queued usage reports never evict state.put at capacity=1 and never let flush return
// before state.put, metrics, and usage enqueued prior to flush have completed.
func TestEventQueueMetricsCoalescePreservesStatePutAndFlushBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stateA = `{"session_id":"A","state":{"launcher":"claude","cwd":"/work/a"}}`
		type delivery struct{ event, params string }
		var mu sync.Mutex
		var got []delivery
		gate := make(chan struct{})
		q := &machineEventQueue{
			maxDepth:  1,
			drainWait: eventQueueDrainWait,
			wake:      make(chan struct{}, 1),
			handle: func(_ *rpc.Peer, event string, params json.RawMessage) {
				<-gate
				mu.Lock()
				got = append(got, delivery{event, string(params)})
				mu.Unlock()
			},
		}

		q.enqueue(nil, "state.put", json.RawMessage(stateA))
		q.enqueue(nil, "metrics", json.RawMessage(`{"m":1}`))
		q.enqueue(nil, "metrics", json.RawMessage(`{"m":2}`))
		q.enqueue(nil, "usage", json.RawMessage(`{"u":1}`))
		q.enqueue(nil, "sessions.revs", json.RawMessage(`{"r":1}`))

		flushed := make(chan bool, 1)
		go func() { flushed <- q.flush(t.Context()) }()
		synctest.Wait()

		// Pop and dispatch events one by one; flush must stay blocked until all three survivors finish.
		for i := 0; i < 3; i++ {
			q.mu.Lock()
			ev, ok := q.popLocked()
			q.mu.Unlock()
			if !ok {
				t.Fatalf("pop #%d unexpectedly empty", i)
			}
			go q.dispatch(ev)
			synctest.Wait()
			select {
			case done := <-flushed:
				t.Fatalf("flush returned %v early while %s %s was still in flight", done, ev.event, ev.params)
			default:
			}
			gate <- struct{}{}
			synctest.Wait()
			if i < 2 {
				select {
				case done := <-flushed:
					t.Fatalf("flush returned %v after only %d/3 survivors completed", done, i+1)
				default:
				}
			}
		}

		select {
		case done := <-flushed:
			if !done {
				t.Fatal("flush returned false after all survivors completed")
			}
		default:
			t.Fatal("flush did not return after all survivors completed")
		}

		want := []delivery{
			{"metrics", `{"m":2}`},
			{"usage", `{"u":1}`},
			{"state.put", stateA},
		}
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(got, want) {
			t.Fatalf("delivered = %v, want %v", got, want)
		}
		if dropped := q.dropped.Load(); dropped != 1 {
			t.Fatalf("dropped = %d, want 1 (only sessions.revs)", dropped)
		}
	})
}

// TestMachineHealthAndUsageStayCurrentUnderFullSessionLoad exercises the live Machine event queue
// worker with real onMetrics and onUsage handlers while keeping the session queue full.
func TestMachineHealthAndUsageStayCurrentUnderFullSessionLoad(t *testing.T) {
	t.Setenv(EnvAsyncEventQueue, "1")
	synctest.Test(t, func(t *testing.T) {
		sessionEntered := make(chan struct{}, 64)
		sessionRelease := make(chan struct{})
		var releaseOnce sync.Once
		releaseAll := func() { releaseOnce.Do(func() { close(sessionRelease) }) }
		defer releaseAll()
		var sessionCount int
		var sessionMu sync.Mutex

		d := New(Options{
			Hub:   &fakeHost{},
			Store: newMemStore(),
			OnEvent: func(_ string, event string, _ json.RawMessage) bool {
				if event == "sessions.changed" {
					sessionEntered <- struct{}{}
					<-sessionRelease
					sessionMu.Lock()
					sessionCount++
					sessionMu.Unlock()
					return true
				}
				return false
			},
		})
		m := newMachine(d, MachineConfig{ID: "busy-box", Kind: "ssh"})
		m.ctx, m.stop = context.WithCancel(t.Context())
		defer m.stop()

		q := m.ensureEventQueue()
		q.mu.Lock()
		q.maxDepth = 4
		q.mu.Unlock()

		// Fill session queue so worker blocks in the first sessions.changed and 4 more fill q.items.
		sessionPayload := json.RawMessage(`{"sessions":[]}`)
		for i := 0; i < 5; i++ {
			m.dispatchPeerEvent(nil, "sessions.changed", sessionPayload)
		}
		synctest.Wait()
		select {
		case <-sessionEntered:
		default:
			t.Fatal("worker did not enter first sessions.changed")
		}

		// While the session queue is full, send two health readings (older then newer) and three
		// ordered usage reports (a full snapshot followed by two incremental updates).
		now := time.Now()
		oldCPU, newCPU := 15.0, 77.0
		m1, _ := json.Marshal(map[string]any{"sample": proto.MetricSample{T: now.Add(-5 * time.Second).Unix(), CPU: &oldCPU}})
		m2, _ := json.Marshal(map[string]any{"sample": proto.MetricSample{T: now.Unix(), CPU: &newCPU}})
		m.dispatchPeerEvent(nil, "metrics", m1)
		m.dispatchPeerEvent(nil, "metrics", m2)

		min1 := now.Truncate(time.Minute).Unix()
		u1, _ := json.Marshal(map[string]any{
			"full": true,
			"buckets": []proto.UsageBucket{
				{Minute: min1, Model: "claude-sonnet", Output: 10, Requests: 1},
			},
		})
		u2, _ := json.Marshal(map[string]any{
			"buckets": []proto.UsageBucket{
				{Minute: min1, Model: "claude-sonnet", Output: 25, Requests: 2},
			},
		})
		u3, _ := json.Marshal(map[string]any{
			"buckets": []proto.UsageBucket{
				{Minute: min1, Model: "claude-opus", Output: 40, Requests: 3},
			},
		})
		m.dispatchPeerEvent(nil, "usage", u1)
		m.dispatchPeerEvent(nil, "usage", u2)
		m.dispatchPeerEvent(nil, "usage", u3)

		// Overflow the session queue with additional session updates to confirm health & usage survive.
		for i := 0; i < 6; i++ {
			m.dispatchPeerEvent(nil, "sessions.changed", sessionPayload)
		}

		// Release the in-flight session event while keeping the session queue full.
		// The newest health reading (CPU 77) must be applied promptly on the very next turn,
		// before the session backlog drains!
		sessionRelease <- struct{}{}
		synctest.Wait()

		gotMetric := d.metrics.now(m.cfg.ID, now)
		if gotMetric == nil || gotMetric.CPU == nil || *gotMetric.CPU != newCPU || gotMetric.T != now.Unix() {
			t.Fatalf("latest health reading after first turn = %+v, want CPU=%.0f T=%d", gotMetric, newCPU, now.Unix())
		}

		// Step through a few more session updates while keeping the session queue full.
		for step := 0; step < 4; step++ {
			m.dispatchPeerEvent(nil, "sessions.changed", sessionPayload)
			select {
			case <-sessionEntered:
				sessionRelease <- struct{}{}
			default:
			}
			synctest.Wait()
		}

		// Release any remaining session events cleanly.
		releaseAll()
		synctest.Wait()

		// Verify all three usage reports arrived in their original order:
		// u1 (full: min1=10) -> u2 (min1=25) -> u3 (min2=40), total tokens = 65.
		var gotTokens int64
		for _, mu := range d.Usage().Machines {
			if string(mu.ID) == m.cfg.ID {
				gotTokens = mu.Tokens
			}
		}
		if gotTokens != 65 {
			t.Fatalf("usage tokens = %d, want 65 (u1 full 10 -> u2 25 -> u3 40)", gotTokens)
		}

		sessionMu.Lock()
		progressed := sessionCount
		sessionMu.Unlock()
		if progressed < 4 {
			t.Fatalf("session updates processed = %d, want >= 4", progressed)
		}
	})
}

// TestEventQueueUsageLaneBoundedUnderUsageOnlyFlood verifies that the dedicated usage lane still
// enforces its own memory bound when usage reports alone flood without a consumer, retaining the
// newest reports in order and recording drops.
func TestEventQueueUsageLaneBoundedUnderUsageOnlyFlood(t *testing.T) {
	var got []string
	q := &machineEventQueue{
		maxDepth:      4,
		usageMaxDepth: 2,
		drainWait:     eventQueueDrainWait,
		wake:          make(chan struct{}, 1),
		handle: func(_ *rpc.Peer, _ string, params json.RawMessage) {
			got = append(got, string(params))
		},
	}
	for i := 1; i <= 4; i++ {
		q.enqueue(nil, "usage", json.RawMessage(fmt.Sprintf(`{"u":%d}`, i)))
	}
	q.drain()
	want := []string{`{"u":3}`, `{"u":4}`}
	if !slices.Equal(got, want) {
		t.Fatalf("usage lane drained %v, want %v", got, want)
	}
	if dropped := q.dropped.Load(); dropped != 2 {
		t.Fatalf("dropped = %d, want 2", dropped)
	}
}
