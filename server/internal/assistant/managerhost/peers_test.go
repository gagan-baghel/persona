package managerhost

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/extmgr"
)

func waitFor(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not make progress")
	}
}

func TestDrainBeforePeerShutdown(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	devicesUp, hostUp := make(chan struct{}), make(chan struct{})
	drained := make(chan struct{})
	joined := make(chan struct{}, 2)
	peer := func(up chan struct{}) func(context.Context) error {
		return func(lifetime context.Context) error {
			defer func() { joined <- struct{}{} }()
			close(up)
			<-lifetime.Done()
			select {
			case <-drained:
			default:
				t.Error("peer stopped before Assistant drained")
			}
			return lifetime.Err()
		}
	}
	refused := errors.New("connection refused")
	peers := Peers{runDevices: peer(devicesUp), report: func(err error) { t.Errorf("unexpected failure: %v", err) }}
	peers.host.Store(&generation{run: peer(hostUp)})
	err := peers.Run(ctx, stop, func(context.Context) error {
		waitFor(t, devicesUp)
		waitFor(t, hostUp)
		stop()
		close(drained)
		return refused
	})
	if !errors.Is(err, refused) {
		t.Fatalf("Assistant result = %v", err)
	}
	if len(joined) != 2 {
		t.Fatal("manager returned before both peers stopped")
	}
}

func TestExtensionFailureDoesNotCancelAssistantOrDevices(t *testing.T) {
	for name, run := range map[string]func(context.Context) error{
		"panic": func(context.Context) error { panic("failed to start") },
		"error": func(context.Context) error { return errors.New("failed to start") },
		"exit":  func(context.Context) error { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			failed, answered := make(chan struct{}), make(chan struct{})
			peers := Peers{report: func(error) { close(failed) }}
			peers.host.Store(&generation{run: run})
			peers.runDevices = func(lifetime context.Context) error {
				select {
				case <-failed:
				case <-lifetime.Done():
					return lifetime.Err()
				}
				if lifetime.Err() == nil {
					close(answered)
				}
				<-lifetime.Done()
				return lifetime.Err()
			}
			err := peers.Run(ctx, stop, func(assistant context.Context) error {
				waitFor(t, failed)
				waitFor(t, answered)
				return assistant.Err()
			})
			if err != nil || ctx.Err() == nil {
				t.Fatalf("Assistant result = %v, remaining lifetime = %v", err, ctx.Err())
			}
		})
	}
}

