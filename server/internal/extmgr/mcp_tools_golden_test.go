package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// golden compares got with testdata/prompts/<name>.golden (UPDATE_GOLDEN=1 writes it; docs/assistant/prompts.md).
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "prompts", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (UPDATE_GOLDEN=1 writes it)", name, err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}

// The MCP tools of the manager's the hub offers (hubConnectorTools: the connectors', Cua's, ego's and the
// subscriptions'), as they go over the wire (the golden is indented for reading). The hub lists them with its own (its mcp_tools goldens):
// tools for every agent, assistant_tools after the assistant's own.
func TestGoldenConnectorTools(t *testing.T) {
	h := newTestManager(t)
	show := func(assistant bool) string {
		raw, _ := json.Marshal(map[string]any{"assistant": assistant})
		out, err := testHubCall(context.Background(), h, hubConnectorTools, raw)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		var wire struct {
			Tools          []proto.Tool `json:"tools"`
			AssistantTools []proto.Tool `json:"assistant_tools"`
		}
		if err := json.Unmarshal(b, &wire); err != nil {
			t.Fatal(err)
		}
		assertNoEmptyToolEnums(t, append(wire.Tools, wire.AssistantTools...))
		return string(b) + "\n"
	}
	h.mail = testMail(t) // Tools() reads nothing from the service
	// Subscriptions run in every manager: their tools are the assistant's (subscription_tools.go).
	h.subs = subscriptions.New(subscriptions.Options{Store: subscriptions.NewMemStore(), Connectors: subscriptionConnectors{h}})
	register := func() { // the connectors as the manager registers them (mail's and Feishu's tools come from them)
		h.connectors = connector.NewRegistry(nil)
		h.registerConnectors()
	}
	register()
	golden(t, "connector_tools.assistant", show(true))
	golden(t, "connector_tools.agent", show(false))
	if _, ok := builtinext.LookupProgram("github"); ok {
		if err := h.addConnector(signedInGitHub(t)); err != nil {
			t.Fatal(err)
		}
		golden(t, "connector_tools.assistant_with_github", show(true))
		golden(t, "connector_tools.agent", show(false))
	}
	// With iMessage handed to Persona (the switch is on by default): its read tools too.
	register()
	if err := h.addConnector(newTestIMessage(t)); err != nil {
		t.Fatal(err)
	}
	golden(t, "connector_tools.assistant_with_imessage", show(true))
	golden(t, "connector_tools.agent", show(false))
	// While a meeting provider can join meetings: the assistant's meeting tools too (meetings_tools.go).
	if botport.Available(h.modules()) {
		register()
		installFakeMeetingService(h).provider = routeProvider{start: time.Now().Add(26 * time.Hour).Truncate(time.Second)}
		golden(t, "connector_tools.assistant_with_meetings", show(true))
		golden(t, "connector_tools.agent", show(false))
	}
}

// TestMailSendLocalizesAcrossLanguages pins byte-for-byte parity between the bundled Mail extension's
// mail_send catalog entry (compacted as on the JSON-RPC wire) and the host prompt template so
// prompts.LocalizeTool recognizes and localizes mail_send for every language.
func TestMailSendLocalizesAcrossLanguages(t *testing.T) {
	var mailSend *prompts.MCPTool
	for _, tl := range testMail(t).Tools() {
		if tl.Name == "mail_send" {
			var compact bytes.Buffer
			if err := json.Compact(&compact, tl.InputSchema); err != nil {
				t.Fatalf("compact mail_send schema: %v", err)
			}
			mailSend = &prompts.MCPTool{
				Name:        tl.Name,
				Description: tl.Description,
				InputSchema: compact.Bytes(),
			}
			break
		}
	}
	if mailSend == nil {
		t.Fatal("mail_send missing from bundled Mail extension tools")
	}
	for _, lang := range []string{"en", "ja"} {
		want := prompts.Tool("mail_send", lang)
		got := prompts.LocalizeTool(*mailSend, lang)
		if got.Description != want.Description || string(got.InputSchema) != string(want.InputSchema) {
			t.Fatalf("mail_send did not localize for %s: host template and Mail tools.json drifted", lang)
		}
	}
}

func assertNoEmptyToolEnums(t *testing.T, tools []proto.Tool) {
	t.Helper()
	var walk func(node any, path string)
	walk = func(node any, path string) {
		obj, ok := node.(map[string]any)
		if !ok {
			return
		}
		if raw, has := obj["enum"]; has {
			vals, ok := raw.([]any)
			if !ok || len(vals) == 0 {
				t.Errorf("%s.enum must be a non-empty array, got %#v", path, raw)
			}
			for _, v := range vals {
				if s, ok := v.(string); ok && s == "" {
					t.Errorf(`%s.enum contains an empty string ""`, path)
				}
			}
		}
		for k, v := range obj {
			switch k {
			case "enum":
				continue
			case "properties", "$defs", "definitions", "patternProperties":
				if m, ok := v.(map[string]any); ok {
					for ck, cv := range m {
						walk(cv, path+"."+k+"."+ck)
					}
				}
			default:
				switch x := v.(type) {
				case map[string]any:
					walk(x, path+"."+k)
				case []any:
					for _, item := range x {
						walk(item, path+"."+k+"[]")
					}
				}
			}
		}
	}
	for _, tl := range tools {
		if len(tl.InputSchema) == 0 {
			continue
		}
		var schema any
		if err := json.Unmarshal(tl.InputSchema, &schema); err != nil {
			t.Fatalf("%s: invalid input_schema: %v", tl.Name, err)
		}
		walk(schema, tl.Name)
	}
}
