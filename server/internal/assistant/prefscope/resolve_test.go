package prefscope_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/prefscope"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type fixtureFile struct {
	Version int           `json:"version"`
	Cases   []fixtureCase `json:"cases"`
}

type fixtureCase struct {
	Name  string `json:"name"`
	Input struct {
		Enabled    bool                              `json:"enabled"`
		Preference assistantwire.PrefScopePreference `json:"preference"`
	} `json:"input"`
	Expected      assistantwire.PrefScopeResolution `json:"expected"`
	ExpectedDrift bool                              `json:"expected_drift"`
}

func TestSharedPreferenceScopeCases(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "spec", "fixtures", "pref-scope", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixtures fixtureFile
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	if fixtures.Version != 1 || len(fixtures.Cases) < 4 {
		t.Fatalf("fixture version %d with %d cases, want version 1 with at least four cases", fixtures.Version, len(fixtures.Cases))
	}
	for _, test := range fixtures.Cases {
		t.Run(test.Name, func(t *testing.T) {
			before := test.Input.Preference
			got, err := prefscope.Resolve(test.Input.Enabled, test.Input.Preference)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.Expected) {
				t.Fatalf("Resolve() = %#v, want %#v", got, test.Expected)
			}
			if !reflect.DeepEqual(test.Input.Preference, before) {
				t.Fatalf("Resolve changed its input: before %#v, after %#v", before, test.Input.Preference)
			}
			drift, err := prefscope.Drift(test.Input.Enabled, []assistantwire.PrefScopePreference{test.Input.Preference})
			if err != nil {
				t.Fatal(err)
			}
			if gotDrift := len(drift) == 1; gotDrift != test.ExpectedDrift {
				t.Fatalf("Drift() returned %#v, expected_drift=%t", drift, test.ExpectedDrift)
			}
			if test.ExpectedDrift {
				entry := drift[0]
				if entry.AccountValue != before.AccountValue || entry.DeviceValue != before.DeviceValue {
					t.Fatalf("Drift() changed values: entry %#v, input %#v", entry, before)
				}
				if !reflect.DeepEqual(entry.PrefScopeResolution, test.Expected) {
					t.Fatalf("Drift() resolution = %#v, want %#v", entry.PrefScopeResolution, test.Expected)
				}
			}
		})
	}
}

func TestMissingPolicyUsesDeviceOnlyCompatibilityDefault(t *testing.T) {
	got, err := prefscope.Resolve(true, assistantwire.PrefScopePreference{
		Key:          "device.theme",
		AccountValue: "dark",
		DeviceValue:  "light",
		DefaultValue: "system",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.EffectiveValue != "light" || got.Source != assistantwire.PrefScopeSourceDevice || got.Reason != assistantwire.PrefScopeReasonDeviceOnly {
		t.Fatalf("Resolve() = %#v, want device-only compatibility behavior", got)
	}
}
