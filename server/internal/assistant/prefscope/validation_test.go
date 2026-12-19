package prefscope_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestResolveRejectsInvalidEnabledSnapshots(t *testing.T) {
	valid := assistantwire.PrefScopePreference{
		Key:          devicewire.DevicePrefKeyDeviceTheme,
		Policy:       assistantwire.PrefScopePolicyAccountOnly,
		AccountValue: devicewire.DevicePrefValueDark,
		DeviceValue:  devicewire.DevicePrefValueLight,
		DefaultValue: devicewire.DevicePrefValueSystem,
	}
	for _, test := range []struct {
		name   string
		mutate func(*assistantwire.PrefScopePreference)
	}{
		{name: "gesture only key", mutate: func(p *assistantwire.PrefScopePreference) { p.Key = devicewire.DevicePrefKeyDevicePwaInstall }},
		{name: "unknown policy", mutate: func(p *assistantwire.PrefScopePreference) { p.Policy = "future-policy" }},
		{name: "account value from another key", mutate: func(p *assistantwire.PrefScopePreference) { p.AccountValue = devicewire.DevicePrefValueLarge }},
		{name: "device value from another key", mutate: func(p *assistantwire.PrefScopePreference) { p.DeviceValue = devicewire.DevicePrefValueOn }},
		{name: "default value from another key", mutate: func(p *assistantwire.PrefScopePreference) { p.DefaultValue = devicewire.DevicePrefValueJa }},
	} {
		t.Run(test.name, func(t *testing.T) {
			preference := valid
			test.mutate(&preference)
			if _, err := prefscope.Resolve(true, preference); err == nil {
				t.Fatalf("Resolve(true, %#v) succeeded, want validation error", preference)
			}
		})
	}
}

func TestDisabledResolutionDoesNotInspectAccountOrPolicy(t *testing.T) {
	got, err := prefscope.Resolve(false, assistantwire.PrefScopePreference{
		Key:          devicewire.DevicePrefKeyDeviceTheme,
		Policy:       "future-policy",
		AccountValue: "future-account-value",
		DeviceValue:  devicewire.DevicePrefValueDark,
		DefaultValue: devicewire.DevicePrefValueSystem,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.EffectiveValue != devicewire.DevicePrefValueDark || got.Source != assistantwire.PrefScopeSourceDevice || got.Reason != assistantwire.PrefScopeReasonDisabled {
		t.Fatalf("Resolve(false) = %#v, want unchanged device value", got)
	}
}

func TestResolveAllRejectsDuplicateAndExcessKeys(t *testing.T) {
	preference := assistantwire.PrefScopePreference{Key: devicewire.DevicePrefKeyDeviceTheme, DeviceValue: devicewire.DevicePrefValueDark}
	if _, err := prefscope.ResolveAll(true, []assistantwire.PrefScopePreference{preference, preference}); err == nil {
		t.Fatal("ResolveAll accepted a duplicate key")
	}
	tooMany := make([]assistantwire.PrefScopePreference, assistantwire.PrefScopeMaxPreferences+1)
	if _, err := prefscope.ResolveAll(true, tooMany); err == nil {
		t.Fatal("ResolveAll accepted more than the request limit")
	}
}

func TestResolveAllPreservesOrderAndEmptyShape(t *testing.T) {
	empty, err := prefscope.ResolveAll(true, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("ResolveAll(nil) = %#v, %v; want non-nil empty slice", empty, err)
	}
	preferences := []assistantwire.PrefScopePreference{
		{Key: devicewire.DevicePrefKeyDeviceTextSize, DeviceValue: devicewire.DevicePrefValueLarge},
		{Key: devicewire.DevicePrefKeyDeviceTheme, DeviceValue: devicewire.DevicePrefValueDark},
	}
	before := slices.Clone(preferences)
	got, err := prefscope.ResolveAll(true, preferences)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Key != preferences[0].Key || got[1].Key != preferences[1].Key {
		t.Fatalf("ResolveAll() = %#v, want request order", got)
	}
	if !reflect.DeepEqual(preferences, before) {
		t.Fatalf("ResolveAll changed input: before %#v, after %#v", before, preferences)
	}
}
