package models

import (
	"encoding/json"
	"slices"
	"testing"
)

// The redaction function's output is a whitelist, not a filtered view: a fully loaded LauncherView keeps only the
// selector fields, and each model keeps only id and name.
func TestLaunchersForExtensionWhitelist(t *testing.T) {
	got := launchersForExtension([]LauncherView{richLauncherView()})
	if len(got) != 1 {
		t.Fatalf("one launcher in, %d out", len(got))
	}
	raw, err := json.Marshal(got[0])
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatal(err)
	}
	for key := range entry {
		if !slices.Contains(extensionLauncherKeys, key) {
			t.Errorf("redacted entry names a key outside the whitelist: %q", key)
		}
	}
	for _, key := range strippedLauncherKeys {
		if _, ok := entry[key]; ok {
			t.Errorf("redacted entry still names stripped key %q", key)
		}
	}
	if string(entry["name"]) != `"gw"` || string(entry["model"]) != `"m1"` || string(entry["small_model"]) != `"m1s"` ||
		string(entry["effort"]) != `"high"` || string(entry["agent"]) != `"claude"` || string(entry["kind"]) != `"launcher"` ||
		string(entry["display_name"]) != `"Gateway"` {
		t.Errorf("a kept field lost its value: %s", raw)
	}
	if string(entry["has_key"]) != "true" || string(entry["pi"]) != "true" {
		t.Errorf("has_key/pi were not kept: %s", raw)
	}
	var models []map[string]json.RawMessage
	if err := json.Unmarshal(entry["models"], &models); err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 {
		t.Fatalf("one model in, %d out", len(models))
	}
	for key := range models[0] {
		if !slices.Contains(extensionProviderModelKeys, key) {
			t.Errorf("redacted model names a key outside id/name: %q", key)
		}
	}
	if string(models[0]["id"]) != `"m1"` || string(models[0]["name"]) != `"Model One"` {
		t.Errorf("the model's id/name were not kept: %s", models[0])
	}
}
