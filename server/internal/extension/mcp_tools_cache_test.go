package extension

import (
	"encoding/json"
	"strings"
	"testing"
)

// BenchmarkManifestMCPTools: one read of an unchanged manifest's mcp_tools (extmgr.Installation.ReadTool on every
// discovery pass, #34657 item 3), with MCPToolsMost tools.
func BenchmarkManifestMCPTools(b *testing.B) {
	raw, err := json.Marshal(mcpToolsN(MCPToolsMost))
	if err != nil {
		b.Fatal(err)
	}
	m := &Manifest{Contributes: map[string]json.RawMessage{"mcp_tools": raw}}
	b.ReportAllocs()
	for b.Loop() {
		if len(m.MCPTools()) != MCPToolsMost {
			b.Fatal("tools lost")
		}
	}
}

// The kept mcp_tools follow the manifest's bytes: a changed declaration (a new version, another extension's) answers
// its own tools, and what a caller does to the tools it got never reaches the next read (#34657).
func TestManifestMCPToolsKeptFollowsTheDeclaration(t *testing.T) {
	declare := func(tools []map[string]any) *Manifest {
		t.Helper()
		raw, err := json.Marshal(tools)
		if err != nil {
			t.Fatal(err)
		}
		return &Manifest{Contributes: map[string]json.RawMessage{"mcp_tools": raw}}
	}
	ids := func(tools []MCPToolItem) string {
		var out []string
		for _, tool := range tools {
			out = append(out, string(tool.ID)+":"+tool.Description+":"+string(tool.InputSchema))
		}
		return strings.Join(out, ",")
	}
	v1 := declare(mcpToolsN(2))
	first := ids(v1.MCPTools())
	if first == "" || ids(v1.MCPTools()) != first {
		t.Fatalf("v1 read twice: %q then %q", first, ids(v1.MCPTools()))
	}
	// The caller's changes stay its own.
	got := v1.MCPTools()
	got[0].Description = "changed by a caller"
	got[0].InputSchema[0] = ' '
	got[0].VisibleTextFields = append(got[0].VisibleTextFields, "title")
	if again := ids(v1.MCPTools()); again != first || len(v1.MCPTools()[0].VisibleTextFields) != 0 {
		t.Fatalf("after a caller changed its copy: %q, want %q", again, first)
	}
	// A new version with a changed description and a third tool.
	v2 := declare(append(mcpToolsN(2), mcpTool(func(it map[string]any) { it["id"] = "examplenotes_more" })))
	if got := v2.MCPTools(); len(got) != 3 || got[2].ID != "examplenotes_more" {
		t.Fatalf("v2: %q", ids(got))
	}
	edited := declare([]map[string]any{mcpTool(func(it map[string]any) { it["description"] = "Find a note by its title, faster." })})
	if got := edited.MCPTools(); len(got) != 1 || got[0].Description != "Find a note by its title, faster." {
		t.Fatalf("edited: %q", ids(got))
	}
	// The same manifest's contribution replaced in place.
	v1.Contributes["mcp_tools"] = v2.Contributes["mcp_tools"]
	if got := v1.MCPTools(); len(got) != 3 {
		t.Fatalf("v1 replaced by v2's declaration: %q", ids(got))
	}
	// None, null and an empty list stay what they were.
	if got := (&Manifest{}).MCPTools(); got != nil {
		t.Fatalf("no declaration: %v", got)
	}
	if got := (&Manifest{Contributes: map[string]json.RawMessage{"mcp_tools": json.RawMessage(`[]`)}}).MCPTools(); got == nil || len(got) != 0 {
		t.Fatalf("an empty declaration: %#v", got)
	}
}
