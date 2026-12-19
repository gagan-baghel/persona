package extension

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestModelChannelsManifestValidation(t *testing.T) {
	t.Run("valid dynamic multi-protocol channel with credential slot", func(t *testing.T) {
		raw := `{
			"manifest_version": 1,
			"id": "example-gateway",
			"name": "Example Gateway",
			"version": "1.0.0",
			"engines": {"extension_protocol": 1},
			"runtime": {"command": {"linux-amd64": "bin/gw"}},
			"contributes": {
				"model_channels": [{
					"id": "main-gw",
					"name": "Main Gateway",
					"description": "Multi-protocol live gateway",
					"dynamic": true,
					"default_channel_name": "main_gw",
					"protocols": ["anthropic_messages", "openai_responses", "gemini_native"],
					"supports_direct_api": true,
					"credential": {
						"mode": "hub_managed",
						"required": true,
						"auth": "api_key",
						"allow_reference": true,
						"key_hint": "Enter an API key managed by the hub."
					},
					"config_keys": ["gateway_url", "gateway_ca_pem"],
					"adopt_launchers": ["legacy_gw", "legacy_gw_api"]
				}]
			}
		}`
		m, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		items := m.ModelChannels()
		if len(items) != 1 {
			t.Fatalf("ModelChannels = %d, want 1", len(items))
		}
		if items[0].ID != "main-gw" || !items[0].Dynamic || !items[0].SupportsDirectAPI {
			t.Fatalf("unexpected item: %+v", items[0])
		}
		if items[0].Credential == nil || items[0].Credential.Mode != wire.ModelChannelCredentialModeHubManaged {
			t.Fatalf("unexpected credential slot: %+v", items[0].Credential)
		}
		if catalogItemTypes["model_channels"] == nil {
			t.Fatal("model_channels missing from catalogItemTypes")
		}
		if Points["channel"].Namespace != "channel" || Points["model_channels"].Namespace != "model_channel" {
			t.Fatalf("channel and model_channels namespaces must stay distinct")
		}
	})

	t.Run("valid static model channel and providers backward compatibility", func(t *testing.T) {
		raw := `{
			"manifest_version": 1,
			"id": "example-static",
			"name": "Example Static",
			"version": "1.0.0",
			"contributes": {
				"providers": [{
					"id": "legacy-provider",
					"name": "Legacy Provider",
					"kind": "launcher",
					"base_url": "https://legacy.example.com"
				}],
				"model_channels": [{
					"id": "static-gw",
					"name": "Static Gateway",
					"protocols": ["anthropic_messages", "gemini_native"],
					"supports_direct_api": true,
					"base_url": "https://gw.example.com",
					"endpoints": [
						{"protocol": "anthropic_messages", "api": true},
						{"protocol": "gemini_native", "base_url": "https://gemini.example.com"}
					],
					"models": [{"id": "claude-opus-5-5", "name": "Claude Opus 5.5"}]
				}]
			}
		}`
		m, err := Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(m.Providers()) != 1 || len(m.ModelChannels()) != 1 {
			t.Fatalf("providers=%d model_channels=%d, want 1 each", len(m.Providers()), len(m.ModelChannels()))
		}
	})

	invalidCases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "dynamic without RPC runtime",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","dynamic":true,"protocols":["anthropic_messages"]}]}}`,
			want: "speaks the protocol",
		},
		{
			name: "static without base_url",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["anthropic_messages"]}]}}`,
			want: "requires base_url",
		},
		{
			name: "base_url with userinfo rejected",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["anthropic_messages"],"base_url":"https://user:pass@gw.example.com"}]}}`,
			want: "base_url",
		},
		{
			name: "direct api on gemini_native rejected",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["gemini_native"],"base_url":"https://gw.example.com","endpoints":[{"protocol":"gemini_native","api":true}]}]}}`,
			want: "direct api is not supported",
		},
		{
			name: "secret value smuggled into credential slot rejected",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["anthropic_messages"],"base_url":"https://gw.example.com","credential":{"mode":"hub_managed","api_key":"sk-leak"}}]}}`,
			want: "unknown field",
		},
		{
			name: "credential mode none cannot be required",
			raw:  `{"manifest_version":1,"id":"x","name":"X","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["anthropic_messages"],"base_url":"https://gw.example.com","credential":{"mode":"none","required":true}}]}}`,
			want: "credential.required",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestModelChannelsMarketSigFieldsCheck(t *testing.T) {
	good := json.RawMessage(`{"extensions":[{"id":"ex","manifest":{"manifest_version":1,"id":"ex","name":"Ex","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","name":"GW","protocols":["anthropic_messages"],"base_url":"https://gw.example.com"}]}}}]}`)
	if err := catalogFields(good, catalogIndexType); err != nil {
		t.Fatalf("catalogFields(good): %v", err)
	}
	caseFolded := json.RawMessage(`{"extensions":[{"id":"ex","manifest":{"manifest_version":1,"id":"ex","name":"Ex","version":"1.0.0","contributes":{"model_channels":[{"id":"gw","NAME":"GW","protocols":["anthropic_messages"],"base_url":"https://gw.example.com"}]}}}]}`)
	if err := catalogFields(caseFolded, catalogIndexType); err == nil {
		t.Fatal("expected case-folded field NAME in model_channels to be rejected by catalogFields")
	}
}
