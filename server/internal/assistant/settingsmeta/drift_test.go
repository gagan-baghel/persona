package settingsmeta

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDriftFixtures(t *testing.T) {
	var fixture struct {
		Schema int `json:"schema"`
		Cases  []struct {
			Name     string                             `json:"name"`
			Reverse  bool                               `json:"reverse"`
			Drop     []assistantwire.SettingKey         `json:"drop"`
			Report   []assistantwire.SettingsKeyDefault `json:"report"`
			Legacy   bool                               `json:"legacy"`
			Disabled bool                               `json:"disabled"`
			Expected *assistantwire.SettingsDrift       `json:"expected"`
		} `json:"cases"`
		Fingerprint struct {
			Keys []assistantwire.SettingsKeyDefault `json:"keys"`
			Hash string                             `json:"hash"`
		} `json:"fingerprint"`
		LegacySetting json.RawMessage `json:"legacy_setting"`
	}
	data, err := os.ReadFile("../../../../spec/fixtures/settings-meta/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fixture); err != nil {
		t.Fatal(err)
	}
	view, _ := New(true).View()
	for _, test := range fixture.Cases {
		t.Run(test.Name, func(t *testing.T) {
			sidecar := New(!test.Disabled)
			if _, visible := sidecar.View(); visible == test.Disabled {
				t.Fatalf("view available = %v, disabled = %v", visible, test.Disabled)
			}
			var client *assistantwire.SettingsClientSchema
			if !test.Legacy {
				keys := fixtureClientKeys(view.Entries, test.Drop, test.Report)
				if test.Reverse {
					slices.Reverse(keys)
				}
				client = &assistantwire.SettingsClientSchema{Schema: fixture.Schema, Keys: keys}
			}
			if test.Expected != nil {
				test.Expected.CatalogHash = view.CatalogHash
			}
			got, err := sidecar.Compare(client)
			if err != nil || !reflect.DeepEqual(got, test.Expected) {
				t.Fatalf("report = %+v, err = %v, want %+v", got, err, test.Expected)
			}
		})
	}
	t.Run("fingerprint format", func(t *testing.T) {
		var entries []assistantwire.SettingMetadata
		for _, key := range fixture.Fingerprint.Keys {
			entries = append(entries, assistantwire.SettingMetadata{Key: key.Key, Default: key.Default})
		}
		if got := schemaHash(entries); got != fixture.Fingerprint.Hash {
			t.Fatalf("hash = %q, want %q", got, fixture.Fingerprint.Hash)
		}
		entries[0].Impact = "New wording must not change the schema."
		if got := schemaHash(entries); got != fixture.Fingerprint.Hash {
			t.Fatalf("editing impact changed schemaHash to %q", got)
		}
		entries[0].Default = "bool:false"
		if schemaHash(entries) == fixture.Fingerprint.Hash {
			t.Fatal("changing a default did not change the fingerprint")
		}
	})
	t.Run("legacy setting JSON", func(t *testing.T) {
		var old assistantwire.Setting
		if err := json.Unmarshal(fixture.LegacySetting, &old); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(old)
		if err != nil || !bytes.Equal(got, fixture.LegacySetting) {
			t.Fatalf("legacy JSON = %s, err = %v, want %s", got, err, fixture.LegacySetting)
		}
	})
}

func fixtureClientKeys(entries []assistantwire.SettingMetadata, drop []assistantwire.SettingKey, report []assistantwire.SettingsKeyDefault) []assistantwire.SettingsKeyDefault {
	var keys []assistantwire.SettingsKeyDefault
	for _, entry := range entries {
		if slices.Contains(drop, entry.Key) || slices.ContainsFunc(report, func(r assistantwire.SettingsKeyDefault) bool { return r.Key == entry.Key }) {
			continue
		}
		keys = append(keys, assistantwire.SettingsKeyDefault{Key: entry.Key, Default: entry.Default})
	}
	return append(keys, report...)
}

func TestCompareExplicitEmptyAndInvalidViews(t *testing.T) {
	version := assistantwire.SettingsMetadataSchemaVersion
	sidecar := New(true)
	view, _ := sidecar.View()
	got, err := sidecar.Compare(&assistantwire.SettingsClientSchema{Schema: version})
	if err != nil || got == nil || len(got.MissingKeys) != len(view.Entries) {
		t.Fatalf("empty view = %+v, err %v; want every key missing", got, err)
	}
	for _, client := range []assistantwire.SettingsClientSchema{
		{Schema: version + 1},
		{Schema: version, Keys: []assistantwire.SettingsKeyDefault{{Key: ""}}},
		{Schema: version, Keys: []assistantwire.SettingsKeyDefault{{Key: "fixture.key"}, {Key: "fixture.key"}}},
	} {
		if report, err := sidecar.Compare(&client); report != nil || err == nil {
			t.Errorf("invalid view %+v returned %+v, %v", client, report, err)
		}
	}
	var disabled Sidecar
	if _, ok := disabled.View(); ok {
		t.Fatal("zero sidecar exposed a view")
	}
	if report, err := disabled.Compare(&assistantwire.SettingsClientSchema{Schema: version}); report != nil || err != nil {
		t.Fatalf("zero sidecar returned %+v, %v", report, err)
	}
}
