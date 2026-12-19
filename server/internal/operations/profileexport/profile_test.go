package profileexport

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPortableSettings(t *testing.T) {
	profile := newProfile()
	for key, raw := range map[string]string{
		"assistant":                          `{"notes":"# About\n","main":"unwanted","launcher":"desk","machine_id":"old-host","timezone":"UTC","memory_dreaming":true,"leaders":["unwanted"]}`,
		"assistant.tasks":                    `[{"title":"Briefing","repeat":"daily","time":"08:00","session_id":"unwanted","last_run":"unwanted","start_grant":"unwanted"}]`,
		"assistant.directions":               `{"unwanted":{"name":"Garden","notes":"Seeds","progress":{"doing":"planting","links":["unwanted"]}},"ended":{"name":"unwanted","ended_at":"yesterday"}}`,
		"model_config.main":                  `{"binding":{"model":"small","provider":"desk","apiKey":"unwanted"}}`,
		"model_profiles":                     `{"profiles":[{"name":"Focus","tiers":{"fast":{"launcher":"desk","private_key":"unwanted"}}}]}`,
		"launchers.managed":                  `[{"name":"desk","key_sealed":"unwanted","headers_sealed":"unwanted","env":{"other":"unwanted"}}]`,
		"ui_placements/device/hub/assistant": `{"tabs":["mail"]}`,
		"agents.grouping":                    `"project"`, "modules": `{"disabled":["sample"]}`,
	} {
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal(err)
		}
		profile.setting(key, value)
	}
	for _, key := range strings.Fields(`node_model.desk sessions.archived.x assistant.acceptance assistant.completed_task_stops assistant.pr_feedback_log assistant.card_ledger.new assistant.runs agents.tool_loops model_profiles.state launchers.machine_keys unknown`) {
		profile.setting(key, "unwanted")
	}
	if profile.about != "# About\n" {
		t.Fatalf("about = %q", profile.about)
	}
	data, err := json.Marshal([]any{profile.preferences, profile.models, profile.layout, profile.routines, profile.directions})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "unwanted") {
		t.Fatalf("runtime or credential leaked: %s", data)
	}
	for _, want := range []string{"UTC", "description", "memory_dreaming", "desk", "old-host", "Briefing", "08:00", "Garden", "planting", "small", "Focus", "mail", "project", "sample"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in %s", want, data)
		}
	}
}

func TestRedaction(t *testing.T) {
	var config any
	if err := json.Unmarshal([]byte(`{"mode":"dark","nested":[{"accessToken":"hidden","myKey":"hidden","secret":"hidden","PaSsWoRd":"hidden","sealed":"hidden","value":"Bearer hidden","url":"https://user:hidden@example.com"}]}`), &config); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(portable(config))
	if err != nil || strings.Contains(string(data), "hidden") || !strings.Contains(string(data), "dark") {
		t.Fatalf("redaction = %s, %v", data, err)
	}
}

func TestCredentialBoundaries(t *testing.T) {
	for _, text := range []string{"--password hidden", "--api-key hidden", "Authorization: Basic hidden", "https://example.com/?access_token=hidden", "-----BEGIN OPENSSH PRIVATE KEY-----", "key=hidden", "secret.key: hidden"} {
		if portable(text) == text {
			t.Errorf("unfiltered credential form: %s", text)
		}
	}
	if portable("Basic gardening tips") != "Basic gardening tips" {
		t.Fatal("redacted normal prose")
	}
	for _, key := range catalogKeys {
		profile := newProfile()
		profile.setting(key, true)
		if profile.preferences[key].(map[string]any)["description"] == "" {
			t.Error("no description:", key)
		}
	}
	profile := newProfile()
	profile.setting("agents.prefs", map[string]any{"pins": []any{"hidden"}, "view": map[string]any{"sort": "unread"}})
	profile.setting("execution.channels", []any{map[string]any{"name": "personal-api", "credential": "hidden", "key_reference_sealed": "hidden"}})
	profile.setting("assistant.tasks", []any{map[string]any{"wake_on": map[string]any{"source": "feed", "woke": map[string]any{"text": "hidden"}}}})
	raw, err := json.Marshal([]any{profile.routines, profile.models, profile.layout, profile.checklist()})
	if err != nil || strings.Contains(string(raw), "hidden") || !strings.Contains(string(raw), "personal-api") || !strings.Contains(string(raw), "unread") || !strings.Contains(string(raw), "feed") {
		t.Fatalf("bad projection: %s", raw)
	}
}
