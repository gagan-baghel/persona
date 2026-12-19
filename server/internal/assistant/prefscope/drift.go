package prefscope

import "github.com/nwverse/persona/server/internal/assistantwire"

// Drift lists only snapshots whose explicitly present account and device values differ. It is a report, not a repair:
// neither input values nor any external state are changed. While disabled it returns an empty report without inspecting
// account state.
func Drift(enabled bool, preferences []assistantwire.PrefScopePreference) ([]assistantwire.PrefScopeDriftEntry, error) {
	out := make([]assistantwire.PrefScopeDriftEntry, 0)
	if !enabled {
		return out, nil
	}
	if err := validateList(preferences); err != nil {
		return nil, err
	}
	for _, p := range preferences {
		resolved, err := Resolve(true, p)
		if err != nil {
			return nil, err
		}
		if p.AccountValue == "" || p.DeviceValue == "" || p.AccountValue == p.DeviceValue {
			continue
		}
		out = append(out, assistantwire.PrefScopeDriftEntry{
			PrefScopeResolution: resolved,
			AccountValue:        p.AccountValue,
			DeviceValue:         p.DeviceValue,
		})
	}
	return out, nil
}