func TestHostConstructionFailureLeavesPeersUsable(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var failure error
	peers := Peers{report: func(err error) { failure = err }}
	if host := peers.NewExtensions(extmgr.Options{}, nil, nil); host != nil || failure == nil || peers.Serving() != 0 || peers.BusySessions() != 0 {
		t.Fatal("failed construction published a host or went unreported")
	}
	up := make(chan struct{})
	peers.runDevices = func(lifetime context.Context) error {
		close(up)
		<-lifetime.Done()
		return lifetime.Err()
	}
	if err := peers.Run(ctx, stop, func(ctx context.Context) error {
		waitFor(t, up)
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLateExitCannotDetachReplacement(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	peers := Peers{runDevices: func(context.Context) error { return nil }, report: func(err error) { t.Errorf("unexpected failure: %v", err) }}
	peers.host.Store(&generation{run: func(lifetime context.Context) error {
		<-lifetime.Done()
		return lifetime.Err()
	}})
	replacement := &nodePeer{started: make(chan struct{})}
	close(replacement.started)
	err := peers.Run(ctx, stop, func(context.Context) error {
		peers.host.Store(&generation{devicePorts: replacement})
		return nil
	})
	if err != nil || peers.ready() == nil || peers.Serving() != 1 || peers.BusySessions() != 2 {
		t.Fatal("old host exit detached its replacement")
	}
}

type nodePeer struct {
	mu           sync.Mutex
	connected    []string
	started      chan struct{}
	panicOnEvent bool
}

func (peer *nodePeer) Available() bool {
	select {
	case <-peer.started:
		return true
	default:
		return false
	}
}

func (peer *nodePeer) Serving() int64      { return 1 }
func (peer *nodePeer) BusySessions() int64 { return 2 }
func (peer *nodePeer) NodeConnected(machine string) {
	peer.mu.Lock()
	peer.connected = append(peer.connected, machine)
	peer.mu.Unlock()
}
func (peer *nodePeer) NodeEvent(string, string, json.RawMessage) bool {
	if peer.panicOnEvent {
		panic("bad event")
	}
	return true
}
func (peer *nodePeer) Own(context.Context, string) map[string]json.RawMessage { return nil }
func (peer *nodePeer) DirectUsageSources() []devices.DirectUsageSource        { return nil }
func (peer *nodePeer) DirectUsageQuery(context.Context, devices.DirectUsageSource) (json.RawMessage, error) {
	return nil, nil
}
func (peer *nodePeer) UsageQuery(context.Context, string, string) (json.RawMessage, error) {
	return json.RawMessage(`{"ok":true}`), nil
}

func TestDevicePortsAcrossHostGenerations(t *testing.T) {
	peers := Peers{report: func(err error) { t.Errorf("unexpected failure: %v", err) }}
	connected := make(chan struct{}, 1)
	opts := peers.devices(devices.Options{OnConnected: func(string) { connected <- struct{}{} }})
	checkOffline := func() {
		t.Helper()
		if _, err := opts.UsageExtension(t.Context(), "example", "launcher"); err == nil || opts.OnEvent("node", "event", nil) {
			t.Fatal("unavailable host accepted work")
		}
	}
	checkOffline()
	var readers sync.WaitGroup
	stop := make(chan struct{})
	defer readers.Wait()
	defer close(stop)
	for range 4 {
		readers.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					opts.Own(t.Context(), "node")
					opts.DirectUsageSources()
					_, _ = opts.DirectUsageQuery(t.Context(), devices.DirectUsageSource{})
				}
			}
		})
	}
	for range 20 {
		peer := &nodePeer{started: make(chan struct{})}
		peers.host.Store(&generation{devicePorts: peer})
		checkOffline()
		go opts.OnConnected("node")
		waitFor(t, connected)
		close(peer.started)
		if raw, err := opts.UsageExtension(t.Context(), "example", "launcher"); err != nil || string(raw) != `{"ok":true}` {
			t.Fatalf("ready host = %s, %v", raw, err)
		}
		peers.host.Store(nil)
		checkOffline()
	}
}

func TestNodeEventPanicFallsThrough(t *testing.T) {
	peer := &nodePeer{started: make(chan struct{}), panicOnEvent: true}
	close(peer.started)
	var failure error
	peers := Peers{report: func(err error) { failure = err }}
	peers.host.Store(&generation{devicePorts: peer})
	opts := peers.devices(devices.Options{})
	if opts.OnEvent("node", "event", nil) || failure == nil {
		t.Fatal("panic hid the event from the assistant or went unreported")
	}
}

func TestDevicePortsOnResumedNotifiesPeer(t *testing.T) {
	for _, event := range []string{"connect", "resume"} {
		t.Run(event, func(t *testing.T) {
			var peers Peers
			old, current := &nodePeer{}, &nodePeer{}
			peers.host.Store(&generation{devicePorts: old})
			var seen []string
			next := func(machine string) {
				seen = append(seen, machine)
				if machine == "replaced" {
					peers.host.Store(&generation{devicePorts: current})
				}
			}
			opts := peers.devices(devices.Options{OnConnected: next, OnResumed: next})
			forward := opts.OnConnected
			if event == "resume" {
				forward = opts.OnResumed
			}
			// A host replaced during the assistant callback must not receive stale work.
			forward("replaced")
			forward("box")
			forward("box")
			if !slices.Equal(seen, []string{"replaced", "box", "box"}) || len(old.connected) != 0 ||
				!slices.Equal(current.connected, []string{"box", "box"}) {
				t.Fatalf("assistant=%v old=%v current=%v", seen, old.connected, current.connected)
			}
		})
	}
}
