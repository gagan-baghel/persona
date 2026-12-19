package todopush

import (
	"testing"
	"time"
)

func TestImmediateScheduleTakesOverDelayedGeneration(t *testing.T) {
	var callbacks []func()
	s := &Scheduler{}
	s.SetAfter(func(_ time.Duration, run func()) { callbacks = append(callbacks, run) })
	sent := 0
	send := func() { sent++ }
	s.Schedule(100*time.Millisecond, false, send)
	s.Schedule(0, true, send)
	if len(callbacks) != 2 {
		t.Fatalf("%d callbacks armed, want delayed and immediate", len(callbacks))
	}
	callbacks[1]()
	if sent != 1 || s.Sending() != 0 {
		t.Fatalf("after immediate: sent %d, sending %d", sent, s.Sending())
	}
	callbacks[0]()
	if sent != 1 || s.Sending() != 0 {
		t.Fatalf("stale delayed callback sent again: sent %d, sending %d", sent, s.Sending())
	}
}

func TestZeroDelayWithoutTimerRunsBeforeReturn(t *testing.T) {
	s := &Scheduler{}
	sent := 0
	s.Schedule(0, true, func() { sent++ })
	if sent != 1 || s.Sending() != 0 {
		t.Fatalf("sent %d, sending %d", sent, s.Sending())
	}
}
