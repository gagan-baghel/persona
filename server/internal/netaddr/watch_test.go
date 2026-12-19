package netaddr

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

func receiveSignal(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case _, ok := <-ch:
		if !ok {
			t.Fatal("channel closed early")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing refresh")
	}
}

func TestWatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	ch := Watch(ctx)
	receiveSignal(t, ch)
	cancel()
	awaitClose(t, ch, 3*time.Second)
}

func awaitClose(t *testing.T, ch <-chan struct{}, timeout time.Duration) {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
		case <-deadline.C:
			t.Fatal("watch did not close")
		}
	}
}

func TestWatchAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	select {
	case _, ok := <-Watch(ctx):
		requiref(t, !ok, "cancelled watch emitted signal")
	case <-time.After(time.Second):
		t.Fatal("cancelled watch not closed")
	}
}

func TestWatchCoalescesAndDoesNotBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		out, events := make(chan struct{}, 1), make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			runWatch(ctx, out, events, nil, func() ([]Addr, error) { return nil, nil }, 20*time.Millisecond)
		}()
		receiveSignal(t, out)
		for range 20 {
			select {
			case events <- struct{}{}:
			case <-time.After(time.Second):
				t.Fatal("blocked event producer")
			}
		}
		receiveSignal(t, out)
		select {
		case <-out:
			t.Fatal("burst was not coalesced")
		case <-time.After(50 * time.Millisecond):
		}
		events <- struct{}{}
		<-time.After(30 * time.Millisecond) // leave one signal unread
		events <- struct{}{}
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("unread output blocked shutdown")
		}
	})
}

func TestWatchPollingAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ticks, events, out := make(chan time.Time), make(chan struct{}), make(chan struct{}, 1)
		snapshot := []Addr{stableAddr(1)}
		calls := 0
		var listErr error
		done := make(chan struct{})
		go func() {
			defer close(done)
			runWatch(ctx, out, events, ticks, func() ([]Addr, error) { calls++; return slices.Clone(snapshot), listErr }, time.Millisecond)
		}()
		receiveSignal(t, out)
		synctest.Wait()
		requiref(t, calls == 1, "baseline snapshots %d, want 1", calls)
		poll := func() {
			t.Helper()
			before := calls
			select {
			case ticks <- time.Time{}:
			case <-time.After(time.Second):
				t.Fatal("poll blocked")
			}
			synctest.Wait()
			if calls != before+1 {
				t.Fatalf("snapshots after poll %d, want %d", calls, before+1)
			}
		}
		poll()
		select {
		case <-out:
			t.Fatal("unchanged snapshot signalled")
		case <-time.After(20 * time.Millisecond):
		}
		close(events) // polling must survive a closed subscription
		for _, change := range []func(){
			func() { snapshot[0].Flags = FlagDeprecated },
			func() { listErr = errors.New("temporary read failure") },
			func() { listErr = nil; snapshot = nil },
		} {
			synctest.Wait()
			change()
			poll()
			receiveSignal(t, out)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("poller did not stop")
		}
	})
}

func TestSnapshotComparison(t *testing.T) {
	a, b := stableAddr(1), stableAddr(2)
	original := []Addr{a, b}
	newer := []Addr{b, a}
	newer[0].PreferredLifetime--
	newer[0].ValidLifetime--
	requiref(t, reflect.DeepEqual(comparableSnapshot(original), comparableSnapshot(newer)), "ordering/countdown produced false change")
	requiref(t, original[0] == a && original[1] == b, "mutated input")
	changes := []func(*Addr){
		func(a *Addr) { a.PreferredLifetime = 0 },
		func(a *Addr) { a.ValidLifetime = 0 },
		func(a *Addr) { a.PreferredLifetime = InfiniteLifetime },
		func(a *Addr) { a.Flags = FlagDeprecated },
		func(a *Addr) { a.InterfaceFlags &^= net.FlagUp },
		func(a *Addr) { a.Virtual = true },
		func(a *Addr) { a.PrefixLen = 128 },
	}
	for _, change := range changes {
		changed := a
		change(&changed)
		requiref(t, !reflect.DeepEqual(comparableSnapshot([]Addr{a}), comparableSnapshot([]Addr{changed})), "lost meaningful change")
	}
}

func TestAddressChangeMessages(t *testing.T) {
	tests := []struct {
		name, hex string
		want      bool
	}{
		{"new v6", ipv6Wire, true},
		{"new v4", ipv4Wire, true},
		{"delete", `10000000 1500 0000 00000000 00000000`, true},
		{"link down", `10000000 1000 0000 00000000 00000000`, true},
		{"overrun", `10000000 0400 0000 00000000 00000000`, true},
		{"error", `14000000 0200 0000 01000000 00000000 ffffffff`, true},
		{"ack", `14000000 0200 0000 01000000 00000000 00000000`, false},
		{"done", doneWire, false},
		{"malformed", "01", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requiref(t, addressChange(wire(t, tt.hex), binary.LittleEndian) == tt.want, "wrong change detection")
		})
	}
}

func TestListLocal(t *testing.T) {
	addrs, err := List()
	requireNoError(t, err)
	for _, a := range addrs {
		if !a.IP.IsValid() || a.Interface == "" || a.InterfaceIndex <= 0 || a.PrefixLen < 0 || a.PrefixLen > a.IP.BitLen() || a.Class != Classify(a.IP) {
			t.Fatal("invalid local snapshot")
		}
		requiref(t, runtime.GOOS == "linux" || (!a.FlagsKnown && !a.LifetimesKnown && !a.ScopeKnown && !Stable(a)), "fallback invented metadata")
		requiref(t, runtime.GOOS != "linux" || (a.FlagsKnown && a.ScopeKnown), "missing Linux metadata")
	}
}
