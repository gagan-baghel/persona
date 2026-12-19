package models

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// capacityRig is a manager with two reachable machines and a fleet fake whose capacity snapshot a test controls.
func capacityRig(t *testing.T) (*Component, *fleetDevsT5) {
	t.Helper()
	f := newFakeHub()
	f.devices = []assistantwire.Device{
		{ID: "m1", Name: "m1", Home: "/home/me", Online: true, Reachable: true},
		{ID: "m2", Name: "m2", Home: "/home/me", Online: true, Reachable: true},
	}
	d := newFleetDevsT5()
	d.add("m1", "m1")
	d.add("m2", "m2")
	f.setDevsT5(d)
	return newComponentOn(t, f, nil), d
}

// capacityNote only speaks on fresh data that proves the launcher's provider is saturated.
func TestCapacityNote(t *testing.T) {
	s, d := capacityRig(t)
	ctx := context.Background()
	s.RecordHealth(ctx, "m1", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "401 unauthorized", Source: HealthSourceCheck})

	if got := s.CapacityNote(ctx, "claude"); got != "" {
		t.Fatalf("no pool data yet: %q", got)
	}

	recovery := time.Now().Add(30 * time.Minute)
	d.capacity = saturatedT5("claude", recovery, false)
	got := s.CapacityNote(ctx, "claude")
	if !strings.Contains(got, "no schedulable claude account") || !strings.Contains(got, "recovers in") {
		t.Fatalf("saturated note: %q", got)
	}

	// a pool with room says nothing
	d.capacity.Providers[0].Available = 1
	if got := s.CapacityNote(ctx, "claude"); got != "" {
		t.Fatalf("available pool must stay quiet: %q", got)
	}

	// stale saturation is "unknown", not "full"
	d.capacity = saturatedT5("claude", recovery, true)
	if got := s.CapacityNote(ctx, "claude"); got != "" {
		t.Fatalf("stale data must stay quiet: %q", got)
	}

	// another provider's pool, or an unknown launcher, says nothing
	d.capacity = saturatedT5("codex", recovery, false)
	if got := s.CapacityNote(ctx, "claude"); got != "" {
		t.Fatalf("a different provider's pool: %q", got)
	}
	if got := s.CapacityNote(ctx, ""); got != "" {
		t.Fatalf("unknown provider: %q", got)
	}
}

// The provider comes from the launcher's health record (and later a managed launcher's agent).
func TestLauncherProviderResolution(t *testing.T) {
	s, _ := capacityRig(t)
	ctx := context.Background()
	if got := s.LauncherProvider(ctx, "m1", "claude"); got != "" {
		t.Fatalf("nothing known yet: %q", got)
	}
	s.RecordHealth(ctx, "m1", "claude", HealthResult{Agent: "claude", Ok: true, Source: HealthSourceCheck})
	if got := s.LauncherProvider(ctx, "m1", "claude"); got != "claude" {
		t.Fatalf("health record: %q", got)
	}
}

// A failed launcher is rerouted to the healthy machine, and the detour line carries the saturated-pool fact with
// the nearest recovery time.
func TestHealthDetourNoteOnReroute(t *testing.T) {
	s, d := capacityRig(t)
	ctx := context.Background()
	s.RecordHealth(ctx, "m1", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "401 unauthorized", Source: HealthSourceCheck})
	s.RecordHealth(ctx, "m2", "claude", HealthResult{Agent: "claude", Ok: true, Source: HealthSourceCheck})
	d.capacity = saturatedT5("claude", time.Now().Add(30*time.Minute), false)

	alt, note, moved := s.HealthDetour(ctx, assistantwire.Device{ID: "m1"}, "claude")
	if !moved || alt.ID != "m2" {
		t.Fatalf("want the healthy m2: %s %v", alt.ID, moved)
	}
	if !strings.Contains(note, "runs on m2 instead") || !strings.Contains(note, "no schedulable claude account") {
		t.Fatalf("detour note: %q", note)
	}
}

// With no healthy alternative the start stays put and is warned about both the failed check and the saturated pool.
func TestHealthDetourNoteWhenStaying(t *testing.T) {
	s, d := capacityRig(t)
	ctx := context.Background()
	s.RecordHealth(ctx, "m1", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "401 unauthorized", Source: HealthSourceCheck})
	s.RecordHealth(ctx, "m2", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "401 unauthorized", Source: HealthSourceCheck})
	d.capacity = saturatedT5("claude", time.Now().Add(time.Hour), false)

	alt, note, moved := s.HealthDetour(ctx, assistantwire.Device{ID: "m1"}, "claude")
	if moved || alt.ID != "m1" {
		t.Fatalf("want to stay on m1: %s %v", alt.ID, moved)
	}
	if !strings.Contains(note, "started there anyway") || !strings.Contains(note, "no schedulable claude account") {
		t.Fatalf("stay note: %q", note)
	}

	// No pool data: the original wording, untouched.
	d.capacity = proto.CapacitySnapshot{}
	_, note, _ = s.HealthDetour(ctx, assistantwire.Device{ID: "m1"}, "claude")
	if strings.Contains(note, "pool") {
		t.Fatalf("note without pool data: %q", note)
	}
}

// A healthy launcher is never detoured, pool or no pool.
func TestHealthDetourOffWhenHealthy(t *testing.T) {
	s, d := capacityRig(t)
	ctx := context.Background()
	d.capacity = saturatedT5("claude", time.Now().Add(time.Hour), false)
	m, note, moved := s.HealthDetour(ctx, assistantwire.Device{ID: "m1"}, "claude")
	if moved || m.ID != "m1" || note != "" {
		t.Fatalf("healthy launcher: %q %v", note, moved)
	}
}
