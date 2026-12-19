package db

import (
	"strings"
	"testing"
)

func TestMigrationStepCatalog(t *testing.T) {
	hub := HubMigrationTrack()
	manager := ManagerMigrationTrack()
	for _, track := range []MigrationTrack{hub, manager} {
		if err := ValidateMigrationSteps(track, MigrationSteps(track)); err != nil {
			t.Fatalf("%s: %v", track, err)
		}
	}
	// New steps may extend either track. The published Hub prefix is immutable.
	steps := MigrationSteps(hub)
	if len(steps) == 0 || steps[0].FromGeneration != 1 {
		t.Fatal("missing first Hub generation")
	}
	steps[0].ID = "changed"
	steps[0].Assert = nil
	again := MigrationSteps(hub)[0]
	if again.ID != "retire-web-bundle-reviews" || again.CutoffVersion != 20261213201708 || again.Assert == nil {
		t.Fatalf("unexpected Hub step after mutating a copy: %+v", again)
	}
}

func TestMigrationStepCatalogInvariants(t *testing.T) {
	hub := HubMigrationTrack()
	first := RetireWebBundleReviews()
	first.CutoffVersion = 20261213181023
	second := RetireWebBundleReviews()
	second.ID = "next"
	second.FromGeneration++
	for _, cutoff := range []int64{first.CutoffVersion, second.CutoffVersion} {
		next := second
		next.CutoffVersion = cutoff
		if err := validateMigrationSteps(hub, []ControlledMigration{first, next}); err != nil {
			t.Fatalf("valid cutoff %d: %v", cutoff, err)
		}
	}
	if err := validateMigrationSteps(MigrationTrack{"unknown"}, nil); err == nil {
		t.Fatal("accepted unknown track")
	}
	if err := validateMigrationSteps(hub, []ControlledMigration{second}); err == nil {
		t.Fatal("accepted missing first step")
	}
	for _, tc := range []struct {
		name   string
		change func(*ControlledMigration)
		want   string
	}{
		{"wrong track", func(m *ControlledMigration) { m.Track = ManagerMigrationTrack() }, "track"},
		{"empty ID", func(m *ControlledMigration) { m.ID = "" }, "ID"},
		{"duplicate ID", func(m *ControlledMigration) { m.ID = first.ID }, "duplicate"},
		{"below baseline", func(m *ControlledMigration) { m.FromGeneration = 0 }, "predecessor"},
		{"duplicate generation", func(m *ControlledMigration) { m.FromGeneration-- }, "generation"},
		{"gap", func(m *ControlledMigration) { m.FromGeneration++ }, "generation"},
		{"empty cutoff", func(m *ControlledMigration) { m.CutoffVersion = 0 }, "cutoff"},
		{"decreasing cutoff", func(m *ControlledMigration) { m.CutoffVersion = 20261204124637 }, "decreased"},
		{"controlled SQL", func(m *ControlledMigration) { m.CutoffVersion = 20261213201709 }, "ordinary"},
		{"missing transform", func(m *ControlledMigration) { m.Transform = nil }, "transform"},
		{"missing assertion", func(m *ControlledMigration) { m.Assert = nil }, "assertion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := second
			tc.change(&next)
			err := validateMigrationSteps(hub, []ControlledMigration{first, next})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
	manager := first
	manager.Track = ManagerMigrationTrack()
	if err := validateMigrationSteps(manager.Track, []ControlledMigration{manager}); err == nil {
		t.Fatal("accepted a Hub-only cutoff on the Manager track")
	}
}
