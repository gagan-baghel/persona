package agentexec_test

import (
	"reflect"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
)

func testRegistry(t *testing.T) *agentexec.Registry {
	t.Helper()
	r := &agentexec.Registry{}
	mustRegister := func(family, protocol string, aliases ...string) {
		t.Helper()
		d := agentexec.DriverDescriptor{
			Version:      agentexec.DescriptorVersion,
			Identity:     agentexec.Identity{Family: agentexec.Family(family), Protocol: agentexec.Protocol(protocol)},
			Presentation: agentexec.Presentation{DisplayName: family, Aliases: aliases},
		}
		if err := r.Descriptors.Register(agentexec.AdapterKey{
			Family:   agentexec.Family(family),
			Protocol: agentexec.Protocol(protocol),
		}, d); err != nil {
			t.Fatalf("register %s/%s: %v", family, protocol, err)
		}
	}
	mustRegister("traex", "cli", "traecli", "trae-cli", "trae_cli")
	mustRegister("claude", "cli", "claude-code", "claudecode")
	return r
}

func TestDescriptorByFamilyResolvesCanonicalAndAliases(t *testing.T) {
	r := testRegistry(t)
	cases := []struct {
		input  string
		family string
	}{
		{"traex", "traex"},
		{"traecli", "traex"},
		{"trae-cli", "traex"},
		{"trae_cli", "traex"},
		{"TraeCLI", "traex"},
		{"  trae-cli  ", "traex"},
		{"claude", "claude"},
		{"claude-code", "claude"},
		{"ClaudeCode", "claude"},
	}
	for _, tc := range cases {
		d, ok := r.DescriptorByFamily(tc.input)
		if !ok {
			t.Errorf("DescriptorByFamily(%q) = missing, want %s", tc.input, tc.family)
			continue
		}
		if string(d.Identity.Family) != tc.family {
			t.Errorf("DescriptorByFamily(%q) family = %q, want %q", tc.input, d.Identity.Family, tc.family)
		}
	}
}

func TestDescriptorByFamilyUnknownDegrades(t *testing.T) {
	r := testRegistry(t)
	for _, unknown := range []string{"", "   ", "future-driver", "unknown-agent", "trae"} {
		d, ok := r.DescriptorByFamily(unknown)
		if ok {
			t.Errorf("DescriptorByFamily(%q) = %+v, want miss", unknown, d)
		}
		if !reflect.DeepEqual(d, agentexec.DriverDescriptor{}) {
			t.Errorf("DescriptorByFamily(%q) returned a non-zero descriptor on miss: %+v", unknown, d)
		}
	}

	// A nil table/registry is a safe miss, not a panic.
	var nilTable *agentexec.Table[agentexec.DriverDescriptor]
	if _, ok := agentexec.DescriptorByFamily(nilTable, "traex"); ok {
		t.Fatal("nil table resolved a descriptor")
	}
	var nilRegistry *agentexec.Registry
	if _, ok := nilRegistry.DescriptorByFamily("traex"); ok {
		t.Fatal("nil registry resolved a descriptor")
	}
}

func TestDescriptorByFamilyDoesNotRewriteIdentity(t *testing.T) {
	r := testRegistry(t)
	// Alias resolution returns the canonical descriptor; callers keep the
	// historical session/agent string themselves.
	d, ok := r.DescriptorByFamily("trae-cli")
	if !ok {
		t.Fatal("alias not resolved")
	}
	if got := string(d.Identity.Family); got != "traex" {
		t.Fatalf("canonical family = %q, want traex", got)
	}
}

func TestRegistryDescriptorsConcurrentReads(t *testing.T) {
	r := testRegistry(t) // fully registered before readers start (assembly invariant)

	const goroutines = 32
	const iterations = 200
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for range goroutines {
		go func() {
			defer wg.Done()
			for i := range iterations {
				// Family/alias lookup through the registry method.
				query := []string{"traex", "trae-cli", "trae_cli", "traecli", "claude", "claude-code", "missing"}[i%7]
				if d, ok := r.DescriptorByFamily(query); ok {
					_ = d.Presentation.DisplayName
					_ = d.Vocabulary.EffortLevels
				}
				// Direct table reads and key enumeration.
				key := agentexec.AdapterKey{Family: agentexec.Family("traex"), Protocol: agentexec.Protocol("cli")}
				if d, ok := r.Descriptors.Lookup(key); ok {
					_ = d.Version
				}
				for _, k := range r.Descriptors.Keys() {
					if _, ok := r.Descriptors.Lookup(k); !ok {
						t.Errorf("key %+v vanished", k)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

func TestDescriptorVersionIsOne(t *testing.T) {
	if agentexec.DescriptorVersion != 1 {
		t.Fatalf("DescriptorVersion = %d, want 1", agentexec.DescriptorVersion)
	}
}
