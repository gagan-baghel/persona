package extension

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

// The code_intelligence point (docs/extensions/extensions.md "Code intelligence for the file viewer"): an id, an
// optional name, capabilities from a closed set each once, and optional language ids. It needs the program to speak
// the protocol.
func TestCodeIntelligencePoint(t *testing.T) {
	rpc := func(items []any) []byte {
		return with(t, func(m map[string]any) {
			m["runtime"] = map[string]any{"command": "bin/x", "rpc": "stdio"}
			m["contributes"] = map[string]any{"code_intelligence": items}
		})
	}
	m, err := Parse(rpc([]any{
		map[string]any{"id": "lsp", "name": "Code navigation (LSP)",
			"capabilities": []any{"definition", "implementation", "references", "hover", "symbols"}},
		map[string]any{"id": "jetbrains", "capabilities": []any{"definition", "workspace_symbols", "call_hierarchy"},
			"languages": []any{"go", "c++", "typescript"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Items("code_intelligence"); strings.Join(got, ",") != "lsp,jetbrains" {
		t.Fatalf("items %v", got)
	}
	items := m.CodeIntelligences()
	if len(items) != 2 || items[0].ID != "lsp" || len(items[0].Capabilities) != 5 ||
		items[1].Capabilities[2] != wire.CodeIntelCapabilityCallHierarchy || items[1].Languages[1] != "c++" {
		t.Fatalf("CodeIntelligences %+v", items)
	}
	p := Points["code_intelligence"]
	if p.Version != 1 || p.Namespace != "code_intel" || !p.NeedsRPC || p.NeedsHTTP {
		t.Fatalf("%+v", p)
	}
	if PointVersions()["code_intelligence"] != 1 {
		t.Fatal("the point's version goes to the programs")
	}

	caps := []any{"definition"}
	for name, items := range map[string][]any{
		"an empty list":       {},
		"a bad id":            {map[string]any{"id": "Bad ID", "capabilities": caps}},
		"an id too long":      {map[string]any{"id": strings.Repeat("a", 65), "capabilities": caps}},
		"no id":               {map[string]any{"capabilities": caps}},
		"an id twice":         {map[string]any{"id": "lsp", "capabilities": caps}, map[string]any{"id": "lsp", "capabilities": caps}},
		"another field":       {map[string]any{"id": "lsp", "capabilities": caps, "extra": true}},
		"a blank name":        {map[string]any{"id": "lsp", "name": "  ", "capabilities": caps}},
		"a name too long":     {map[string]any{"id": "lsp", "name": strings.Repeat("n", 81), "capabilities": caps}},
		"no capabilities":     {map[string]any{"id": "lsp"}},
		"empty capabilities":  {map[string]any{"id": "lsp", "capabilities": []any{}}},
		"unknown capability":  {map[string]any{"id": "lsp", "capabilities": []any{"rename"}}},
		"a capability twice":  {map[string]any{"id": "lsp", "capabilities": []any{"hover", "hover"}}},
		"empty languages":     {map[string]any{"id": "lsp", "capabilities": caps, "languages": []any{}}},
		"a bad language":      {map[string]any{"id": "lsp", "capabilities": caps, "languages": []any{"Go"}}},
		"a language twice":    {map[string]any{"id": "lsp", "capabilities": caps, "languages": []any{"go", "go"}}},
		"a language not text": {map[string]any{"id": "lsp", "capabilities": caps, "languages": []any{3}}},
	} {
		if _, err := Parse(rpc(items)); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	// It needs the program to speak the protocol: the manager calls code_intel.* on it.
	if _, err := Parse(with(t, func(m map[string]any) {
		m["runtime"] = map[string]any{"command": "bin/x", "rpc": "none"}
		m["contributes"] = map[string]any{"code_intelligence": []any{map[string]any{"id": "lsp", "capabilities": caps}}}
	})); err == nil || !strings.Contains(err.Error(), "code_intelligence") {
		t.Fatalf("code_intelligence without rpc: %v", err)
	}
}
