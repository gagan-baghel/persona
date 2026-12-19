package host

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func waitGate(addr string) {
	if addr == "" {
		return
	}
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return
	}
	defer c.Close()
	var b [1]byte
	_, _ = c.Read(b[:])
}

func TestRPCPipeDrainsFinalReplyAndEventsOnChildExit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen gate: %v", err)
	}
	defer ln.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)

	waited := make(chan struct{})
	var waitOnce sync.Once
	var gateOnce sync.Once
	var mu sync.Mutex
	var events []string
	lastEvent := make(chan struct{})
	var lastOnce sync.Once

	s := spec(t, "rpc_final_burst")
	s.Startup = true
	s.Env = append(s.Env, "HOST_TEST_GATE_ADDR="+ln.Addr().String())
	s.Prepare = func(command string, args []string) (string, []string, []string, []*os.File, func(), error) {
		return command, args, nil, nil, func() {
			waitOnce.Do(func() { close(waited) })
		}, nil
	}
	s.OnEvent = func(event string, _ json.RawMessage) {
		if event == "demo.slow_first" {
			gateOnce.Do(func() {
				if tl, ok := ln.(*net.TCPListener); ok {
					_ = tl.SetDeadline(time.Now().Add(5 * time.Second))
				}
				if c, err := ln.Accept(); err == nil {
					_, _ = c.Write([]byte{'g'})
					_ = c.Close()
				}
				_ = ln.Close()
				// Hold peer.Serve until cmd.Wait() has finished reaping the exited child.
				select {
				case <-waited:
				case <-ctx.Done():
				}
			})
		}
		mu.Lock()
		events = append(events, event)
		mu.Unlock()
		if event == "demo.last_event" {
			lastOnce.Do(func() { close(lastEvent) })
		}
	}

	p := Start(context.Background(), s)
	defer p.Stop()
	defer cancel()

	if err := p.Wait(ctx); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	var reply string
	if err := p.Call(ctx, "demo.burstAndExit", struct{}{}, &reply); err != nil {
		t.Fatalf("Call demo.burstAndExit failed (final reply dropped on child exit): %v", err)
	}
	if reply != "final-ok" {
		t.Fatalf("Call demo.burstAndExit reply = %q, want %q", reply, "final-ok")
	}

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-lastEvent:
	case <-timer.C:
		mu.Lock()
		got := append([]string(nil), events...)
		mu.Unlock()
		t.Fatalf("final event demo.last_event was dropped on child exit; saw events=%v", got)
	}
}

func TestRPCInitializePreservesWrongProtocolReplyOnImmediateExit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen gate: %v", err)
	}
	defer ln.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)

	waited := make(chan struct{})
	var waitOnce sync.Once
	var gateOnce sync.Once

	s := spec(t, "badproto_exit")
	s.Startup = true
	s.Env = append(s.Env, "HOST_TEST_GATE_ADDR="+ln.Addr().String())
	s.Prepare = func(command string, args []string) (string, []string, []string, []*os.File, func(), error) {
		return command, args, nil, nil, func() {
			waitOnce.Do(func() { close(waited) })
		}, nil
	}
	s.OnEvent = func(event string, _ json.RawMessage) {
		if event == "demo.init_notice" {
			gateOnce.Do(func() {
				if tl, ok := ln.(*net.TCPListener); ok {
					_ = tl.SetDeadline(time.Now().Add(5 * time.Second))
				}
				if c, err := ln.Accept(); err == nil {
					_, _ = c.Write([]byte{'g'})
					_ = c.Close()
				}
				_ = ln.Close()
				// Hold peer.Serve until cmd.Wait() has finished reaping the exited child.
				select {
				case <-waited:
				case <-ctx.Done():
				}
			})
		}
	}

	p := Start(context.Background(), s)
	defer p.Stop()
	defer cancel()

	waitState(t, p, StateError)
	_, why := p.Status()
	if !strings.Contains(why, "need newer host protocol") {
		t.Fatalf("Status error = %q, want wrong_protocol refusal containing %q", why, "need newer host protocol")
	}
}
