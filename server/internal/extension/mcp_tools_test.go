package extension

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/i18n"
)

// mcpTool is a valid tool of example-notes (its prefix is examplenotes_), changed by change.
func mcpTool(change func(it map[string]any)) map[string]any {
	it := map[string]any{
		"id":          "examplenotes_find",
		"description": "Find a note by its title.",
		"access":      "read",
		"input_schema": map[string]any{
			"type":       "object",
			"properties": map[string]any{"title": map[string]any{"type": "string"}},
		},
	}
	if change != nil {
		change(it)
	}
	return it
}

// mcpToolsN is n distinct valid tools of example-notes.
func mcpToolsN(n int) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("examplenotes_t%d", i)
		out = append(out, mcpTool(func(it map[string]any) { it["id"] = name }))
	}
	return out
}

// mcpToolsManifest builds a minimal installable manifest with id and the given mcp_tools; mutate adjusts the base
// map (for example to drop the runtime or change the id).
func mcpToolsManifest(t *testing.T, id string, tools []map[string]any, mutate func(m map[string]any)) []byte {
	t.Helper()
	m := map[string]any{
		"manifest_version":  1,
		"id":                id,
		"name":              "Example Notes",
		"version":           "1.0.0",
		"engines":           map[string]any{"extension_protocol": 1},
		"runtime":           map[string]any{"command": "bin/notes"},
		"activation_events": []string{"on_call"},
		"contributes":       map[string]any{"mcp_tools": tools},
	}
	if mutate != nil {
		mutate(m)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestMCPToolPoints(t *testing.T) {
	if p := Points["mcp_tools"]; p.Name != "mcp_tools" || p.Namespace != "mcp_tools" || p.Version != 1 || !p.NeedsRPC || p.NeedsHTTP {
		t.Fatalf("mcp_tools point: %+v", p)
	}
	raw := mcpToolsManifest(t, "example-notes", []map[string]any{
		mcpTool(nil),
		mcpTool(func(it map[string]any) {
			it["id"], it["access"], it["agents"] = "examplenotes_save", "write", true
		}),
	}, nil)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	tools := m.MCPTools()
	if len(tools) != 2 {
		t.Fatalf("want 2 tools, got %d: %+v", len(tools), tools)
	}
	if string(tools[0].ID) != "examplenotes_find" || tools[0].Access != wire.MCPToolAccessRead || tools[0].Agents {
		t.Fatalf("tool 0: %+v", tools[0])
	}
	if string(tools[1].ID) != "examplenotes_save" || tools[1].Access != wire.MCPToolAccessWrite || !tools[1].Agents {
		t.Fatalf("tool 1: %+v", tools[1])
	}
	if !json.Valid([]byte(tools[0].InputSchema)) || !strings.Contains(string(tools[0].InputSchema), `"title"`) {
		t.Errorf("input_schema as written: %s", tools[0].InputSchema)
	}
	if got := m.Contributions(); !slices.Equal(got["mcp_tools"], []string{"examplenotes_find", "examplenotes_save"}) {
		t.Fatalf("contributions: %+v", got)
	}
	if MCPToolPrefix("example-notes") != "examplenotes_" || MCPToolPrefix("my_ext") != "my_ext_" {
		t.Error("prefix")
	}
	if (&Manifest{}).MCPTools() != nil {
		t.Error("no contribution")
	}
}

// What a tool may be: the hub's Parse and the SDK's JSON Schema agree on shape; rules that read the rest of the
// manifest or the schema's own JSON are hub-only (the input_schema is an opaque named type by design).
func TestMCPToolRefusals(t *testing.T) {
	one := func(change func(it map[string]any)) []map[string]any { return []map[string]any{mcpTool(change)} }
	for _, c := range []struct {
		name     string
		id       string
		tools    []map[string]any
		mutate   func(m map[string]any)
		hubOK    bool
		schemaOK bool
		wantErr  string // a substring the hub error must carry when hubOK is false
	}{
		{"plain", "example-notes", one(nil), nil, true, true, ""},
		{"a read tool for Agents", "example-notes", one(func(it map[string]any) { it["agents"] = true }), nil, true, true, ""},
		{"a write tool", "example-notes", one(func(it map[string]any) { it["id"], it["access"] = "examplenotes_save", "write" }), nil, true, true, ""},
		{"a write tool with human_external audience and valid visible_text_fields", "example-notes", one(func(it map[string]any) {
			it["id"], it["access"], it["audience"], it["visible_text_fields"] = "examplenotes_save", "write", "human_external", []any{"title"}
		}), nil, true, true, ""},
		{"a read tool with read_only audience", "example-notes", one(func(it map[string]any) { it["audience"] = "read_only" }), nil, true, true, ""},
		{"invalid audience value", "example-notes", one(func(it map[string]any) { it["audience"] = "public" }), nil, false, false, "audience must be"},
		{"write tool with read_only audience refused", "example-notes", one(func(it map[string]any) {
			it["id"], it["access"], it["audience"] = "examplenotes_save", "write", "read_only"
		}), nil, false, true, "cannot declare audience read_only"},
		{"read_only tool with visible_text_fields refused", "example-notes", one(func(it map[string]any) {
			it["audience"], it["visible_text_fields"] = "read_only", []any{"title"}
		}), nil, false, true, "read_only tool cannot declare visible_text_fields"},
		{"human_external visible_text_fields absent from input_schema refused", "example-notes", one(func(it map[string]any) {
			it["id"], it["access"], it["audience"], it["visible_text_fields"] = "examplenotes_save", "write", "human_external", []any{"missing_field"}
		}), nil, false, true, "absent from input_schema.properties"},
		{"omitted audience write tool visible_text_fields absent from input_schema refused", "example-notes", one(func(it map[string]any) {
			it["id"], it["access"], it["visible_text_fields"] = "examplenotes_save", "write", []any{"missing_field"}
		}), nil, false, true, "absent from input_schema.properties"},
		{"invalid visible_text_fields path syntax refused", "example-notes", one(func(it map[string]any) {
			it["id"], it["access"], it["audience"], it["visible_text_fields"] = "examplenotes_save", "write", "human_external", []any{"title[0]"}
		}), nil, false, false, "invalid field path"},
		{"a 64-character name", "example-notes", one(func(it map[string]any) { it["id"] = "examplenotes_" + strings.Repeat("a", 51) }), nil, true, true, ""},
		{"a 2000-character description", "example-notes", one(func(it map[string]any) { it["description"] = strings.Repeat("找", 2000) }), nil, true, true, ""},
		{"16 tools accepted", "example-notes", mcpToolsN(16), nil, true, true, ""},

		{"a 65-character name", "example-notes", one(func(it map[string]any) { it["id"] = "examplenotes_" + strings.Repeat("a", 52) }), nil, false, false, "a-z0-9_"},
		{"an upper-case name", "example-notes", one(func(it map[string]any) { it["id"] = "examplenotes_Find" }), nil, false, false, "a-z0-9_"},
		{"a name with -", "example-notes", one(func(it map[string]any) { it["id"] = "examplenotes-find" }), nil, false, false, "a-z0-9_"},
		{"no description", "example-notes", one(func(it map[string]any) { delete(it, "description") }), nil, false, false, "description"},
		{"a 2001-character description", "example-notes", one(func(it map[string]any) { it["description"] = strings.Repeat("a", 2001) }), nil, false, false, "description"},
		{"no access", "example-notes", one(func(it map[string]any) { delete(it, "access") }), nil, false, false, "access"},
		{"access admin", "example-notes", one(func(it map[string]any) { it["access"] = "admin" }), nil, false, false, "access is read, write or mixed"},
		{"no input_schema", "example-notes", one(func(it map[string]any) { delete(it, "input_schema") }), nil, false, false, "input_schema"},
		{"an unknown output_schema field", "example-notes", one(func(it map[string]any) { it["output_schema"] = map[string]any{"type": "object"} }), nil, false, false, `unknown field "output_schema"`},
		{"no tools", "example-notes", []map[string]any{}, nil, false, false, "empty"},
		{"17 tools refused", "example-notes", mcpToolsN(17), nil, false, false, "at most 16"},

		{"a name without the prefix", "example-notes", one(func(it map[string]any) { it["id"] = "notes_find" }), nil, false, true, "examplenotes_"},
		{"another extension's prefix", "example-notes", one(func(it map[string]any) { it["id"] = "othernotes_find" }), nil, false, true, "extension prefix"},
		{"the prefix alone", "example-notes", one(func(it map[string]any) { it["id"] = "examplenotes_" }), nil, false, true, "at least one more character"},
		{"a blank description", "example-notes", one(func(it map[string]any) { it["description"] = "  " }), nil, false, true, "description of 1 to"},
		{"input_schema type array", "example-notes", one(func(it map[string]any) { it["input_schema"] = map[string]any{"type": "array"} }), nil, false, true, "type object"},
		{"input_schema without a type", "example-notes", one(func(it map[string]any) { it["input_schema"] = map[string]any{"properties": map[string]any{}} }), nil, false, true, "type object"},
		{"input_schema that is a list", "example-notes", one(func(it map[string]any) { it["input_schema"] = []any{} }), nil, false, true, "type object"},
		{"an empty string in an enum", "example-notes", one(func(it map[string]any) {
			it["input_schema"] = map[string]any{"type": "object", "properties": map[string]any{"mode": map[string]any{"type": "string", "enum": []any{"", "recent"}}}}
		}), nil, false, true, "Gemini refuses it"},
		{"an empty enum", "example-notes", one(func(it map[string]any) {
			it["input_schema"] = map[string]any{"type": "object", "properties": map[string]any{"mode": map[string]any{"type": "string", "enum": []any{}}}}
		}), nil, false, true, "Gemini refuses it"},
		{"an input_schema over 16 KB", "example-notes", one(func(it map[string]any) {
			it["input_schema"] = map[string]any{"type": "object", "description": strings.Repeat("a", mcpToolSchemaMost)}
		}), nil, false, true, "larger than 16 KB"},
		{"a name twice", "example-notes", []map[string]any{mcpTool(nil), mcpTool(nil)}, nil, false, true, "twice"},
	} {
		t.Run(c.name, func(t *testing.T) {
			raw := mcpToolsManifest(t, c.id, c.tools, c.mutate)
			_, hubErr := Parse(raw)
			if (hubErr == nil) != c.hubOK {
				t.Errorf("hub: want valid=%v, got %v", c.hubOK, hubErr)
			}
			schemaErr := wire.ValidateJSON("Manifest", raw)
			if (schemaErr == nil) != c.schemaOK {
				t.Errorf("schema: want valid=%v, got %v", c.schemaOK, schemaErr)
			}
			if !c.hubOK && c.wantErr != "" && (hubErr == nil || !strings.Contains(hubErr.Error(), c.wantErr)) {
				t.Errorf("hub error want containing %q, got %v", c.wantErr, hubErr)
			}
		})
	}
}

// Declaring mcp_tools without a program that speaks the protocol fails with the point's NeedsRPC message.
func TestMCPToolsNeedAProgram(t *testing.T) {
	raw := mcpToolsManifest(t, "example-notes", []map[string]any{mcpTool(nil)}, func(m map[string]any) {
		delete(m, "runtime")
		delete(m, "activation_events")
	})
	_, err := Parse(raw)
	if err == nil || !strings.Contains(err.Error(), "contributes.mcp_tools needs a runtime that speaks the protocol") {
		t.Fatalf("tools without a program: %v", err)
	}
}

// A name the hub answers to under its current or an older name (compat's tool/legacy tables) is never an extension's,
// whatever the extension is called, as long as it meets the prefix rule.
func TestMCPToolHubNames(t *testing.T) {
	// Pin that the names below really are the legacy-table entries.
	if got := compat.LegacyTool("persona_settings"); got != compat.SettingsTool {
		t.Fatalf("legacy table changed: persona_settings -> %q", got)
	}
	for _, c := range []struct{ id, name string }{
		{"persona", "persona_settings"},         // LegacyTool maps it to the older settings tool name
		{"ask", "ask_persona"},                  // LegacyTool maps it to the older voice tool name
		{compat.MCPServer, compat.SettingsTool}, // Tool/MCPToolIdentity map the older name forward
		{"ask", compat.VoiceTool},               // Tool maps the older name forward
	} {
		raw := mcpToolsManifest(t, c.id, []map[string]any{mcpTool(func(it map[string]any) { it["id"] = c.name })}, nil)
		_, err := Parse(raw)
		if err == nil || !strings.Contains(err.Error(), "is the name of one of the hub's tools") {
			t.Errorf("%s/%s: want the hub-name refusal, got %v", c.id, c.name, err)
		}
	}
}

// Tool descriptions translate through l10n/mcp_tools.<name>.description with the usual language chain.
func TestMCPToolTranslations(t *testing.T) {
	tr, err := ParseTranslation([]byte(`{"mcp_tools": {"examplenotes_find": {"description": "Find a note."}}, "later": {"x": 1}}`))
	if err != nil {
		t.Fatal(err)
	}
	ts := Translations{i18n.En: tr}
	for l, want := range map[i18n.Lang]string{i18n.En: "Find a note.", i18n.Ja: "Find a note.", i18n.ZhHans: "按标题找笔记"} {
		if got := ts.MCPToolDescription(l, "examplenotes_find", "按标题找笔记"); got != want {
			t.Errorf("%s: %q", l, got)
		}
	}
	if got := ts.MCPToolDescription(i18n.En, "examplenotes_save", "保存"); got != "保存" {
		t.Errorf("an untranslated tool: %q", got)
	}
	long := `{"mcp_tools": {"examplenotes_find": {"description": "` + strings.Repeat("a", StringMost+1) + `"}}}`
	if _, err := ParseTranslation([]byte(long)); err == nil ||
		!strings.Contains(err.Error(), "mcp_tools.examplenotes_find.description") {
		t.Errorf("too long: %v", err)
	}
}

// A manifest without mcp_tools digests exactly as before the point existed (the consent field is omitempty and
// empty); the consent slice (mcp_tools_consent_test.go) pins one such digest on origin/main. Declaring tools now
// moves the digest, because the owner agrees to each tool's name, access and Agents flag.
func TestMCPToolsDigestUnchanged(t *testing.T) {
	base, err := Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	digestBefore := Digest(base)
	if Digest(base) != digestBefore {
		t.Fatal("digest is not deterministic")
	}
	withTools, err := Parse(with(t, func(m map[string]any) {
		c := m["contributes"].(map[string]any)
		c["mcp_tools"] = []any{mcpTool(nil)}
	}))
	if err != nil {
		t.Fatal(err)
	}
	if Digest(withTools) == digestBefore {
		t.Fatal("the consent slice must include mcp_tools in the digest")
	}
}
