package onboardpreset

import (
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var builtIn = assistantwire.OnboardPresetCatalog{Presets: []assistantwire.OnboardPreset{
	{
		ID: assistantwire.OnboardPresetIDDaily,
		Settings: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetKeyWorkspacePreference, Value: assistantwire.OnboardPresetText("prefer-existing")},
			{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("outcomes")},
			{Key: assistantwire.OnboardPresetKeyAutopullIdle, Value: assistantwire.OnboardPresetBoolean(false)},
		},
	},
	{
		ID: assistantwire.OnboardPresetIDDevelopment,
		Settings: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetKeyWorkspacePreference, Value: assistantwire.OnboardPresetText("prefer-new")},
			{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("outcomes")},
			{Key: assistantwire.OnboardPresetKeyAutopullIdle, Value: assistantwire.OnboardPresetBoolean(false)},
		},
	},
	{
		ID: assistantwire.OnboardPresetIDMultiMachine,
		Settings: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetKeyWorkspacePreference, Value: assistantwire.OnboardPresetText("prefer-new")},
			{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("all")},
			{Key: assistantwire.OnboardPresetKeyAutopullIdle, Value: assistantwire.OnboardPresetBoolean(false)},
		},
	},
	{
		ID: assistantwire.OnboardPresetIDReadOnly,
		Settings: []assistantwire.OnboardPresetSetting{
			{Key: assistantwire.OnboardPresetKeyReadOnlyMode, Value: assistantwire.OnboardPresetText("sandbox")},
			{Key: assistantwire.OnboardPresetKeyWorkspacePreference, Value: assistantwire.OnboardPresetText("prefer-existing")},
			{Key: assistantwire.OnboardPresetKeySupervisionMode, Value: assistantwire.OnboardPresetText("off")},
			{Key: assistantwire.OnboardPresetKeyAutopullIdle, Value: assistantwire.OnboardPresetBoolean(false)},
		},
	},
}}

// Catalog returns an independent copy of the four built-in scenarios.
func Catalog() assistantwire.OnboardPresetCatalog {
	out := assistantwire.OnboardPresetCatalog{Presets: make([]assistantwire.OnboardPreset, 0, len(builtIn.Presets))}
	for _, preset := range builtIn.Presets {
		out.Presets = append(out.Presets, clonePreset(preset))
	}
	return out
}

func presetByID(id assistantwire.OnboardPresetID) (assistantwire.OnboardPreset, bool) {
	for _, preset := range builtIn.Presets {
		if preset.ID == id {
			return clonePreset(preset), true
		}
	}
	return assistantwire.OnboardPreset{}, false
}

func clonePreset(preset assistantwire.OnboardPreset) assistantwire.OnboardPreset {
	preset.Settings = slices.Clone(preset.Settings)
	return preset
}
