package prefscope

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

const (
	// Key is the owner setting that enables scoped preference resolution. The zero configuration leaves it off.
	Key = "assistant.pref_scope"
	// DefaultEnabled makes the absence of assistant.pref_scope explicitly preserve existing device preference behavior.
	DefaultEnabled = false
)

// Enabled resolves the optional owner setting. Nil and false are off; only an explicit true enables the package.
func Enabled(configured *bool) bool { return configured != nil && *configured }

// normalize validates the parts a resolution may read. While disabled, account values and policy are deliberately not
// inspected: enabling the feature is the only thing that makes account state relevant.
func normalize(enabled bool, p assistantwire.PrefScopePreference) (assistantwire.PrefScopePreference, error) {
	if !supportedKey(p.Key) {
		return p, fmt.Errorf("preference key %q does not support scope resolution", p.Key)
	}
	if !supportedValue(p.Key, p.DeviceValue) {
		return p, fmt.Errorf("device value %q is invalid for %q", p.DeviceValue, p.Key)
	}
	if !supportedValue(p.Key, p.DefaultValue) {
		return p, fmt.Errorf("default value %q is invalid for %q", p.DefaultValue, p.Key)
	}
	if !enabled {
		return p, nil
	}
	if p.Policy == "" {
		p.Policy = assistantwire.PrefScopePolicyDeviceOnly
	}
	if !p.Policy.Valid() {
		return p, fmt.Errorf("preference scope policy %q is invalid", p.Policy)
	}
	if !supportedValue(p.Key, p.AccountValue) {
		return p, fmt.Errorf("account value %q is invalid for %q", p.AccountValue, p.Key)
	}
	return p, nil
}

func supportedKey(key devicewire.DevicePrefKey) bool {
	switch key {
	case devicewire.DevicePrefKeyDeviceTheme,
		devicewire.DevicePrefKeyDeviceLanguage,
		devicewire.DevicePrefKeyDeviceTextSize,
		devicewire.DevicePrefKeyDeviceSettingsScrollMode:
		return true
	default:
		return false
	}
}

func supportedValue(key devicewire.DevicePrefKey, value devicewire.DevicePrefValue) bool {
	if value == "" {
		return true
	}
	allowed := func(values ...devicewire.DevicePrefValue) bool {
		for _, candidate := range values {
			if value == candidate {
				return true
			}
		}
		return false
	}
	switch key {
	case devicewire.DevicePrefKeyDeviceTheme:
		return allowed(devicewire.DevicePrefValueSystem, devicewire.DevicePrefValueLight, devicewire.DevicePrefValueDark)
	case devicewire.DevicePrefKeyDeviceLanguage:
		return allowed(devicewire.DevicePrefValueSystem, devicewire.DevicePrefValueEn, devicewire.DevicePrefValueZhHans, devicewire.DevicePrefValueJa)
	case devicewire.DevicePrefKeyDeviceTextSize:
		return allowed(devicewire.DevicePrefValueSmall, devicewire.DevicePrefValueStandard, devicewire.DevicePrefValueLarge)
	case devicewire.DevicePrefKeyDeviceSettingsScrollMode:
		return allowed(devicewire.DevicePrefValueOn, devicewire.DevicePrefValueOff)
	default:
		return false
	}
}

func validateList(preferences []assistantwire.PrefScopePreference) error {
	if len(preferences) > assistantwire.PrefScopeMaxPreferences {
		return fmt.Errorf("at most %d preferences can be resolved together", assistantwire.PrefScopeMaxPreferences)
	}
	seen := make(map[devicewire.DevicePrefKey]struct{}, len(preferences))
	for _, p := range preferences {
		if _, duplicate := seen[p.Key]; duplicate {
			return fmt.Errorf("preference key %q appears more than once", p.Key)
		}
		seen[p.Key] = struct{}{}
	}
	return nil
}
