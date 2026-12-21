package onboardpreset_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/onboardpreset"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestCatalogHasFourValidatedScenarios(t *testing.T) {
	catalog := onboardpreset.Catalog()
	want := []assistantwire.OnboardPresetID{
		assistantwire.OnboardPresetIDDaily,
		assistantwire.OnboardPresetIDDevelopment,
		assistantwire.OnboardPresetIDMultiMachine,
		assistantwire.OnboardPresetIDReadOnly,
	}
	if len(catalog.Presets) != len(want) {
		t.Fatalf("Catalog returned %d presets, want %d", len(catalog.Presets), len(want))
	}
	for i, preset := range catalog.Presets {
		if preset.ID != want[i] {
			t.Errorf("preset %d is %q, want %q", i, preset.ID, want[i])
		}
		if len(preset.Settings) == 0 {
			t.Errorf("%q has no settings", preset.ID)
		}
		if err := onboardpreset.ValidateSettings(preset.Settings); err != nil {
			t.Errorf("%q is invalid: %v", preset.ID, err)
		}
		for _, setting := range preset.Settings {
			if setting.Key == "modules" || setting.Key == assistantwire.OnboardPresetsFeatureKey {
				t.Errorf("%q can write protected key %q", preset.ID, setting.Key)
			}
			if setting.Key == assistantwire.OnboardPresetKeyAutopullIdle && setting.Value.Boolean {
				t.Errorf("%q automatically enables an opt-in behavior", preset.ID)
			}
		}
	}
}

func TestCatalogCannotBeMutatedByCaller(t *testing.T) {
	first := onboardpreset.Catalog()
	first.Presets[0].ID = "changed"
	first.Presets[0].Settings[0].Key = "modules"
	second := onboardpreset.Catalog()
	if second.Presets[0].ID != assistantwire.OnboardPresetIDDaily || second.Presets[0].Settings[0].Key == "modules" {
		t.Fatalf("caller mutation escaped into the built-in catalog: %+v", second.Presets[0])
	}
}

func TestWireClosedSets(t *testing.T) {
	for _, id := range []assistantwire.OnboardPresetID{"daily", "development", "multi_machine", "read_only"} {
		if !id.Valid() {
			t.Errorf("scenario %q is not valid", id)
		}
	}
	for _, id := range []assistantwire.OnboardPresetID{"", "unknown", "Daily"} {
		if id.Valid() {
			t.Errorf("scenario %q unexpectedly valid", id)
		}
	}
	keys := []assistantwire.OnboardPresetKey{
		assistantwire.OnboardPresetKeyReadOnlyMode,
		assistantwire.OnboardPresetKeyWorkspacePreference,
		assistantwire.OnboardPresetKeySupervisionMode,
		assistantwire.OnboardPresetKeyAutopullIdle,
	}
	for _, key := range keys {
		if !key.Valid() {
			t.Errorf("whitelisted key %q is not valid", key)
		}
	}
	for _, key := range []assistantwire.OnboardPresetKey{"", "modules", assistantwire.OnboardPresetsFeatureKey, "assistant.owner_notes"} {
		if key.Valid() {
			t.Errorf("protected key %q unexpectedly valid", key)
		}
	}
}
