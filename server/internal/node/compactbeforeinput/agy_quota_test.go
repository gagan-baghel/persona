package compactbeforeinput

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyQuotaRestartLeaseAndPacing(t *testing.T) {
	const scope = "example-launcher"
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var state devicewire.AgyIdleQuotas
	failSave := true
	lostAck := false
	// Each restart uses a new connection and the manager's last saved revision.
	restart := func() *AgyQuotaGate {
		t.Helper()
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		node, manager := rpc.New("n", a), rpc.New("m", b)
		manager.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			if method != devicewire.MethodSaveAgyIdleQuotas {
				return nil, errors.New("unexpected manager request")
			}
			if failSave {
				return nil, errors.New("storage unavailable")
			}
			var update devicewire.AgyIdleQuotas
			if err := json.Unmarshal(params, &update); err != nil {
				return nil, err
			}
			if update.Revision != state.Revision {
				return devicewire.SaveAgyIdleQuotasReply{State: state}, nil
			}
			state = update
			state.Revision++
			if lostAck {
				return nil, errors.New("lost acknowledgement")
			}
			return devicewire.SaveAgyIdleQuotasReply{Saved: true, State: state}, nil
		}
		go manager.Serve(t.Context(), b)
		go node.Serve(t.Context(), a)
		mu.Lock()
		defer mu.Unlock()
		g := new(AgyQuotaGate)
		g.Restore(&state, node, nil)
		return g
	}
	g := restart()
	p, ok := g.Reserve(scope, start)
	if !ok || p.probe {
		t.Fatal("healthy account requires no quota store write")
	}
	g.Finish(p, "example-session", start, false, true)
	if _, ok := g.Reserve(scope, start.Add(time.Minute)); ok {
		t.Fatal("failed write discarded local cooldown")
	}
	mu.Lock()
	failSave = false
	mu.Unlock()
	g.Flush()
	at := start.Add(15 * time.Minute)
	g = restart()
	if _, ok := g.Reserve(scope, at.Add(-time.Nanosecond)); ok {
		t.Fatal("restart forgot cooldown")
	}
	if _, ok := g.Reserve("another-launcher", start); !ok {
		t.Fatal("unrelated launcher blocked")
	}
	mu.Lock()
	lostAck = true
	mu.Unlock()
	if _, ok := g.Reserve(scope, at); ok {
		t.Fatal("unacknowledged probe admitted")
	}
	mu.Lock()
	lostAck = false
	mu.Unlock()
	if _, ok := g.Reserve(scope, at); ok {
		t.Fatal("a stale writer overwrote the lease")
	}

	at = at.Add(probeLease)
	g = restart()
	if _, ok := g.Reserve(scope, at.Add(-time.Nanosecond)); ok {
		t.Fatal("restart forgot live probe's lease")
	}
	const contenders = 32
	admitted := make(chan AgyQuotaPermit, contenders)
	var wg sync.WaitGroup
	for range contenders {
		wg.Go(func() {
			if permit, ok := g.Reserve(scope, at); ok {
				admitted <- permit
			}
		})
	}
	wg.Wait()
	if len(admitted) != 1 {
		t.Fatalf("admitted %d concurrent probes", len(admitted))
	}
	probe := <-admitted
	if !probe.probe {
		t.Fatal("admission after lease expiry was not a probe")
	}
	g.Finish(probe, "example-session", at, true, false)
	g = restart()
	check := func(after time.Duration, want bool) {
		t.Helper()
		if permit, ok := g.Reserve(scope, at.Add(after)); ok != want || permit.probe {
			t.Fatalf("recovery after %v: allowed=%v probe=%v, want allowed=%v", after, ok, permit.probe, want)
		}
	}
	check(10*time.Minute-time.Nanosecond, false)
	check(10*time.Minute, true)
	g = restart()
	check(time.Hour-time.Nanosecond, false)
	check(time.Hour, true)
	check(69*time.Minute, false)
	check(70*time.Minute, true)
	// A quiet hour returns the account to normal concurrency.
	check(2*time.Hour+11*time.Minute, true)
	check(2*time.Hour+11*time.Minute, true)

	// A stored failure with a lost reply makes the next write conflict even
	// when it belongs to a different account. Neither pause may disappear.
	a, okA := g.Reserve("account-a", at)
	b, okB := g.Reserve("account-b", at)
	if !okA || !okB {
		t.Fatal("unrelated accounts were not admitted")
	}
	mu.Lock()
	lostAck = true
	mu.Unlock()
	g.Finish(a, "first", at, false, true)
	mu.Lock()
	lostAck = false
	mu.Unlock()
	g.Finish(b, "second", at, false, true)
	if _, ok := g.Reserve("account-b", at.Add(time.Minute)); ok {
		t.Fatal("revision conflict discarded another account's cooldown")
	}
	g.Flush()
	g = restart()
	for _, key := range []string{"account-a", "account-b"} {
		if _, ok := g.Reserve(key, at.Add(time.Minute)); ok {
			t.Fatalf("restart discarded %s cooldown after a lost acknowledgement", key)
		}
	}
}

