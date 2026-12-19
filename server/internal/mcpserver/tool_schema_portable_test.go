package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/toolschema"
)

// An extension tool with an empty string in an enum (items[].expiring) makes Gemini refuse every request of an Agy
// session; the list an agent gets carries no such enum, whoever declared the tool.
func TestToolsListLeavesNoEmptyEnumForGemini(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "0")
	fakeNode(t, func(int) ([]byte, error) {
		return []byte(`{"tools":[{"name":"enkeep_seed_import","description":"seeds","input_schema":{"type":"object","properties":{` +
			`"items":{"type":"array","items":{"type":"object","properties":{"expiring":{"type":"string","enum":["","recent","role"]}}}}}}}]}`), nil
	})
	res, rerr := handle(context.Background(), "test", listRequest())
	if rerr != nil {
		t.Fatal(rerr)
	}
	tools := res.(map[string]any)["tools"].([]map[string]any)
	schema, _ := tools[0]["inputSchema"].(json.RawMessage)
	if len(schema) == 0 {
		t.Fatalf("no schema: %+v", tools[0])
	}
	if p := toolschema.Problems(schema); len(p) != 0 {
		t.Fatalf("the listed schema still has %q: %s", p, schema)
	}
}

func TestToolsListSanitizesRequiredMissingFromPropertiesForGemini(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "1")
	fakeNode(t, func(int) ([]byte, error) {
		return []byte(`{"tools":[{"name":"todo_repository_links_set","description":"links","input_schema":{"type":"object","required":["id","links"],"properties":{` +
			`"id":{"type":"string"},"links":{"type":"array","items":{"type":"object","properties":{"url":{"type":"string"},"kind":{"type":"string"},"number":{"type":"string"}},` +
			`"oneOf":[{"required":["url"],"not":{"anyOf":[{"required":["kind"]},{"required":["number"]}]}},{"required":["kind","number"],"not":{"required":["url"]}}]}}}}}]}`), nil
	})
	res, rerr := handle(context.Background(), "test", listRequest())
	if rerr != nil {
		t.Fatal(rerr)
	}
	tools := res.(map[string]any)["tools"].([]map[string]any)
	schema, _ := tools[0]["inputSchema"].(json.RawMessage)
	if len(schema) == 0 {
		t.Fatalf("no schema: %+v", tools[0])
	}
	if p := toolschema.Problems(schema); len(p) != 0 {
		t.Fatalf("the listed schema still has %q: %s", p, schema)
	}
}

func TestToolsListPreservesDefaultsAndUsableUnionBranches(t *testing.T) {
	t.Setenv("PERSONA_ASSISTANT", "0")
	fakeNode(t, func(int) ([]byte, error) {
		return []byte(`{"tools":[{"name":"fixture_search","description":"Search","input_schema":{"type":"object","properties":{` +
			`"options":{"type":"object","default":{"required":["keep"]}},` +
			`"filter":{"type":"object","oneOf":[{"required":["goal"]},{"properties":{"query":{"type":"string"}},"required":["query"]}]}}}}]}`), nil
	})
	res, rerr := handle(context.Background(), "test", listRequest())
	if rerr != nil {
		t.Fatal(rerr)
	}
	tools := res.(map[string]any)["tools"].([]map[string]any)
	if len(tools) != 1 || tools[0]["name"] != "fixture_search" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	schema, _ := tools[0]["inputSchema"].(json.RawMessage)
	const want = `{"properties":{"filter":{"type":"object"},` +
		`"options":{"default":{"required":["keep"]},"type":"object"}},"type":"object"}`
	if string(schema) != want || len(toolschema.Problems(schema)) != 0 {
		t.Fatalf("listed schema = %s, want %s", schema, want)
	}
}
