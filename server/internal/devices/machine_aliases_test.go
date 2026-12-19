package devices

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// aliasTestDevices builds a fleet with one local owner "mini3" and a second cfg entry "other" that the uid
// grouping absorbs into it (the pre-existing same-computer mechanism), plus a configured legacy alias.
func aliasTestDevices(t *testing.T, aliases map[string]string) *Devices {
	t.Helper()
	d := New(Options{Hub: &fakeHost{}, MachineAliases: aliases})
	mini3 := newMachine(d, MachineConfig{ID: "mini3", Kind: "local"})
	other := newMachine(d, MachineConfig{ID: "other", Kind: "ssh"})
	d.addEntry(mini3)
	d.addEntry(other)
	d.fleet.init()
	d.fleet.uids["cfg:mini3"] = "same-box"
	d.fleet.uids["cfg:other"] = "same-box"
	d.fleetRegroup()
	return d
}

func TestMachineByIDConfiguredAlias(t *testing.T) {
	d := aliasTestDevices(t, map[string]string{"MacMiniWork1": "mini3"})

	mini3 := d.machineByID("mini3")
	if mini3 == nil {
		t.Fatal("mini3 entry missing")
	}
	// The migrated legacy identity resolves through the configured alias to the physical machine.
	if got := d.machineByID("MacMiniWork1"); got != mini3 {
		t.Fatalf("machineByID(MacMiniWork1) = %v, want mini3 %v", got, mini3)
	}
	if got := d.Canonical("MacMiniWork1"); got != "mini3" {
		t.Fatalf("Canonical(MacMiniWork1) = %q, want %q", got, "mini3")
	}
	// The normal id and the uid-absorbed entry keep resolving as before.
	if got := d.machineByID("mini3"); got != mini3 {
		t.Fatalf("machineByID(mini3) = %v, want the same Machine", got)
	}
	if got := d.machineByID("other"); got != mini3 {
		t.Fatalf("machineByID(other) = %v, want absorbed owner mini3", got)
	}
	// An unknown id with no alias stays unresolvable (the production no_device path).
	if got := d.machineByID("ghost"); got != nil {
		t.Fatalf("machineByID(ghost) = %v, want nil", got)
	}
}

func TestAliasMachineIDChainsAndCycles(t *testing.T) {
	d := New(Options{MachineAliases: map[string]string{
		"a": "b", "b": "c",
		"cycle1": "cycle2", "cycle2": "cycle1",
	}})
	cases := map[string]string{
		"a":      "c", // chain followed to the end
		"b":      "c",
		"c":      "c", // target without an alias is itself
		"nope":   "nope",
		"cycle1": "cycle1", // cycle stops instead of looping
		"cycle2": "cycle2",
	}
	for in, want := range cases {
		if got := d.aliasMachineID(in); got != want {
			t.Errorf("aliasMachineID(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestCallNodeAliasResolvesLegacyID pins the production failure: without the alias the legacy id fails at
// resolution with CodeNoDevice (the 503 node_unreachable the Windows UI saw); with the alias the call passes
// resolution and only fails later because this unit harness has no node connection.
func TestCallNodeAliasResolvesLegacyID(t *testing.T) {
	call := func(d *Devices, id string) error {
		_, err := d.callNode(context.Background(), devicewire.NodeCall{
			MachineID: id, Method: "fs.stat", Params: []byte(`{}`),
		})
		return err
	}

	plain := New(Options{Hub: &fakeHost{}})
	err := call(plain, "MacMiniWork1")
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != devicewire.CodeNoDevice {
		t.Fatalf("unaliased call error = %v, want rpc.Code %q", err, devicewire.CodeNoDevice)
	}

	d := aliasTestDevices(t, map[string]string{"MacMiniWork1": "mini3"})
	err = call(d, "MacMiniWork1")
	if err == nil {
		t.Fatal("aliased call without a node connection unexpectedly succeeded")
	}
	if errors.As(err, &re) && re.Code == devicewire.CodeNoDevice {
		t.Fatalf("aliased call still failed at machine resolution: %v", err)
	}
}

func TestPhysicalAliasesIncludesConfiguredMachineAliases(t *testing.T) {
	d := aliasTestDevices(t, map[string]string{
		"MacMiniWork1": "mini3",
		"legacy-hop":   "MacMiniWork1",
		"dangling":     "missing-box",
	})
	want := []string{"MacMiniWork1", "legacy-hop", "mini3", "other"}
	for _, query := range []string{"mini3", "MacMiniWork1", "legacy-hop", "other"} {
		got := d.PhysicalAliases(query)
		if len(got) != len(want) {
			t.Fatalf("PhysicalAliases(%q) = %v, want %v", query, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("PhysicalAliases(%q) = %v, want %v", query, got, want)
			}
		}
	}
	if got := d.PhysicalAliases("dangling"); len(got) != 1 || got[0] != "dangling" {
		t.Fatalf("PhysicalAliases(dangling) = %v, want [dangling]", got)
	}
}
