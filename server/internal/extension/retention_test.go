package extension

import (
	"encoding/json"
	"testing"
)

func TestRetainedDataRequiresCompatibleProvider(t *testing.T) {
	previous := Record{Origin: "market:example/notes", MarketKey: "trusted", PackageDigest: "before"}
	for _, test := range []struct {
		from, to string
		accepted bool
	}{
		{"1.0.0", "1.0.0", true},
		{"1.0.0", "1.2.0", true},
		{"1.2.0", "1.0.0", false},
		{"1.2.0", "2.0.0", false},
		{"0.2.0", "0.2.1", true},
		{"0.2.0", "0.3.0", false},
		{"unknown", "1.0.0", false},
	} {
		candidate := previous
		candidate.PackageDigest, candidate.Version = "after", test.to
		if candidate.AcceptsData(previous.DataProvider(), test.from) != test.accepted {
			t.Errorf("%s to %s: expected accepted=%v", test.from, test.to, test.accepted)
		}
	}
	for _, candidate := range []Record{
		{Origin: previous.Origin, MarketKey: "different"},
		{Origin: "market:other/notes", MarketKey: previous.MarketKey},
		{Origin: previous.Origin, PackageDigest: previous.PackageDigest},
		{},
	} {
		candidate.Version = "1.0.0"
		if candidate.AcceptsData(previous.DataProvider(), "1.0.0") || candidate.AcceptsData("", "1.0.0") {
			t.Fatal("restored data without verified provenance")
		}
	}
}

func TestRetainedPreferencesExcludeExecutionAndSecretBindings(t *testing.T) {
	schema := Schema{Fields: []Field{
		{Name: "label"},
		{Name: "account", Section: SectionConnection},
		{Name: "hosts", Items: &Field{Format: "machine"}},
		{Name: "publish", Confirm: "Allow?"},
		{Name: "accounts", Items: &Field{Secret: &SecretSpec{}}},
		{Name: "options", Fields: []Field{{Name: "target", ClearsSecret: true}}},
	}}
	values := json.RawMessage(`{"label":"Notes","unknown":true,"account":"demo","hosts":["box"],"publish":true,"accounts":[{"_id":"slot"}],"options":{"target":"example.org"}}`)
	if kept := schema.preferences(values); string(kept) != `{"label":"Notes"}` {
		t.Fatalf("retained preferences: %s", kept)
	}
}
