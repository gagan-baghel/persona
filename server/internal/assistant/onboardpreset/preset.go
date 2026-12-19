package onboardpreset

import (
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var (
	// ErrUnavailable means the default-off feature is disabled or cannot be read.
	ErrUnavailable = errors.New("onboard presets are unavailable")
	// ErrInvalid means a scenario, key or value is outside the typed contract.
	ErrInvalid = errors.New("invalid onboard preset")
)

// ValidateSettings rejects unknown keys, duplicate keys and values that do not
// belong to their setting. In particular, no module-switch key is accepted.
func ValidateSettings(settings []assistantwire.OnboardPresetSetting) error {
	seen := make(map[assistantwire.OnboardPresetKey]bool, len(settings))
	for _, setting := range settings {
		if !setting.Key.Valid() {
			return fmt.Errorf("%w: key %q is not whitelisted", ErrInvalid, setting.Key)
		}
		if seen[setting.Key] {
			return fmt.Errorf("%w: key %q is repeated", ErrInvalid, setting.Key)
		}
		seen[setting.Key] = true
		if !validValue(setting.Key, setting.Value) {
			return fmt.Errorf("%w: value for key %q is not allowed", ErrInvalid, setting.Key)
		}
	}
	return nil
}

func validValue(key assistantwire.OnboardPresetKey, value assistantwire.OnboardPresetValue) bool {
	if !value.Valid() {
		return false
	}
	text := func(options ...string) bool {
		if value.Kind != assistantwire.OnboardPresetValueText {
			return false
		}
		for _, option := range options {
			if value.Text == option {
				return true
			}
		}
		return false
	}
	switch key {
	case assistantwire.OnboardPresetKeyReadOnlyMode:
		return text("sandbox", "prompt")
	case assistantwire.OnboardPresetKeyWorkspacePreference:
		return text("prefer-existing", "prefer-new")
	case assistantwire.OnboardPresetKeySupervisionMode:
		return text("all", "outcomes", "off")
	case assistantwire.OnboardPresetKeyAutopullIdle:
		return value.Kind == assistantwire.OnboardPresetValueBoolean
	default:
		return false
	}
}

func resolve(request assistantwire.OnboardPresetRequest) (assistantwire.OnboardPreset, error) {
	if !request.Preset.Valid() {
		return assistantwire.OnboardPreset{}, fmt.Errorf("%w: unknown scenario %q", ErrInvalid, request.Preset)
	}
	preset, _ := presetByID(request.Preset)
	if err := ValidateSettings(preset.Settings); err != nil {
		return assistantwire.OnboardPreset{}, err
	}
	if err := ValidateSettings(request.Changes); err != nil {
		return assistantwire.OnboardPreset{}, err
	}
	for _, change := range request.Changes {
		found := false
		for i := range preset.Settings {
			if preset.Settings[i].Key == change.Key {
				preset.Settings[i].Value = change.Value
				found = true
				break
			}
		}
		if !found {
			return assistantwire.OnboardPreset{}, fmt.Errorf("%w: key %q is not part of scenario %q", ErrInvalid, change.Key, request.Preset)
		}
	}
	return preset, nil
}
