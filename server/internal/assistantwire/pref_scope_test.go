package assistantwire

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestPrefScopeClosedSetsRejectUnknownValues(t *testing.T) {
	if PrefScopePolicy("future").Valid() || PrefScopeSource("future").Valid() || PrefScopeReason("future").Valid() {
		t.Fatal("an unknown preference scope closed-set value was accepted")
	}
	for _, policy := range []PrefScopePolicy{PrefScopePolicyAccountOnly, PrefScopePolicyDeviceOnly, PrefScopePolicyFollowAccount} {
		if !policy.Valid() {
			t.Errorf("policy %q is not valid", policy)
		}
	}
}

func TestPrefScopeResolutionAlwaysMarshalsEffectiveValueSourceAndReason(t *testing.T) {
	raw, err := json.Marshal(PrefScopeResolution{Key: devicewire.DevicePrefKeyDeviceTheme, Source: PrefScopeSourceNone, Reason: PrefScopeReasonNoValue})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"effective_value", "source", "reason"} {
		if _, present := fields[name]; !present {
			t.Errorf("resolution JSON %s does not contain %q", raw, name)
		}
	}
	if string(fields["effective_value"]) != `""` {
		t.Errorf("effective_value = %s, want an explicit empty value", fields["effective_value"])
	}
}

func TestPrefScopeRoutesAreTypedRegistryEntries(t *testing.T) {
	for _, route := range []string{RouteSettingsPrefScopeResolve, RouteSettingsPrefScopeDrift} {
		if !slices.Contains(Routes, route) {
			t.Errorf("route %q is absent from Routes", route)
		}
	}
}
