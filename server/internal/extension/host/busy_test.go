package host

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// busy has p's program report params as host.busy. The program sends the event before it answers, and the host takes
// events in order, so the report is in once this returns.
func busy(t *testing.T, p *Proc, params string) {
	t.Helper()
	if err := p.Call(context.Background(), "demo.busy", json.RawMessage(params), nil); err != nil {
		t.Fatal(err)
	}
}

func running(t *testing.T, s Spec) *Proc {
	t.Helper()
	p := Start(context.Background(), s)
	t.Cleanup(p.Stop)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := p.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	return p
}

// While the program reports sessions it is not idle; the latest count wins, zero frees it, and a report the host cannot
// read keeps the count before it.
func TestBusyHoldsUntilZero(t *testing.T) {
	s := spec(t, "rpc")
	s.Startup = true
	p := running(t, s)
	if !p.Idle() || p.Busy() != 0 {
		t.Fatal("idle before any report")
	}
	busy(t, p, `{"sessions": 2}`)
	if p.Idle() || p.Busy() != 2 {
		t.Fatalf("two sessions: idle %v, busy %d", p.Idle(), p.Busy())
	}
	busy(t, p, `{"sessions": 1}`)
	if p.Busy() != 1 {
		t.Fatal("the latest count wins:", p.Busy())
	}
	for _, bad := range []string{`{}`, `{"sessions": -1}`, `{"sessions": 1.5}`, `{"sessions": "2"}`} {
		busy(t, p, bad)
		if p.Busy() != 1 {
			t.Fatalf("%s changed the count: %d", bad, p.Busy())
		}
	}
	busy(t, p, `{"sessions": 0}`)
	if !p.Idle() || p.Busy() != 0 {
		t.Fatalf("zero: idle %v, busy %d", p.Idle(), p.Busy())
	}
}

// A report holds for BusyExpiry: one never followed by another (a stuck program) stops counting then.
func TestBusyExpires(t *testing.T) {
	s := spec(t, "rpc")
	s.Startup = true
	p := running(t, s)
	busy(t, p, `{"sessions": 3}`)
	p.mu.Lock()
	until := p.busyUntil
	p.mu.Unlock()
	if d := time.Until(until); d <= BusyExpiry-time.Minute || d > BusyExpiry {
		t.Fatalf("holds for %v, want about %v", d, BusyExpiry)
	}
	p.mu.Lock()
	p.busyUntil = time.Now().Add(-time.Millisecond) // BusyExpiry went by without a new report
	p.mu.Unlock()
	if !p.Idle() || p.Busy() != 0 {
		t.Fatalf("expired: idle %v, busy %d", p.Idle(), p.Busy())
	}
	busy(t, p, `{"sessions": 1}`)
	if p.Idle() {
		t.Fatal("a new report counts again")
	}
}

// The count belongs to the run that reported it: a restart or the program's exit clears it.
func TestBusyClearedWhenTheRunEnds(t *testing.T) {
	s := spec(t, "rpc")
	s.Startup = true
	p := running(t, s)
	first := pid(t, p)
	busy(t, p, `{"sessions": 2}`)
	p.Restart()
	waitFor(t, "a new run", func() bool { n, err := pidNow(p); return err == nil && n != first })
	if !p.Idle() || p.Busy() != 0 {
		t.Fatalf("after a restart: idle %v, busy %d", p.Idle(), p.Busy())
	}

	busy(t, p, `{"sessions": 2}`)
	_ = p.Call(context.Background(), "demo.exit", struct{}{}, nil)
	waitState(t, p, StateError)
	if p.Busy() != 0 {
		t.Fatal("after the program exited:", p.Busy())
	}
}

// An extension started by calls stays up while it reports sessions, and stops once it reports none.
func TestBusyKeepsALazyOneRunning(t *testing.T) {
	s := spec(t, "rpc")
	s.OnCall, s.Idle = true, 200*time.Millisecond
	p := Start(context.Background(), s)
	t.Cleanup(p.Stop)
	busy(t, p, `{"sessions": 1}`)
	n := pid(t, p)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for deadline := time.Now().Add(4 * s.Idle); time.Now().Before(deadline); <-tick.C { // well past Idle, HealthFirst ticks since
		if st, _ := p.Status(); st != StateRunning {
			t.Fatal("stopped while it reports a session:", st)
		}
	}
	if got, err := pidNow(p); err != nil || got != n {
		t.Fatal("the same run:", got, err)
	}
	busy(t, p, `{"sessions": 0}`)
	waitState(t, p, StateStopped)
}

func pidNow(p *Proc) (int, error) {
	var n int
	err := p.Call(context.Background(), "demo.pid", struct{}{}, &n)
	if errors.Is(err, ErrNotRunning) {
		return 0, err
	}
	return n, err
}
