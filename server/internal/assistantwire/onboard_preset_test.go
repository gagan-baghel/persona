package assistantwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestOnboardPresetValueValidationAndJSON(t *testing.T) {
	for _, value := range []assistantwire.OnboardPresetValue{
		assistantwire.OnboardPresetText("sandbox"),
		assistantwire.OnboardPresetBoolean(false),
		assistantwire.OnboardPresetBoolean(true),
	} {
		if !value.Valid() {
			t.Errorf("valid value rejected: %+v", value)
		}
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var decoded assistantwire.OnboardPresetValue
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded != value {
			t.Errorf("round trip changed %+v to %+v", value, decoded)
		}
	}
	for _, value := range []assistantwire.OnboardPresetValue{
		{},
		{Kind: "unknown"},
		{Kind: assistantwire.OnboardPresetValueText},
		{Kind: assistantwire.OnboardPresetValueText, Text: "sandbox", Boolean: true},
		{Kind: assistantwire.OnboardPresetValueBoolean, Text: "true"},
	} {
		if value.Valid() {
			t.Errorf("invalid value accepted: %+v", value)
		}
	}
	raw, err := json.Marshal(assistantwire.OnboardPresetBoolean(false))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"kind":"boolean"}` {
		t.Fatalf("false boolean JSON = %s", raw)
	}
}
