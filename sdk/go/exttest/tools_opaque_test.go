package exttest_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

const toolsManifest = `{"manifest_version":1,"id":"exampletools","name":"Example Tools","version":"1.0.0","engines":{"extension_protocol":1},"runtime":{"command":"bin/exampletools"},"activation_events":["on_startup"],"permissions":{"hub":["machines.read"]},"contributes":{"connectors":[{"id":"exampletools","name":"Example Tools","capabilities":["tools"]}]}}`

func toolsSDKProgram(tools wire.ConnectorTools) *ext.Program {
	return &ext.Program{ID: "exampletools", Version: "1.0.0", Manifest: []byte(toolsManifest), Namespaces: map[string]ext.Handler{
		ext.ConnectorNamespace: ext.Methods{
			"tools.list": ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorTools, error) { return tools, nil }),
		}.For("exampletools"),
	}}
}

// A tools.list input_schema is a JSON Schema document rendered verbatim from the tool
// catalog, so it carries standard JSON-Schema keywords in camelCase (additionalProperties,
// $schema, properties…). The snake_case lint must treat that field as opaque while still
// checking every surrounding protocol key. This is the regression for the imessage E4
// conformance bypass: CheckConnectors must drive the declared tools capability against
// the authored full manifest instead of trimming the capability away.
func TestToolsOpaqueInputSchemaThroughSDKConformance(t *testing.T) {
	schema := json.RawMessage(`{"$schema":"https://json-schema.org/draft/2020-12/schema","type":"object","additionalProperties":false,"properties":{"query":{"type":"string"},"limit":{"type":"integer","minimum":1}},"required":["query"]}`)
	tools := wire.ConnectorTools{Tools: []wire.ConnectorTool{{
		Name:        "exampletools_read",
		Description: "Read something",
		InputSchema: schema,
	}}}
	exttest.CheckConnectors(t, []byte(toolsManifest), exttest.Serve(t, *toolsSDKProgram(tools)))
}

// The opaque exemption is narrow: a camelCase key on the tool envelope itself (a protocol
// field, not inside input_schema) is still refused with the tools.list path in the message.
func TestToolsProtocolEnvelopeKeysRemainStrict(t *testing.T) {
	raw := json.RawMessage(`{"tools":[{"name":"exampletools_read","description":"Read something","input_schema":{"type":"object","additionalProperties":false},"inputSchema":{"type":"object"}}]}`)
	program := toolsSDKProgram(wire.ConnectorTools{})
	program.Namespaces[ext.ConnectorNamespace] = ext.Methods{
		"tools.list": ext.Method(func(context.Context, wire.ConnectorParams) (json.RawMessage, error) { return raw, nil }),
	}.For("exampletools")
	rec := &catalogRecorder{TB: t}
	var refused any
	func() {
		defer func() { refused = recover() }()
		exttest.CheckConnectors(rec, []byte(toolsManifest), exttest.Serve(t, *program))
	}()
	message, ok := refused.(string)
	if !ok || !strings.Contains(message, `connector.tools.list.tools: key "inputSchema" is not snake_case`) {
		t.Fatalf("tools envelope was not refused at the tools path: %v", refused)
	}
	if len(rec.errors) != 0 {
		t.Fatalf("recorder errors: %v", rec.errors)
	}
}

// actions.list shares the ConnectorTools result and the same opaque input_schema field.
func TestActionsOpaqueInputSchemaThroughSDKConformance(t *testing.T) {
	manifest := strings.Replace(toolsManifest, `"capabilities":["tools"]`, `"capabilities":["actions"]`, 1)
	program := &ext.Program{ID: "exampletools", Version: "1.0.0", Manifest: []byte(manifest), Namespaces: map[string]ext.Handler{
		ext.ConnectorNamespace: ext.Methods{
			"actions.list": ext.Method(func(context.Context, wire.ConnectorParams) (wire.ConnectorTools, error) {
				return wire.ConnectorTools{Tools: []wire.ConnectorTool{{
					Name:        "exampletools_send",
					Description: "Send something",
					InputSchema: json.RawMessage(`{"type":"object","additionalProperties":true}`),
				}}}, nil
			}),
		}.For("exampletools"),
	}}
	exttest.CheckConnectors(t, []byte(manifest), exttest.Serve(t, *program))
}
