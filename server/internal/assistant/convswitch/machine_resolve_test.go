package convswitch

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestNormalizeMachinesAcceptsNamesAndAliases(t *testing.T) {
	base := platformtest.NewBase(t)
	base.SetDevices(
		assistantwire.Device{ID: "dev-alpha", Name: "alpha-box", SSHHost: "alpha-alias"},
		assistantwire.Device{ID: "dev-beta", Name: "beta-box"},
	)
	c := New(fakeHost{base})
	a := ConversationsSwitchArgs{Machine: "ALPHA-BOX", TargetMachine: "dev-beta"}
	if err := c.normalizeMachines(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Machine != "dev-alpha" || a.TargetMachine != "dev-beta" {
		t.Fatalf("machines not normalized: %+v", a)
	}
}

func TestNormalizeMachinesRefusesAmbiguousName(t *testing.T) {
	base := platformtest.NewBase(t)
	base.SetDevices(
		assistantwire.Device{ID: "dev-alpha", Name: "shared-box"},
		assistantwire.Device{ID: "dev-beta", Name: "shared-box"},
	)
	c := New(fakeHost{base})
	a := ConversationsSwitchArgs{Machine: "shared-box"}
	err := c.normalizeMachines(t.Context(), &a)
	if !errors.Is(err, errConversationSwitchInvalid) {
		t.Fatalf("ambiguous machine error = %v, want invalid request", err)
	}
	for _, want := range []string{"shared-box", "dev-alpha", "dev-beta"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestNormalizeMachinesEmptyInventoryPassesExplicitMachineThrough(t *testing.T) {
	c := New(fakeHost{platformtest.NewBase(t)})
	a := ConversationsSwitchArgs{Machine: "dev-alpha", TargetMachine: "alpha-box"}
	if err := c.normalizeMachines(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Machine != "dev-alpha" || a.TargetMachine != "alpha-box" {
		t.Fatalf("empty inventory changed the request: %+v", a)
	}
}

func TestNormalizeMachinesUnknownNamesAvailableComputers(t *testing.T) {
	base := platformtest.NewBase(t)
	base.SetDevices(assistantwire.Device{ID: "dev-alpha", Name: "alpha-box"})
	c := New(fakeHost{base})
	a := ConversationsSwitchArgs{Machine: "gamma-box"}
	err := c.normalizeMachines(t.Context(), &a)
	if !errors.Is(err, errConversationSwitchInvalid) {
		t.Fatalf("unknown machine error = %v, want invalid request", err)
	}
	for _, want := range []string{"gamma-box", "alpha-box", "dev-alpha"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
