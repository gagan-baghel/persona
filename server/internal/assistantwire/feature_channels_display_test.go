package assistantwire

import (
	"encoding/json"
	"testing"
)

// The display fields are omitempty: a decision without a window serializes exactly as the old wire shape, so an old
// hub's JSON and a new hub's no-window entries carry no new keys.
func TestFeatureDecisionDisplayFieldsAreOmittedWhenEmpty(t *testing.T) {
	raw, err := json.Marshal(FeatureDecision{Feature: "verify_drawer", Stage: "beta", Effective: false, Source: "channel"})
	if err != nil {
		t.Fatal(err)
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		t.Fatal(err)
	}
	if _, ok := object["display_placement"]; ok {
		t.Errorf("empty display_placement was serialized: %s", raw)
	}
	if _, ok := object["settings_target"]; ok {
		t.Errorf("empty settings_target was serialized: %s", raw)
	}
}

// A windowed decision carries both optional fields.
func TestFeatureDecisionCarriesDisplayProjection(t *testing.T) {
	raw, err := json.Marshal(FeatureDecision{Feature: "agents_highlights", Stage: "beta", Effective: true,
		Source: "override", DisplayPlacement: "advanced", SettingsTarget: "agents.highlights"})
	if err != nil {
		t.Fatal(err)
	}
	var got FeatureDecision
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.DisplayPlacement != "advanced" || got.SettingsTarget != "agents.highlights" {
		t.Fatalf("round trip lost the projection: %+v", got)
	}
}

// A client reading an old hub's decision (no display fields) gets the zero values and can fall back to Labs; the new
// fields are purely additive and never required.
func TestFeatureDecisionAcceptsOldHubJSONWithoutDisplayFields(t *testing.T) {
	const old = `{"id":"sidebar_keep_place","stage":"beta","effective":true,"source":"override"}`
	var got FeatureDecision
	if err := json.Unmarshal([]byte(old), &got); err != nil {
		t.Fatal(err)
	}
	if got.Feature != "sidebar_keep_place" || !got.Effective || got.Source != "override" {
		t.Fatalf("old decision changed: %+v", got)
	}
	if got.DisplayPlacement != "" || got.SettingsTarget != "" {
		t.Fatalf("old hub JSON populated display fields: %+v", got)
	}
}
