package extension

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

// TestNavIconsMatchViewSchema: the icons the hub accepts in a manifest's ui.icon (wire.NavIcons, compiled into the
// hub) are exactly the NavIcon enum of schema/extension/view.schema.json, in order. A new icon lands in the schema,
// is regenerated into wire, and ships in a hub build before any extension names it (docs/lessons/extensions.md).
func TestNavIconsMatchViewSchema(t *testing.T) {
	raw, err := os.ReadFile("../../../schema/extension/view.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs map[string]struct {
			Enum []string `json:"enum"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	want := schema.Defs["NavIcon"].Enum
	if len(want) == 0 {
		t.Fatal("view.schema.json has no $defs.NavIcon enum")
	}
	if !slices.Equal(wire.NavIcons, want) {
		t.Fatalf("wire.NavIcons differs from view.schema.json's NavIcon enum; run the wire generator (scripts/gen/extension_schema.py)\nwire:   %v\nschema: %v", wire.NavIcons, want)
	}
	if !slices.Equal(UIIcons, wire.NavIcons) {
		t.Fatalf("extension.UIIcons is not wire.NavIcons")
	}
}
