package webpublishing

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestPublishingSchema(t *testing.T) {
	var manifest struct {
		Contributes struct {
			Tools []wire.MCPToolItem `json:"mcp_tools"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(Manifest, &manifest); err != nil || len(manifest.Contributes.Tools) != 3 {
		t.Fatal("invalid manifest", err)
	}
	tool := manifest.Contributes.Tools[0]
	if len(tool.Description) > 2000 {
		t.Fatalf("web_publish description grew too large (%d bytes)", len(tool.Description))
	}
	for _, want := range []string{
		"window.persona.storage",
		"ready",
		"mode",
		"signIn()",
		"get(",
		"set(",
		"delete(",
		"list(",
		"'mine'",
		"'public-read'",
		"localStorage",
		"IndexedDB",
		"persona-login-badge",
		"URL params",
		"Service Workers",
		"relative",
		"state_list",
		"state_get",
		"state_set",
		"state_delete",
		"'guest-append'",
		"append('guest-append',",
		"canAppend",
		"guest_append",
		"VALUE_TOO_LARGE",
		"RATE_LIMITED",
		"retryAfter",
		"QUOTA_EXCEEDED",
		"GUEST_APPEND_DISABLED",
	} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("web_publish description missing %q", want)
		}
	}

	var schema map[string]any
	if err := json.Unmarshal([]byte(tool.InputSchema), &schema); err != nil {
		t.Fatalf("unmarshal input schema: %v", err)
	}
	props, _ := schema["properties"].(map[string]any)
	for name, rawProp := range props {
		p, _ := rawProp.(map[string]any)
		if _, ok := p["type"]; !ok {
			t.Errorf("web_publish schema property %q missing type", name)
		}
		if rawEnum, hasEnum := p["enum"]; hasEnum {
			vals, ok := rawEnum.([]any)
			if !ok || len(vals) == 0 {
				t.Errorf("web_publish schema property %q has empty enum", name)
			}
			for _, v := range vals {
				if s, ok := v.(string); ok && s == "" {
					t.Errorf("web_publish schema property %q enum contains empty string", name)
				}
			}
		}
	}
}

func TestStrictToolPreparation(test *testing.T) {
	for _, invalid := range []struct {
		name wire.MCPToolName
		args string
	}{
		{publish, `{"html":"a","auto_approve":true}`},
		{publish, `{"action":"state_get","confirm_auto":true}`},
		{publish, `{"action":"guest_append","guest_append":"on"}`},
		{publish, `{"html":"a","source_path":"site"}`},
		{publish, `{"html":"a","suggested_expiry_days":2}`},
		{publish, `{"action":"list"} {}`},
		{comments, `{"id":" "}`},
		{comments, `{"id":"rev","unknown":true}`},
		{shares, `{"unknown":true}`},
	} {
		if _, err := prepare(wire.MCPToolCallParams{Contribution: invalid.name, Args: wire.MCPToolArguments(invalid.args)}); err == nil {
			test.Errorf("%s accepted %s", invalid.name, invalid.args)
		}
	}
	for args, want := range map[string]publishPlan{
		`{"html":"<p>private</p>"}`:                 {Action: "publish"},
		`{"action":"guest_append"}`:                 {Action: "guest_append"},
		`{"action":"guest_append","enabled":false}`: {Action: "guest_append", GuestAppend: "off"},
		`{"action":"guest_append","enabled":true}`:  {Action: "guest_append", GuestAppend: "on"},
	} {
		got, err := prepare(wire.MCPToolCallParams{Contribution: publish, Args: wire.MCPToolArguments(args)})
		if err != nil || got != want {
			test.Errorf("%s: got %+v, %v", args, got, err)
		}
	}
}
