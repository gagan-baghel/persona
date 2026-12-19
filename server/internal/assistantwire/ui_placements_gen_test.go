package assistantwire

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestUIPlacementWireRoundTrip(t *testing.T) {
	for _, file := range []string{"wire", "entry-presentation"} {
		data, err := os.ReadFile("../../../spec/fixtures/ui-placements/" + file + ".json")
		if err != nil {
			t.Fatal(err)
		}
		var fixture struct {
			Cases []struct {
				Name  string
				Input json.RawMessage
			}
		}
		if err := json.Unmarshal(data, &fixture); err != nil {
			t.Fatal(err)
		}
		for _, sample := range fixture.Cases {
			t.Run(sample.Name, func(t *testing.T) {
				var input struct {
					Layout         *UIPlacementLayout        `json:"layout,omitempty"`
					Recommendation UIPlacementRecommendation `json:"recommendation"`
					Patch          UIPlacementPatch          `json:"patch"`
				}
				if err := json.Unmarshal(sample.Input, &input); err != nil {
					t.Fatal(err)
				}
				for _, operation := range input.Patch.Operations {
					switch operation.Op {
					case UIPlacementOpSetVariant:
						if operation.Variant == "" || operation.EntryVariant != nil {
							t.Fatalf("expected only a region variant: %+v", operation)
						}
					case UIPlacementOpSetEntryVariant:
						if operation.EntryVariant == nil || operation.Variant != "" {
							t.Fatalf("expected only an entry variant: %+v", operation)
						}
					}
				}
				encoded, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				var want, got any
				if err := json.Unmarshal(sample.Input, &want); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(want, got) {
					t.Fatalf("round trip changed the wire input\nwant %s\ngot %s", sample.Input, encoded)
				}
			})
		}
	}
}
