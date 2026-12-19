//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"os/signal"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func notifySignalsGoroutines() int {
	buf := make([]byte, 64<<10)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			return bytes.Count(buf[:n], []byte("notifySignals.func"))
		}
		buf = make([]byte, len(buf)*2)
	}
}

func waitNotifySignalsCount(want int, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for {
		if notifySignalsGoroutines() == want {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		runtime.Gosched()
	}
}

func sendAndWait(t *testing.T, sig syscall.Signal, ch <-chan os.Signal) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		t.Fatalf("kill %v: %v", sig, err)
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case got := <-ch:
		if got != sig {
			t.Fatalf("got signal %v, want %v", got, sig)
		}
	case <-timer.C:
		t.Fatalf("timed out waiting for %v", sig)
	}
}

func waitEvent(t *testing.T, ch <-chan struct{}, name string) {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
		t.Fatalf("timed out waiting for %s", name)
	}
}

func TestNotifySignalsStopsAndExitsOnContextCancel(t *testing.T) {
	// Keep SIGUSR1/SIGUSR2 caught for the duration of the test so self-signals
	// never terminate the test binary after notifySignals calls signal.Stop.
	canary := make(chan os.Signal, 4)
	signal.Notify(canary, syscall.SIGUSR1, syscall.SIGUSR2)
	defer signal.Stop(canary)

	baseline := notifySignalsGoroutines()

	var checks, redials atomic.Int32
	checkCh := make(chan struct{}, 4)
	redialCh := make(chan struct{}, 4)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notifySignals(ctx, "",
		func() {
			checks.Add(1)
			select {
			case checkCh <- struct{}{}:
			default:
			}
		},
		func() {
			redials.Add(1)
			select {
			case redialCh <- struct{}{}:
			default:
			}
		},
	)

	sendAndWait(t, syscall.SIGUSR1, canary)
	waitEvent(t, checkCh, "check")
	sendAndWait(t, syscall.SIGUSR2, canary)
	waitEvent(t, redialCh, "redial")

	cancel()
	if !waitNotifySignalsCount(baseline, 500*time.Millisecond) {
		t.Fatalf("notifySignals goroutine leaked after context cancel: got %d, want %d", notifySignalsGoroutines(), baseline)
	}

	sendAndWait(t, syscall.SIGUSR1, canary)
	sendAndWait(t, syscall.SIGUSR2, canary)
	if got := checks.Load(); got != 1 {
		t.Fatalf("check fired after cancel: count = %d, want 1", got)
	}
	if got := redials.Load(); got != 1 {
		t.Fatalf("redial fired after cancel: count = %d, want 1", got)
	}

	// Already-cancelled context must not register or spawn a signal listener.
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	notifySignals(cancelled, "", func() { checks.Add(1) }, func() { redials.Add(1) })
	if !waitNotifySignalsCount(baseline, 200*time.Millisecond) {
		t.Fatalf("already-cancelled notifySignals spawned goroutine: got %d, want %d", notifySignalsGoroutines(), baseline)
	}
	sendAndWait(t, syscall.SIGUSR1, canary)
	if got := checks.Load(); got != 1 {
		t.Fatalf("already-cancelled notifySignals fired check: count = %d, want 1", got)
	}
}
