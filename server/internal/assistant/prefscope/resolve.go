package prefscope

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

// Resolve explains one preference without changing its snapshot. Disabled resolution is the existing device-first
// behavior: account state and scope policy are ignored, and the device value falls back to its reported default.
func Resolve(enabled bool, preference assistantwire.PrefScopePreference) (assistantwire.PrefScopeResolution, error) {
	p, err := normalize(enabled, preference)
	if err != nil {
		return assistantwire.PrefScopeResolution{}, err
	}
	if !enabled {
		return deviceResolution(p, assistantwire.PrefScopeReasonDisabled), nil
	}

	switch p.Policy {
	case assistantwire.PrefScopePolicyAccountOnly:
		if p.AccountValue != "" {
			return resolution(p.Key, p.AccountValue, assistantwire.PrefScopeSourceAccount, assistantwire.PrefScopeReasonAccountOnly), nil
		}
		return defaultResolution(p, assistantwire.PrefScopeReasonAccountOnlyDefault), nil
	case assistantwire.PrefScopePolicyDeviceOnly:
		return deviceResolution(p, assistantwire.PrefScopeReasonDeviceOnly), nil
	case assistantwire.PrefScopePolicyFollowAccount:
		if p.AccountValue != "" {
			reason := assistantwire.PrefScopeReasonFollowAccount
			if p.DeviceValue != "" && p.DeviceValue != p.AccountValue {
				reason = assistantwire.PrefScopeReasonAccountDeviceConflict
			}
			return resolution(p.Key, p.AccountValue, assistantwire.PrefScopeSourceAccount, reason), nil
		}
		if p.DeviceValue != "" {
			return resolution(p.Key, p.DeviceValue, assistantwire.PrefScopeSourceDevice, assistantwire.PrefScopeReasonFollowAccountDevice), nil
		}
		return defaultResolution(p, assistantwire.PrefScopeReasonFollowAccountDefault), nil
	default:
		panic("normalized preference scope policy is not exhaustive")
	}
}

// ResolveAll resolves distinct keys in request order and returns a non-nil empty slice for an empty request.
func ResolveAll(enabled bool, preferences []assistantwire.PrefScopePreference) ([]assistantwire.PrefScopeResolution, error) {
	if err := validateList(preferences); err != nil {
		return nil, err
	}
	out := make([]assistantwire.PrefScopeResolution, 0, len(preferences))
	for _, p := range preferences {
		resolved, err := Resolve(enabled, p)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return out, nil
}

func deviceResolution(p assistantwire.PrefScopePreference, selected assistantwire.PrefScopeReason) assistantwire.PrefScopeResolution {
	if p.DeviceValue != "" {
		return resolution(p.Key, p.DeviceValue, assistantwire.PrefScopeSourceDevice, selected)
	}
	reason := selected
	if selected == assistantwire.PrefScopeReasonDeviceOnly {
		reason = assistantwire.PrefScopeReasonDeviceOnlyDefault
	}
	return defaultResolution(p, reason)
}

func defaultResolution(p assistantwire.PrefScopePreference, reason assistantwire.PrefScopeReason) assistantwire.PrefScopeResolution {
	if p.DefaultValue == "" {
		return resolution(p.Key, "", assistantwire.PrefScopeSourceNone, assistantwire.PrefScopeReasonNoValue)
	}
	return resolution(p.Key, p.DefaultValue, assistantwire.PrefScopeSourceDefault, reason)
}

func resolution(key devicewire.DevicePrefKey, value devicewire.DevicePrefValue, source assistantwire.PrefScopeSource, reason assistantwire.PrefScopeReason) assistantwire.PrefScopeResolution {
	return assistantwire.PrefScopeResolution{Key: key, EffectiveValue: value, Source: source, Reason: reason}
}
