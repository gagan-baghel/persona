package extmgr

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/cliport"
	"github.com/nwverse/persona/server/internal/cliwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/toolfold"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func schemaPropertySet(t *testing.T, where string, raw json.RawMessage) map[string]bool {
	t.Helper()
	var doc struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("%s: unmarshal input_schema: %v", where, err)
	}
	props := make(map[string]bool, len(doc.Properties))
	for k := range doc.Properties {
		props[k] = true
	}
	return props
}

// TestVisibleWriteContractAllPromptToolsClassified enforces at CI time that every built-in MCP tool
// in prompts.ToolNames() has an explicit visiblewrite policy, every human_external tool names only
// real properties from its input_schema, and no high-sensitivity tool is classified as read_only.
func TestVisibleWriteContractAllPromptToolsClassified(t *testing.T) {
	names := prompts.ToolNames()
	if len(names) == 0 {
		t.Fatal("prompts.ToolNames() returned empty list")
	}
	for _, name := range names {
		pol, ok := visiblewrite.LookupBuiltin(name)
		if !ok {
			t.Errorf("prompts tool %q has no explicit visiblewrite.LookupBuiltin policy", name)
			continue
		}
		if !pol.Valid() {
			t.Errorf("prompts tool %q has invalid visiblewrite policy: %+v", name, pol)
			continue
		}
		if pol.Audience() == visiblewrite.AudienceHumanExternal {
			fields := pol.VisibleTextFields()
			if len(fields) == 0 {
				t.Errorf("human_external prompts tool %q must declare non-empty VisibleTextFields", name)
				continue
			}
			toolDef := prompts.Tool(name)
			props := schemaPropertySet(t, "prompts.Tool("+name+")", toolDef.InputSchema)
			for _, fp := range fields {
				if !connectorwire.ValidVisibleFieldPath(fp) {
					t.Errorf("prompts tool %q has invalid visible text field path %q", name, fp)
					continue
				}
				root := connectorwire.VisibleFieldRoot(fp)
				if !props[root] {
					t.Errorf("prompts tool %q visible text field %q references root %q absent from input_schema.properties", name, fp, root)
				}
			}
		}
	}

	for name := range toolfold.HighSensitivityTools {
		pol, ok := visiblewrite.LookupBuiltin(name)
		if !ok {
			t.Errorf("high-sensitivity tool %q has no explicit visiblewrite.LookupBuiltin policy", name)
			continue
		}
		if pol.Audience() == visiblewrite.AudienceReadOnly {
			t.Errorf("high-sensitivity tool %q must never be classified as AudienceReadOnly", name)
		}
	}
}

// TestVisibleWriteContractBuiltinExtensionManifests enforces that every built-in extension mcp_tools
// declaration carries an explicit closed audience, never marks a write tool read_only, and declares
// valid visible_text_fields backed by input_schema.properties whenever audience is human_external.
func TestVisibleWriteContractBuiltinExtensionManifests(t *testing.T) {
	matches, err := filepath.Glob(filepath.Join("..", "..", "extensions", "*", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("no built-in extension manifests found under server/extensions/*/manifest.json")
	}

	totalTools := 0
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		if err := wire.ValidateJSON("Manifest", raw); err != nil {
			t.Errorf("%s failed schema validation: %v", path, err)
		}
		m, err := extension.Parse(raw)
		if err != nil {
			t.Errorf("%s failed extension.Parse: %v", path, err)
			continue
		}
		for _, tool := range m.MCPTools() {
			totalTools++
			id := string(tool.ID)
			if tool.Audience == "" {
				t.Errorf("%s mcp_tools[%s]: missing explicit audience", path, id)
				continue
			}
			aud, ok := visiblewrite.ParseAudience(tool.Audience)
			if !ok {
				t.Errorf("%s mcp_tools[%s]: invalid audience %q", path, id, tool.Audience)
				continue
			}
			if tool.Access == wire.MCPToolAccessWrite && aud == visiblewrite.AudienceReadOnly {
				t.Errorf("%s mcp_tools[%s]: write tool must not declare audience read_only", path, id)
			}
			if aud == visiblewrite.AudienceHumanExternal {
				if len(tool.VisibleTextFields) == 0 {
					t.Errorf("%s mcp_tools[%s]: human_external tool must declare non-empty visible_text_fields", path, id)
					continue
				}
				props := schemaPropertySet(t, path+":"+id, json.RawMessage(tool.InputSchema))
				for _, fp := range tool.VisibleTextFields {
					root := connectorwire.VisibleFieldRoot(fp)
					if !props[root] {
						t.Errorf("%s mcp_tools[%s]: visible_text_fields %q references root %q absent from input_schema.properties", path, id, fp, root)
					}
				}
			}
		}
	}
	if totalTools == 0 {
		t.Fatal("expected at least one built-in extension mcp_tools entry")
	}
}

