//go:build unix

package hubedge

import (
	"bytes"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func serveDialSlot(t *testing.T, dir, name string, handle func(net.Conn)) (*proc, *atomic.Int32) {
	t.Helper()
	path := filepath.Join(dir, name+".sock")
	ln, err := net.Listen("unix", path)
	requireNoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	var accepted atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			go func() {
				defer c.Close()
				handle(c)
			}()
		}
	}()
	return &proc{name: name, sockets: map[string]string{"443": path}}, &accepted
}

func heldEdge(t *testing.T) *edge {
	return &edge{ctx: t.Context(), o: Options{HoldMax: 5 * time.Second}, gate: make(chan struct{}), held: true}
}

func TestDialActiveHeldDuringSwitchDialsNewActiveSlotDirectly(t *testing.T) {
	for _, phase := range []string{"direct_switch", "nil_then_activate"} {
		t.Run(phase, func(t *testing.T) { checkHeldDial(t, phase) })
	}
}

func TestSetActiveNilHoldsAtomically(t *testing.T) { checkHeldDial(t, "clear_active") }

func checkHeldDial(t *testing.T, phase string) {
	t.Helper()
	dir := socketDir(t)
	e := heldEdge(t)
	waiting := make(chan struct{})
	e.onGateWait = sync.OnceFunc(func() { close(waiting) })
	headers := make(chan []byte, 32)
	old, oldAccepted := serveDialSlot(t, dir, "old", func(net.Conn) {})
	next, newAccepted := serveDialSlot(t, dir, "new", func(c net.Conn) {
		var buf [64]byte
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, _ := c.Read(buf[:])
		headers <- buf[:n]
	})
	e.setActive(old)
	header := []byte("PROXY-V2-TEST")
	if phase == "clear_active" {
		header = []byte("HDR")
		e.setActive(nil)
		if !e.held || e.active != nil {
			t.Fatalf("after clearing active: held=%v active=%v", e.held, e.active)
		}
		select {
		case <-e.gate:
			t.Fatal("gate remained closed after clearing active")
		default:
		}
	} else {
		e.hold()
	}
	dialed := make(chan *proc, 1)
	go func() {
		p, c := e.dialActive("443", header)
		if c != nil {
			_ = c.Close()
		} else {
			p = nil
		}
		dialed <- p
	}()
	receiveWithin(t, waiting, 3*time.Second, "dial never reached hold gate")
	select {
	case p := <-dialed:
		t.Fatalf("dial returned %v while held", p)
	default:
	}
	if phase == "nil_then_activate" {
		e.setActive(nil)
	}
	e.setActive(next)
	if p := receiveWithin(t, dialed, 3*time.Second, "dial stayed blocked"); p != next {
		t.Fatalf("dial returned %v, want the new slot", p)
	}
	if got := receiveWithin(t, headers, 3*time.Second, "no new slot header"); !bytes.Equal(got, header) {
		t.Fatalf("new slot received %q, want %q", got, header)
	}
	if oldAccepted.Load() != 0 || newAccepted.Load() != 1 {
		t.Fatalf("accepted %d old, %d new connections", oldAccepted.Load(), newAccepted.Load())
	}
}

func TestDialActiveConcurrentSlotSwitchesRace(t *testing.T) {
	dir := socketDir(t)
	drain := func(c net.Conn) { _, _ = io.Copy(io.Discard, c) }
	slotA, _ := serveDialSlot(t, dir, "a", drain)
	slotB, _ := serveDialSlot(t, dir, "b", drain)
	e := heldEdge(t)
	e.setActive(slotA)
	var wg sync.WaitGroup
	stopSwitch := make(chan struct{})
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stopSwitch:
				e.setActive(slotA)
				return
			default:
			}
			e.hold()
			runtime.Gosched()
			e.setActive(nil)
			runtime.Gosched()
			if i%2 == 0 {
				e.setActive(slotB)
			} else {
				e.setActive(slotA)
			}
			// Yield while unheld so dialers can observe the active slot under GOMAXPROCS=1.
			runtime.Gosched()
		}
	})

	var dialWG sync.WaitGroup
	for range 4 {
		dialWG.Go(func() {
			for range 12 {
				p, c := e.dialActive("443", []byte("X"))
				if p == nil || c == nil {
					t.Errorf("dialActive failed unexpectedly: p=%v c=%v", p, c != nil)
					return
				}
				_ = c.Close()
			}
		})
	}
	dialWG.Wait()
	close(stopSwitch)
	wg.Wait()
}
