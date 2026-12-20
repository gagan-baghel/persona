package assistantwire

import (
	"errors"
	"strings"
	"testing"
)

func TestFindMachineByIDNameAndSSHAlias(t *testing.T) {
	devices := []Device{
		{ID: "dev-alpha", Name: "alpha-box", SSHHost: "alpha-alias"},
		{ID: "dev-beta", Name: "beta-box"},
	}
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"dev-alpha", "dev-alpha"},
		{" alpha-box ", "dev-alpha"},
		{"ALPHA-BOX", "dev-alpha"},
		{"alpha-alias", "dev-alpha"},
		{"Beta-Box", "dev-beta"},
	} {
		got, ok := FindMachine(devices, tc.query)
		if !ok || got.ID != tc.want {
			t.Errorf("FindMachine(%q) = %q, %v; want %q", tc.query, got.ID, ok, tc.want)
		}
	}
	for _, query := range []string{"", "  ", "gamma-box", "dev-gamma"} {
		if got, ok := FindMachine(devices, query); ok {
			t.Errorf("FindMachine(%q) unexpectedly matched %q", query, got.ID)
		}
	}
}

func TestResolveMachineRefusesAmbiguousName(t *testing.T) {
	devices := []Device{
		{ID: "dev-alpha", Name: "shared-box"},
		{ID: "dev-beta", Name: "SHARED-BOX"},
	}
	_, matches, err := ResolveMachine(devices, "shared-box")
	if !errors.Is(err, ErrAmbiguousMachine) || len(matches) != 2 {
		t.Fatalf("duplicate display name: err=%v matches=%v", err, matches)
	}
	if _, ok := FindMachine(devices, "shared-box"); ok {
		t.Fatal("FindMachine silently chose one of two same-named machines")
	}
}

func TestResolveMachineNameWinsOverAnotherMachinesAlias(t *testing.T) {
	devices := []Device{
		{ID: "dev-beta", Name: "beta-box", SSHHost: "alpha-box"},
		{ID: "dev-alpha", Name: "alpha-box", SSHHost: "shared-alias"},
	}
	got, _, err := ResolveMachine(devices, "alpha-box")
	if err != nil || got.ID != "dev-alpha" {
		t.Fatalf("display name did not take precedence: %q, %v", got.ID, err)
	}
}

func TestResolveMachineRefusesAmbiguousAlias(t *testing.T) {
	devices := []Device{
		{ID: "dev-alpha", Name: "alpha-box", SSHHost: "shared-alias"},
		{ID: "dev-beta", Name: "beta-box", SSHHost: "SHARED-ALIAS"},
	}
	_, matches, err := ResolveMachine(devices, "shared-alias")
	if !errors.Is(err, ErrAmbiguousMachine) || len(matches) != 2 {
		t.Fatalf("duplicate ssh alias: err=%v matches=%v", err, matches)
	}
}

func TestMachineCandidatesNameAndID(t *testing.T) {
	got := MachineCandidates([]Device{
		{ID: "dev-alpha", Name: "alpha-box"},
		{ID: "dev-beta", Name: "dev-beta"},
		{ID: "dev-gamma"},
		{Name: "ignored-without-id"},
	})
	want := []string{"alpha-box (dev-alpha)", "dev-beta", "dev-gamma"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("MachineCandidates = %v, want %v", got, want)
	}
	if len(MachineCandidates(nil)) != 0 {
		t.Fatal("no devices should have no candidates")
	}
}
