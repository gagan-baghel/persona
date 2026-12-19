package launcherkey_test

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/launcherkey"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	globalSealed = "sealed-global-sentinel"
	routedSealed = "sealed-routed-sentinel"
	otherSealed  = "sealed-other-sentinel"
)

// Resolve trims the routed destination and selects that computer's sealed key without exposing the sentinel values.
func TestResolveUsesRoutedComputerKey(t *testing.T) {
	loads := 0
	load := func() ([]assistantwire.LauncherMachineKey, error) {
		loads++
		return []assistantwire.LauncherMachineKey{
			{Launcher: "direct", Machine: "other", KeySealed: otherSealed},
			{Launcher: "direct", Machine: "server", KeySealed: routedSealed},
		}, nil
	}
	got, err := launcherkey.Resolve(globalSealed, "direct", " server ", load, nil)
	if err != nil {
		t.Fatal(err)
	}
	if loads != 1 || got.Via() != "server" {
		t.Fatal("routed resolution did not load and trim exactly one destination")
	}
	switch got.Sealed() {
	case routedSealed:
	case globalSealed:
		t.Fatal("routed resolution selected the global key")
	case otherSealed:
		t.Fatal("routed resolution selected another computer's key")
	default:
		t.Fatal("routed resolution selected an unknown key source")
	}
}

func TestResolveEmptyDestinationUsesGlobalWithoutLoading(t *testing.T) {
	load := func() ([]assistantwire.LauncherMachineKey, error) {
		t.Fatal("an unrouted resolution loaded machine keys")
		return nil, nil
	}
	got, err := launcherkey.Resolve(globalSealed, "direct", " ", load, nil)
	if err != nil || got.Via() != "" || got.Sealed() != globalSealed {
		t.Fatal("an explicit empty destination did not preserve the global manager credential")
	}
}

func TestResolveRoutedMachineWithoutOverrideFallsBackToGlobal(t *testing.T) {
	load := func() ([]assistantwire.LauncherMachineKey, error) {
		return []assistantwire.LauncherMachineKey{{Launcher: "direct", Machine: "other", KeySealed: otherSealed}}, nil
	}
	got, err := launcherkey.Resolve(globalSealed, "direct", "server", load, nil)
	if err != nil || got.Via() != "server" || got.Sealed() != globalSealed {
		t.Fatal("a routed machine without an override did not fall back to the global key")
	}
}

func TestResolveDoesNotHideMachineKeyStoreFailure(t *testing.T) {
	want := errors.New("synthetic machine-key store failure")
	_, err := launcherkey.Resolve(globalSealed, "direct", "server", func() ([]assistantwire.LauncherMachineKey, error) {
		return nil, want
	}, nil)
	if !errors.Is(err, want) {
		t.Fatal("routed resolution hid the machine-key store failure")
	}
}

func TestSealedRecognizesSamePhysicalMachine(t *testing.T) {
	got := launcherkey.Sealed(globalSealed, "direct", "server", []assistantwire.LauncherMachineKey{
		{Launcher: "direct", Machine: "alias", KeySealed: routedSealed},
	}, func(a, b string) bool { return a == "alias" && b == "server" })
	if got != routedSealed {
		t.Fatal("physical-machine alias did not select the routed computer's key")
	}
}

// When ViaMachine is set, Candidates uses Sealed so the routed computer's own key overrides both the global key and
// other computers' keys, and falls back to the global key only when the routed computer has no override (#11825).
func TestCandidatesViaMachineUsesSealedPrecedence(t *testing.T) {
	provider := launcherkey.NewProvider("deepseek", globalSealed, "server", launcherkey.ShareAll, nil)
	got := launcherkey.Candidates(provider, []assistantwire.LauncherMachineKey{
		{Launcher: "deepseek", Machine: "other", KeySealed: otherSealed},
		{Launcher: "deepseek", Machine: "server", KeySealed: routedSealed},
	}, nil)
	if len(got) != 1 || got[0].Sealed() != routedSealed || got[0].Machine() != "server" {
		t.Fatal("routed candidate did not prefer the routed computer's override")
	}

	got = launcherkey.Candidates(provider, []assistantwire.LauncherMachineKey{
		{Launcher: "deepseek", Machine: "other", KeySealed: otherSealed},
	}, nil)
	if len(got) != 1 || got[0].Sealed() != globalSealed || got[0].Machine() != "server" {
		t.Fatal("routed candidate without an override did not use the global fallback")
	}

	provider = launcherkey.NewProvider("deepseek", "", "server", launcherkey.ShareAll, nil)
	got = launcherkey.Candidates(provider, []assistantwire.LauncherMachineKey{
		{Launcher: "deepseek", Machine: "other", KeySealed: otherSealed},
	}, nil)
	if len(got) != 0 {
		t.Fatal("a routed machine with no effective key borrowed another computer's key")
	}
}