// TestVisibleWriteContractBuiltinConnectors enforces that every built-in connector manifest passes
// connector.Check, declares an explicit non-read_only VisibleWritePolicy for every Actions() write
// tool with valid schema-backed visible_text_fields, and registers connector-owned metadata
// (GitHub autolinks, larkcli handle prefixes).
func TestVisibleWriteContractBuiltinConnectors(t *testing.T) {
	var connectors []connector.Connector

	if _, ok := builtinext.LookupProgram("github"); ok {
		gh := signedInGitHub(t)
		connectors = append(connectors, gh)
		if !slices.Contains(gh.Manifest().Autolinks, "#") {
			t.Errorf("github connector manifest must declare \"#\" in Autolinks, got %v", gh.Manifest().Autolinks)
		}
	}
	if _, ok := builtinext.LookupProgram("mail"); ok {
		connectors = append(connectors, mailFixture{h: &Manager{mail: testMail(t)}})
	}
	if _, ok := builtinext.LookupProgram("imessage"); ok {
		connectors = append(connectors, newTestIMessage(t))
	}
	if cliport.InBuild() {
		lc := cliport.NewConnector(cliwire.Config{})
		connectors = append(connectors, lc)
		if len(lc.Manifest().HandlePrefixes) == 0 {
			t.Errorf("larkcli connector manifest must declare non-empty connector-owned HandlePrefixes")
		}
	}

	if len(connectors) == 0 {
		t.Skip("no built-in connectors linked in this build")
	}

	for _, c := range connectors {
		if err := connector.Check(c); err != nil {
			t.Errorf("connector %s failed connector.Check: %v", c.ID(), err)
		}
		actConn, ok := connector.As[connector.Actions](c)
		if !ok {
			continue
		}
		m := c.Manifest()
		for _, act := range actConn.Actions() {
			pol, found := m.VisibleWritePolicyFor(act.Name)
			if !found {
				t.Errorf("connector %s action %q lacks explicit Manifest().VisibleWrites entry", c.ID(), act.Name)
				continue
			}
			aud, ok := visiblewrite.ParseAudience(pol.Audience)
			if !ok {
				t.Errorf("connector %s action %q has invalid audience %q", c.ID(), act.Name, pol.Audience)
				continue
			}
			if aud == visiblewrite.AudienceReadOnly {
				t.Errorf("connector %s write action %q must not be classified as read_only", c.ID(), act.Name)
			}
			if aud == visiblewrite.AudienceHumanExternal {
				if len(pol.VisibleTextFields) == 0 {
					t.Errorf("connector %s human_external action %q must declare non-empty VisibleTextFields", c.ID(), act.Name)
					continue
				}
				props := schemaPropertySet(t, c.ID()+":"+act.Name, act.InputSchema)
				for _, fp := range pol.VisibleTextFields {
					root := connectorwire.VisibleFieldRoot(fp)
					if !props[root] {
						t.Errorf("connector %s action %q visible_text_fields %q references root %q absent from InputSchema.properties", c.ID(), act.Name, fp, root)
					}
				}
			}
		}
	}
}

// TestVisibleWriteContractPhoneTools enforces that every confirmed or foreground built-in phone tool
// declared in internal/hub/hub.go (phoneConfirmedTools, phoneOnScreenTools) plus phone_notify has an
// explicit visiblewrite.LookupBuiltin classification, and no confirmed/write phone tool is read_only.
// It inspects hub.go via go/parser so internal/hub stays uncoupled from extmgr and untouched under
// the hub root-size ratchet.
func TestVisibleWriteContractPhoneTools(t *testing.T) {
	hubPath := filepath.Join("..", "hub", "hub.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, hubPath, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", hubPath, err)
	}
	extractMapKeys := func(varName string) []string {
		var keys []string
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || len(vs.Names) != 1 || vs.Names[0].Name != varName || len(vs.Values) != 1 {
					continue
				}
				lit, ok := vs.Values[0].(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, elt := range lit.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					bl, ok := kv.Key.(*ast.BasicLit)
					if !ok || bl.Kind != token.STRING {
						continue
					}
					unquoted, err := strconv.Unquote(bl.Value)
					if err != nil {
						t.Fatalf("unquote %s key %s: %v", varName, bl.Value, err)
					}
					keys = append(keys, unquoted)
				}
			}
		}
		return keys
	}

	confirmed := extractMapKeys("phoneConfirmedTools")
	if len(confirmed) == 0 {
		t.Fatalf("failed to find phoneConfirmedTools entries in %s", hubPath)
	}
	for _, name := range confirmed {
		pol, ok := visiblewrite.LookupBuiltin(name)
		if !ok {
			t.Errorf("phoneConfirmedTools entry %q lacks explicit visiblewrite.LookupBuiltin policy", name)
			continue
		}
		if !pol.Valid() {
			t.Errorf("phoneConfirmedTools entry %q has invalid visiblewrite policy", name)
			continue
		}
		if pol.Audience() == visiblewrite.AudienceReadOnly {
			t.Errorf("phoneConfirmedTools entry %q must never be classified as AudienceReadOnly", name)
		}
	}

	onScreen := extractMapKeys("phoneOnScreenTools")
	if len(onScreen) == 0 {
		t.Fatalf("failed to find phoneOnScreenTools entries in %s", hubPath)
	}
	for _, name := range onScreen {
		if pol, ok := visiblewrite.LookupBuiltin(name); !ok || !pol.Valid() {
			t.Errorf("phoneOnScreenTools entry %q lacks explicit valid visiblewrite policy", name)
		}
	}

	for _, name := range []string{"phone_notify", "phone_clipboard_set"} {
		pol, ok := visiblewrite.LookupBuiltin(name)
		if !ok || !pol.Valid() || pol.Audience() == visiblewrite.AudienceReadOnly {
			t.Errorf("phone write tool %q must have non-read_only explicit visiblewrite policy: ok=%v pol=%+v", name, ok, pol)
		}
	}

	compose, ok := visiblewrite.LookupBuiltin("phone_messages_compose")
	if !ok || compose.Audience() != visiblewrite.AudienceHumanExternal || len(compose.VisibleTextFields()) == 0 {
		t.Fatalf("phone_messages_compose must be AudienceHumanExternal with visible text fields, got ok=%v pol=%+v", ok, compose)
	}
}
