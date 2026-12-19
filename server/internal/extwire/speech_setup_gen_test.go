package extwire

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/jsonsubset"
)

// TestSpeechSetupRoundTrip reads every case of spec/fixtures/speech-setup/setup.json (#23457): expected.setup decodes
// into the generated SpeechSetup with unknown fields refused, marshals back as the same JSON values, and holds to
// schema/wire/speech-setup.schema.json. The cases pin an offer with steps that asks for a key, an offer without steps
// that asks for nothing, and an answer with nothing to offer.
func TestSpeechSetupRoundTrip(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "wire", "speech-setup.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := jsonsubset.Compile(data)
	if err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "speech-setup", "setup.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name     string `json:"name"`
			Expected struct {
				Setup json.RawMessage `json:"setup"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) != 3 {
		t.Fatalf("speech-setup/setup.json has %d cases, want 3", len(doc.Cases))
	}
	seenKeyOffer, seenSettingsOffer, seenNoOffer := false, false, false
	for _, c := range doc.Cases {
		var setup SpeechSetup
		dec := json.NewDecoder(bytes.NewReader(c.Expected.Setup))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&setup); err != nil {
			t.Fatalf("%s: decode: %v", c.Name, err)
		}
		switch o := setup.Meetings.Offer; {
		case o == nil:
			seenNoOffer = true
		case o.AsksKey && o.KeyTitle != "" && o.Note != "" && len(o.Steps) > 0:
			seenKeyOffer = true
		case !o.AsksKey && len(o.Steps) == 0:
			seenSettingsOffer = true
		}
		out, err := json.Marshal(setup)
		if err != nil {
			t.Fatalf("%s: marshal: %v", c.Name, err)
		}
		var want, got any
		if err := json.Unmarshal(c.Expected.Setup, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: round-trip mismatch\n want %s\n got  %s", c.Name, c.Expected.Setup, out)
		}
		v, err := jsonsubset.Decode(out)
		if err != nil {
			t.Fatal(err)
		}
		schema, _ := root["$defs"].(map[string]any)["SpeechSetup"].(map[string]any)
		if problem := jsonsubset.ValidateAt(root, schema, v, "$", 0); problem != "" {
			t.Errorf("%s: schema violation: %s", c.Name, problem)
		}
	}
	if !seenKeyOffer || !seenSettingsOffer || !seenNoOffer {
		t.Errorf("setup.json misses a kind of answer: key offer %v, settings offer %v, no offer %v", seenKeyOffer, seenSettingsOffer, seenNoOffer)
	}
}
