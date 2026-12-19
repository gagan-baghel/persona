package featurechanneladapt

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// settingsWith is the Labs choices and record whose only choice is the field name set to choice ("null", "true" or
// "false"), wherever the manager keeps that field.
func settingsWith(t *testing.T, name, choice string) (assistantwire.UILabs, Record) {
	t.Helper()
	doc := []byte(`{"` + name + `":` + choice + `}`)
	var r Record
	strict := json.NewDecoder(bytes.NewReader(doc))
	strict.DisallowUnknownFields()
	if strict.Decode(&r) == nil {
		return assistantwire.UILabs{}, r
	}
	var labs assistantwire.UILabs
	strict = json.NewDecoder(bytes.NewReader(doc))
	strict.DisallowUnknownFields()
	if err := strict.Decode(&labs); err != nil {
		t.Fatalf("%s is in neither the Labs choices nor the record: %v", name, err)
	}
	return labs, r
}

// On the stable channel, every feature a manager setting stores is on exactly when the owner turned it on, as the
// manager read these settings before featurechannel: no choice and off are off. A feature that needs a module is off
// while the manager says it runs none.
func TestOnTheStableChannelAChoiceIsWhatTheSettingSays(t *testing.T) {
	needsModule := map[string]bool{"health_main_chat": true, "health_strength_atlas": true}
	for _, field := range managerFields() {
		for _, tc := range []struct {
			choice string
			want   bool
		}{{"null", false}, {"false", false}, {"true", !needsModule[field.name]}} {
			labs, r := settingsWith(t, field.name, tc.choice)
			if got := FromSettings(featurechannel.ChannelStable(), labs, r).On(field.feature); got != tc.want {
				t.Errorf("%s = %s: on is %v, want %v", field.name, tc.choice, got, tc.want)
			}
		}
	}
}

// The Labs choices and the record hold every feature managerFields lists, and nothing else: no defect.
func TestTheSettingsHoldEveryManagerField(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("FromSettings raised %v", r)
		}
	}()
	FromSettings(featurechannel.ChannelStable(), assistantwire.UILabs{}, Record{})
}

// A channel past stable turns on what the owner did not choose, by stage; a choice still wins.
func TestTheChannelDecidesWhatTheOwnerDidNotChoose(t *testing.T) {
	labs, r := settingsWith(t, "review_report", "false")
	beta := FromSettings(featurechannel.ChannelBeta(), labs, r)
	if beta.On(featurechannel.FeatureReviewReport()) {
		t.Error("an explicit off lost to the beta channel")
	}
	if !beta.On(featurechannel.FeatureVerifyDrawer()) {
		t.Error("a beta feature nobody chose is off on the beta channel")
	}
}
