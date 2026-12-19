package prompts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/jsonsubset"
)

// #29214 production follow-up: after learning sections/items/type, the real Agent sent six
// text components containing only {"type":"text"}. The model-facing schema must name the
// content field and preserve both native BindableString forms.
func TestTodoVisualSchemaGuidesTextContent(t *testing.T) {
	tool := agentTodoVisualTool(t)
	var root map[string]any
	if err := json.Unmarshal(tool.InputSchema, &root); err != nil {
		t.Fatal(err)
	}
	at := func(path ...string) map[string]any {
		t.Helper()
		var node any = root
		for _, key := range path {
			m, ok := node.(map[string]any)
			if !ok {
				t.Fatalf("%v: not an object", path)
			}
			node, ok = m[key]
			if !ok {
				t.Fatalf("%v: missing %q", path, key)
			}
		}
		out, ok := node.(map[string]any)
		if !ok {
			t.Fatalf("%v: not an object", path)
		}
		return out
	}
	view := at("properties", "view")
	if description, _ := view["description"].(string); !strings.Contains(description, "type=text requires text") {
		t.Errorf("view description does not require text content: %q", description)
	}
	text := at("properties", "view", "properties", "sections", "items", "properties", "items", "items", "properties", "text")
	types, _ := text["type"].([]any)
	for _, want := range []any{"string", "object"} {
		if !slices.Contains(types, want) {
			t.Errorf("text types = %v, want both string and object for BindableString", types)
		}
	}
	if description, _ := text["description"].(string); !strings.Contains(description, "Required for type=text") || !strings.Contains(description, "$expr") {
		t.Errorf("text description = %q, want required content and binding guidance", description)
	}
	schema, err := jsonsubset.Compile(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, text string }{
		{"plain text", `"Verified"`},
		{"bindable text", `{"$expr":["get","choice"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view := `{"model":{"choice":"Verified"},"sections":[{"items":[{"type":"text","text":` + tc.text + `}]}]}`
			input := `{"view":` + view + `,"summary":"x","expected_hash":"h"}`
			value, err := jsonsubset.Decode([]byte(input))
			if err != nil {
				t.Fatal(err)
			}
			if problem := jsonsubset.Validate(schema, value); problem != "" {
				t.Errorf("advertised schema rejects %s: %s", tc.name, problem)
			}
			if err := serverAcceptsTodoVisual(view); err != nil {
				t.Errorf("native server rejects %s: %v", tc.name, err)
			}
		})
	}
}
