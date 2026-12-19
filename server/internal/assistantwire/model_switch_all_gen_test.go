package assistantwire

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/jsonsubset"
)

func TestSwitchAllRequestSchemaRoundTrip(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "wire", "model-switch-all.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The request uses only local references. Resolve those as
	// ValidateAt walks it, without compiling unrelated response definitions.
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	schema := root["$defs"].(map[string]any)["ModelSwitchAllRequest"].(map[string]any)
	for _, raw := range []string{
		`{"provider":"launcher.claude","dry_run":true,"expected_revision":"before"}`,
		`{"provider":"launcher.claude","sources":[{"provider":"launcher.claude"},{"provider":"launcher.codex"}],"tiers_only":true,"balanced_tiers":["dev","mixed"],"dry_run":false,"expected_revision":"before"}`,
	} {
		var req ModelSwitchAllRequest
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		want, err := jsonsubset.Decode([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := jsonsubset.Decode(out)
		if err != nil || !reflect.DeepEqual(want, got) {
			t.Fatalf("request changed from %s to %s: %v", raw, out, err)
		}
		if problem := jsonsubset.ValidateAt(root, schema, got, "$", 0); problem != "" {
			t.Fatal(problem)
		}
	}
}
