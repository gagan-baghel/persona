package prefscope_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestDriftListsOnlyPresentDifferencesWithoutWriteback(t *testing.T) {
	preferences := []assistantwire.PrefScopePreference{
		{
			Key: devicewire.DevicePrefKeyDeviceTheme, Policy: assistantwire.PrefScopePolicyFollowAccount,
			AccountValue: devicewire.DevicePrefValueDark, DeviceValue: devicewire.DevicePrefValueLight,
		},
		{
			Key: devicewire.DevicePrefKeyDeviceLanguage, Policy: assistantwire.PrefScopePolicyFollowAccount,
			AccountValue: devicewire.DevicePrefValueEn, DeviceValue: devicewire.DevicePrefValueEn,
		},
		{
			Key: devicewire.DevicePrefKeyDeviceTextSize, Policy: assistantwire.PrefScopePolicyFollowAccount,
			DeviceValue: devicewire.DevicePrefValueSmall,
		},
		{
			Key: devicewire.DevicePrefKeyDeviceSettingsScrollMode, Policy: assistantwire.PrefScopePolicyDeviceOnly,
			AccountValue: devicewire.DevicePrefValueOn, DeviceValue: devicewire.DevicePrefValueOff,
		},
	}
	before := slices.Clone(preferences)
	got, err := prefscope.Drift(true, preferences)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("Drift() returned %d entries, want 2: %#v", len(got), got)
	}
	if got[0].Key != devicewire.DevicePrefKeyDeviceTheme || got[0].EffectiveValue != devicewire.DevicePrefValueDark ||
		got[0].Reason != assistantwire.PrefScopeReasonAccountDeviceConflict {
		t.Errorf("first drift = %#v, want account-wins theme conflict", got[0])
	}
	if got[1].Key != devicewire.DevicePrefKeyDeviceSettingsScrollMode || got[1].EffectiveValue != devicewire.DevicePrefValueOff ||
		got[1].Reason != assistantwire.PrefScopeReasonDeviceOnly {
		t.Errorf("second drift = %#v, want unchanged device-only scroll value", got[1])
	}
	if !reflect.DeepEqual(preferences, before) {
		t.Fatalf("Drift changed input: before %#v, after %#v", before, preferences)
	}
}

func TestDriftDisabledReturnsEmptyWithoutValidatingAccountState(t *testing.T) {
	got, err := prefscope.Drift(false, []assistantwire.PrefScopePreference{{
		Key: "unknown", Policy: "future-policy", AccountValue: "future", DeviceValue: "future",
	}})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("Drift(false) = %#v, %v; want non-nil empty report without inspecting snapshots", got, err)
	}
}
