package extension

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

// TestMCPToolSensitivityField pins the manifest field contributes.mcp_tools[].sensitivity (#23568): the
// optional closed vocabulary normal|outward|high defaults to normal, parses into the wire item, and an illegal
// value is refused by both the hub parser and the JSON Schema.
func TestMCPToolSensitivityField(t *testing.T) {
	for _, value := range []string{"", "normal", "outward", "high"} {
		change := func(it map[string]any) {
			if value != "" {
				it["sensitivity"] = value
			}
		}
		raw := mcpToolsManifest(t, "example-notes", []map[string]any{mcpTool(change)}, nil)
		m, err := Parse(raw)
		if err != nil {
			t.Fatalf("sensitivity %q: Parse: %v", value, err)
		}
		tools := m.MCPTools()
		if len(tools) != 1 {
			t.Fatalf("sensitivity %q: want 1 tool, got %d", value, len(tools))
		}
		// An omitted field stays the empty wire value; the policy layer resolves it to the normal default.
		if tools[0].Sensitivity != value {
			t.Errorf("sensitivity %q parsed as %q", value, tools[0].Sensitivity)
		}
		if schemaErr := wire.ValidateJSON("Manifest", raw); schemaErr != nil {
			t.Errorf("sensitivity %q must pass the manifest schema: %v", value, schemaErr)
		}
	}

	// A declared high class survives strict decoding and reaches the item the extmgr mapping reads.
	raw := mcpToolsManifest(t, "example-notes", []map[string]any{
		mcpTool(func(it map[string]any) {
			it["id"] = "examplenotes_vault_read"
			it["sensitivity"] = "high"
		}),
	}, nil)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.MCPTools()[0].Sensitivity; got != wire.MCPToolSensitivityHigh {
		t.Fatalf("declared high = %q, want %q", got, wire.MCPToolSensitivityHigh)
	}
}

// TestMCPToolSensitivityInvalidRefused covers the reject path: a typo or an out-of-vocabulary class must fail the
// hub install check (checkMCPTool) and the schema, never silently classify as normal.
func TestMCPToolSensitivityInvalidRefused(t *testing.T) {
	for _, bad := range []string{"HIGH", "critical", "secret", "normal ", "high\n"} {
		raw := mcpToolsManifest(t, "example-notes", []map[string]any{
			mcpTool(func(it map[string]any) { it["sensitivity"] = bad }),
		}, nil)
		if _, err := Parse(raw); err == nil || !strings.Contains(err.Error(), "sensitivity must be normal, outward or high") {
			t.Errorf("sensitivity %q: hub Parse error = %v, want the validation message", bad, err)
		}
		if err := wire.ValidateJSON("Manifest", raw); err == nil {
			t.Errorf("sensitivity %q must fail the JSON Schema enum", bad)
		}
	}

	// Direct checkMCPTool coverage for the closed set and the default.
	validSchema := wire.MCPToolInputSchema(json.RawMessage(`{"type":"object"}`))
	for _, ok := range []string{"", "normal", "outward", "high"} {
		item := MCPToolItem{ID: "examplenotes_x", Description: "x", InputSchema: validSchema, Access: wire.MCPToolAccessRead, Sensitivity: ok}
		if err := checkMCPTool(item); err != nil {
			t.Errorf("checkMCPTool sensitivity %q: unexpected error %v", ok, err)
		}
	}
	bad := MCPToolItem{ID: "examplenotes_x", Description: "x", InputSchema: validSchema, Access: wire.MCPToolAccessRead, Sensitivity: "critical"}
	if err := checkMCPTool(bad); err == nil || !strings.Contains(err.Error(), "sensitivity must be normal, outward or high") {
		t.Fatalf("checkMCPTool invalid sensitivity error = %v", err)
	}
}