func TestAgyQuotaLateParallelResultsAndProfiles(t *testing.T) {
	var g AgyQuotaGate
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	first := proto.AgyAccountScope("agy@one", "fallback")
	other := proto.AgyAccountScope("agy@two", "fallback")
	a, okA := g.Reserve(first, now)
	b, okB := g.Reserve(first, now)
	if !okA || !okB {
		t.Fatal("healthy starts were throttled")
	}
	g.Finish(a, "one", now, false, true)
	g.Finish(b, "two", now, false, true)
	if _, ok := g.Reserve(other, now); !ok {
		t.Fatal("quota leaked to a different profile")
	}
	now = now.Add(15 * time.Minute)
	probe, ok := g.Reserve(first, now)
	if !ok || !probe.probe {
		t.Fatal("two in-flight refusals doubled the first cooldown")
	}
	g.Finish(b, "two", now, true, false)
	if _, ok := g.Reserve(first, now); ok {
		t.Fatal("a pre-outage success released the probe")
	}
	g.Finish(probe, "one", now, true, false)
	g.Finish(a, "one", now, false, true)
	if _, ok := g.Reserve(first, now.Add(10*time.Minute)); !ok {
		t.Fatal("a pre-outage failure superseded a successful probe")
	}
}

func TestAgyQuotaFailedProbesAndManualReplenishment(t *testing.T) {
	var g AgyQuotaGate
	const scope = "launcher"
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	row := proto.Session{SessionID: "first", UpdatedAt: now}
	p, ok := g.Reserve(scope, now)
	if !ok {
		t.Fatal("healthy account refused")
	}
	for i, minutes := range []int{15, 30, 60, 120, 120} {
		// Even a non-quota failure of a probe does not prove recovery.
		g.Finish(p, row.SessionID, now, false, i != 1)
		row.UpdatedAt = now.Add(time.Second)
		now = now.Add(time.Duration(minutes) * time.Minute)
		if _, ok := g.Reserve(scope, now.Add(-time.Nanosecond)); ok {
			t.Fatalf("admitted a probe before the %d-minute cooldown expired", minutes)
		}
		if ready, retry := g.Ready(scope, row, now); !ready || !retry {
			t.Fatal("settling metadata lost the session's idle eligibility")
		}
		p, ok = g.Reserve(scope, now)
		if !ok || !p.probe {
			t.Fatalf("missed recovery probe after %d minutes", minutes)
		}
		if _, ok := g.Reserve(scope, now.Add(probeLease)); ok {
			t.Fatal("lease expiry released a live probe")
		}
	}
	g.Finish(p, row.SessionID, now, true, false)
	if ready, retry := g.Ready(scope, row, now.Add(recoverySpacing)); !ready || retry {
		t.Fatal("manual replenishment did not restore paced traffic")
	}
}

func TestAgyQuotaMissingConnectionRefusesProbe(t *testing.T) {
	var g AgyQuotaGate
	now := time.Now().UTC()
	g.Restore(&devicewire.AgyIdleQuotas{Scopes: map[string]devicewire.AgyIdleQuota{
		"launcher": {Failures: 1, FailedAt: now.Add(-time.Hour)},
	}}, nil, nil)
	if _, ok := g.Reserve("launcher", now); ok {
		t.Fatal("missing manager connection admitted a probe without a durable lease")
	}
}
