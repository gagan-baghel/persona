package engineport

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

func stubDriver(kind string) Driver {
	return NewDriver(kind, func(logf func(string, ...any)) *stubHost {
		if logf != nil {
			logf(kind)
		}
		return &stubHost{kind: kind}
	}, func(ctx context.Context) (bool, string) {
		return ctx.Err() == nil, "1.2.3"
	})
}

type stubHost struct {
	host.Host
	kind string
}

func (stub *stubHost) Kind() string { return stub.kind }

func TestDriverLookup(t *testing.T) {
	registry := moduleswitch.NewPort[Drivers]("node/engineport/test")
	if empty, ok := registry.Get(moduleswitch.Set{}); ok || empty.Open(host.Tern, nil) != nil {
		t.Fatal("a build without drivers returned a host capability")
	}
	registry.Provide("example", NewDrivers(stubDriver(host.Tern), stubDriver(host.Rex)))
	for _, test := range []struct {
		features []string
		enabled  bool
	}{
		{nil, true},
		{[]string{"legacy"}, true},
		{[]string{moduleswitch.Marker}, false},
		{[]string{moduleswitch.Marker, "module.example"}, true},
	} {
		drivers, on := registry.Get(moduleswitch.FromFeatures(test.features, []string{"example"}))
		if on != test.enabled || drivers.Has("unknown") {
			t.Fatalf("features %v: enabled=%t, unknown=%t", test.features, on, drivers.Has("unknown"))
		}
		for _, kind := range []string{host.Tern, host.Rex} {
			if drivers.Has(kind) != test.enabled {
				t.Fatalf("features %v: unexpected registration for %s", test.features, kind)
			}
			want := proto.Engine{ID: kind, Name: proto.EngineNames[kind]}
			if test.enabled {
				want.Available, want.Version = true, "1.2.3"
			}
			if got := drivers.Probe(t.Context(), kind); got != want {
				t.Errorf("probe for %s: %+v, want %+v", kind, got, want)
			}
			var logged string
			opened := drivers.Open(kind, func(format string, args ...any) { logged = format })
			if !test.enabled {
				if opened != nil || logged != "" {
					t.Errorf("disabled factory for %s: host=%v log=%q", kind, opened, logged)
				}
				continue
			}
			if opened.Kind() != kind || logged != kind || opened == drivers.Open(kind, nil) {
				t.Errorf("factory for %s: host=%v log=%q", kind, opened, logged)
			}
		}
	}
}

func TestProbeDoesNotOpenHost(t *testing.T) {
	drivers := NewDrivers(NewDriver(host.Rex, func(func(string, ...any)) *stubHost {
		t.Fatal("probe opened a terminal host")
		return nil
	}, func(ctx context.Context) (bool, string) {
		return ctx.Err() == nil, "preview"
	}))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	want := proto.Engine{ID: host.Rex, Name: "Rex", Version: "preview"}
	if got := drivers.Probe(ctx, host.Rex); got != want {
		t.Errorf("canceled probe: %+v, want %+v", got, want)
	}
	if got := drivers.Probe(t.Context(), host.Tern); got != (proto.Engine{ID: host.Tern, Name: "Tern"}) {
		t.Errorf("missing driver: %+v", got)
	}
}

func TestDriverKindConflicts(t *testing.T) {
	for _, test := range []struct {
		kind   string
		reason string
	}{
		{"", "invalid"},
		{" tern", "invalid"},
		{"unknown", "invalid"},
		{proto.EngineHerdrBoth, "invalid"}, // a set, not a host
		{proto.EnginePaseo, "invalid"},     // no terminal panes
		{host.Tmux, "invalid"},             // panes, but not selectable
		{host.Tern, "duplicate"},
		{host.Rex, "duplicate"},
	} {
		t.Run(test.reason+"_"+test.kind, func(t *testing.T) {
			defer func() {
				want := fmt.Sprintf("engineport: %s driver kind %q", test.reason, test.kind)
				if got := recover(); got != want {
					t.Fatalf("registration panic = %v, want %s", got, want)
				}
			}()
			NewDrivers(stubDriver(host.Tern), stubDriver(host.Rex), stubDriver(test.kind))
		})
	}
}

func TestConcurrentDriverLookup(t *testing.T) {
	registry := moduleswitch.NewPort[Drivers]("node/engineport/concurrent")
	registry.Provide("example", NewDrivers(stubDriver(host.Rex)))
	var group sync.WaitGroup
	for _, disabled := range []string{"example", "another"} {
		group.Go(func() {
			for range 100 {
				drivers, on := registry.Get(moduleswitch.Off(disabled))
				registered := drivers.Has(host.Rex)
				if on != (disabled != "example") || registered != on {
					t.Errorf("disabled %s: on=%t registered=%t", disabled, on, registered)
					return
				}
				if on && drivers.Probe(t.Context(), host.Rex).ID != drivers.Open(host.Rex, nil).Kind() {
					t.Error("probe and host disagree")
				}
			}
		})
	}
	group.Wait()
}
