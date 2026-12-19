package extwire_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestExtensionCallsWire(t *testing.T) {
	checkMethodWire[wire.AuthRelayCompleteParams, wire.AuthRelayResult](t, extwire.AuthRelayCompleteMethod, "auth_relay.complete",
		`{"contribution":"relay","url":"https://example.com/authorize"}`,
		`{"status":"manual","app":"Example","reason":"not_signed_in"}`)
	checkMethodWire[wire.SecretsDescribeParams, wire.SecretsDescribeResult](t, extwire.SecretsDescribeMethod, "secrets.describe",
		`{"contribution":"provider","reference":"op://vault/item/field"}`,
		`{"title":"Example item","detail":"Example field"}`)
	checkMethodWire[wire.SecretsResolveParams, wire.SecretsResolveResult](t, extwire.SecretsResolveMethod, "secrets.resolve",
		`{"contribution":"provider","reference":"op://vault/item/field","purpose":{"kind":"agent_run","id":"EXAMPLE_VALUE","machine":"example-machine","session":"example-session"}}`,
		`{"value":"example-value"}`)
	checkMethodWire[wire.SecretStoreParams, wire.SecretStoreResult](t, extwire.SecretStoreMethod, "secrets.store",
		`{"contribution":"provider","phase":"commit","target":{"operation":"create","vault":"vault","title":"Example item","fields":[{"name":"field","type":"STRING"}]},"machine":"example-machine","session":"example-session","key_id":"example-key","sealed":"AAE="}`,
		`{"target":{"operation":"create","vault":"vault","title":"Example item","fields":[{"name":"field","type":"STRING"}]},"vault_name":"Example vault","references":{"field":"op://vault/item/field"}}`)
	checkMethodWire[wire.LarkTenantTokenParams, wire.LarkTenantTokenResult](t, extwire.LarkTokensTenantMethod, "lark_tokens.tenant",
		`{"contribution":"tokens","app_id":"cli_example","domain":"https://open.example.com"}`,
		`{"access_token":"example-token","expires_in":7200}`)
	checkMethodWire[wire.LarkUserTokenParams, wire.LarkUserTokenResult](t, extwire.LarkTokensUserMethod, "lark_tokens.user",
		`{"contribution":"tokens","app_id":"cli_example","domain":"https://open.example.com","grant_type":"authorization_code","code":"example-code","redirect_uri":"https://hub.example.com/callback","code_verifier":"example-verifier"}`,
		`{"access_token":"example-token","expires_in":7200,"refresh_token":"example-refresh","refresh_token_expires_in":604800,"scope":"offline_access","token_type":"Bearer"}`)
	checkMethodWire[wire.LarkEndpointParams, wire.LarkEndpointResult](t, extwire.LarkTokensEndpointMethod, "lark_tokens.endpoint",
		`{"contribution":"tokens","app_id":"cli_example","domain":"https://open.example.com"}`,
		`{"url":"wss://ws.example.com/ws?service_id=1","client_config":{"reconnect_count":-1,"reconnect_interval":120,"reconnect_nonce":30,"ping_interval":120}}`)
	checkMethodWire[wire.UIImageParams, wire.UIImage](t, extwire.UIImageMethod, "ui.image",
		`{"contribution":"camera","ref":"snapshot","width":640,"placement":"nav_page"}`,
		`{"mime":"image/png","data":"AAE=","max_age":10}`)
	checkMethodWire[wire.UIQueryParams, wire.UIQueryResult](t, extwire.UIQueryMethod, "ui.query",
		`{"contribution":"page","query":"list","params":{"ids":[1,2]},"placement":"nav_page","size":"full","ui_version":7,"platform":"ios","viewer_device_id":"dev_001122334455","locale":"en"}`,
		`{"data":[{"id":1,"selected":false}]}`)
	checkMethodWire[wire.SettingsCheckParams, wire.SettingsCheckResult](t, extwire.SettingsCheckMethod, "settings.check",
		`{"config":{"endpoint":"https://example.com"},"secrets":{"example":"EXAMPLE_VALUE"},"proxy":"http://example.com:8080"}`,
		`{"ok":false,"error":"Please check the endpoint"}`)
	checkMethodWire[wire.ShortcutRunParams, wire.ShortcutResult](t, extwire.ShortcutRunMethod, "shortcut.run",
		`{"contribution":"ping","values":{},"ui_version":7,"tz":"Asia/Shanghai","locale":"en","platform":"ios"}`,
		`{"text":"Example result","view":{"title":"Example view","sections":[]}}`)
	checkMethodWire[wire.OffloadJobParams, buswire.None](t, extwire.OffloadCancelMethod, "offload.cancel",
		`{"contribution":"archive","locale":"en","machine":{"id":"example-machine","name":"Example computer","os":"linux","online":true},"job":"job-1"}`,
		`{}`)
	checkMethodWire[wire.MemoryEntriesParams, json.RawMessage](t, extwire.MemoryEntriesMethod, "memory.entries",
		`{"contribution":"library","limit":200,"after":"example-cursor"}`,
		`{"entries":[],"tagged":true,"has_more":true,"after":"next-page","standing_bytes":4096}`)
	checkMethodWire[buswire.None, wire.AuthStatus](t, extwire.AuthStatusMethod, "auth.status",
		`{}`, `{"state":"signed_in","account":"me@example.com","message":"Signed in","expires_at":"2030-01-02T03:04:05Z"}`)
	checkMethodWire[wire.AuthStepParams, wire.AuthPrompt](t, extwire.AuthStepMethod, "auth.step",
		`{"step":"","callback_url":"http://127.0.0.1:43210/callback"}`,
		`{"step":"oauth","kind":"loopback_oauth","url":"https://accounts.example.com/authorize","state":"csrf-state"}`)
	checkMethodWire[buswire.None, wire.AuthStatus](t, extwire.AuthLogoutMethod, "auth.logout",
		`{}`, `{"state":"signed_out"}`)
	checkMethodWire[extwire.UIPageSessionParams, buswire.None](t, extwire.UIPageDisposeMethod, "ui.page.dispose",
		`{"session":"page-1"}`, `{}`)
	checkMethodWire[extwire.UIPageSessionParams, buswire.None](t, extwire.UIPageSuspendMethod, "ui.page.suspend",
		`{"session":"page-1"}`, `{}`)
	checkMethodWire[buswire.None, extwire.UIPageSupportedResult](t, extwire.UIPageSupportedMethod, "ui.page.supported",
		`{}`, `{"contributions":["overview","detail"]}`)
	checkMethodWire[extwire.AssistantCredentialsParams, extwire.AssistantCredentialsResult](t, extwire.AssistantCredentialsMethod, "assistant.credentials",
		`{"contribution":"provider"}`, `{"env":{"EXAMPLE_REGION":"example","EXAMPLE_USER":"me@example.com"}}`)
	checkMethodWire[extwire.AssistantSummaryParams, extwire.AssistantSummaryResult](t, extwire.AssistantSummaryMethod, "assistant.summary",
		`{"contribution":"provider","summary":"Title \u0026 details\nNext line"}`, `{"summary":"Rewritten title"}`)
	checkMethodWire[extwire.ProviderModelsParams, extwire.ProviderModelsResult](t, extwire.ProviderModelsMethod, "provider.models",
		`{"contribution":"provider"}`, `{"models":[{"id":"model-1","name":"Example Model"},{"id":"model-2"}]}`)
	checkMethodWire[extwire.UpgradePrepareParams, extwire.UpgradeCheckResult](t, extwire.UpgradePrepareMethod, "upgrade.prepare",
		`{"data_dir":"/tmp/example-extension","from":"1.0.0","to":"2.0.0"}`, `{"ok":false,"error":"busy"}`)
	checkMethodWire[buswire.None, extwire.UpgradeCheckResult](t, extwire.UpgradeHealthMethod, "upgrade.health",
		`{}`, `{"ok":true}`)
}

func TestAssistantCallsOmitEmptyContribution(t *testing.T) {
	checkMethodWire[extwire.AssistantCredentialsParams, extwire.AssistantCredentialsResult](t, extwire.AssistantCredentialsMethod, "assistant.credentials",
		`{}`, `{"env":{}}`)
	checkMethodWire[extwire.AssistantSummaryParams, extwire.AssistantSummaryResult](t, extwire.AssistantSummaryMethod, "assistant.summary",
		`{"summary":""}`, `{"summary":""}`)
}

func TestAssistantGateRulesWire(t *testing.T) {
	checkMethodWire[wire.AssistantGateRulesParams, wire.AssistantGateRulesResult](t, extwire.AssistantGateRulesMethod, "assistant.gate_rules",
		`{"contribution":"provider"}`, `{"rules":[{"method":"POST","path":"/documents/*","body":{"kind":"safe"},"action":"allow"}]}`)
}

func TestProviderModelsOmitsEmptyContribution(t *testing.T) {
	checkMethodWire[extwire.ProviderModelsParams, extwire.ProviderModelsResult](t, extwire.ProviderModelsMethod, "provider.models",
		`{}`, `{"models":[]}`)
}

func TestUpgradeCheckResultWire(t *testing.T) {
	for _, tt := range []struct {
		name    string
		wire    string
		outcome extwire.UpgradeCheckOutcome
		detail  string
	}{
		{"accepted", `{"ok":true}`, extwire.UpgradeCheckOK, ""},
		{"rejected with detail", `{"ok":false,"error":"busy"}`, extwire.UpgradeCheckRejected, "busy"},
		{"rejected without detail", `{"ok":false}`, extwire.UpgradeCheckRejected, ""},
		{"rejected with empty detail", `{"ok":false,"error":""}`, extwire.UpgradeCheckRejected, ""},
		{"omitted", `{}`, extwire.UpgradeCheckUnset, ""},
		{"null with detail", `{"ok":null,"error":"ignored"}`, extwire.UpgradeCheckUnset, "ignored"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got extwire.UpgradeCheckResult
			if err := json.Unmarshal([]byte(tt.wire), &got); err != nil {
				t.Fatal(err)
			}
			if got.Outcome != tt.outcome || !got.Outcome.Valid() || got.Detail != tt.detail {
				t.Errorf("outcome = %v, detail = %q, want %v and %q", got.Outcome, got.Detail, tt.outcome, tt.detail)
			}
			if want := tt.outcome == extwire.UpgradeCheckRejected; got.Rejected() != want {
				t.Errorf("Rejected() = %v, want %v", got.Rejected(), want)
			}
			roundTrip, err := json.Marshal(got)
			if err != nil || string(roundTrip) != tt.wire {
				t.Errorf("wire = %s, %v, want %s", roundTrip, err, tt.wire)
			}
		})
	}
}

func TestUpgradeCheckResultRejectsInvalidValues(t *testing.T) {
	for _, tt := range []struct {
		wire string
		want string
	}{
		{`{"ok":"false"}`, "json: cannot unmarshal string into Go struct field .ok of type bool"},
		{`{"ok":false,"error":42}`, "json: cannot unmarshal number into Go struct field .error of type string"},
	} {
		var result extwire.UpgradeCheckResult
		if err := json.Unmarshal([]byte(tt.wire), &result); err == nil || err.Error() != tt.want {
			t.Errorf("decode %s: got %v, want %q", tt.wire, err, tt.want)
		}
	}
	outcome := extwire.UpgradeCheckOutcome(255)
	if outcome.Valid() {
		t.Errorf("unknown outcome %v is valid", outcome)
	}
	if _, err := json.Marshal(extwire.UpgradeCheckResult{Outcome: outcome}); err == nil {
		t.Error("marshaled an unknown outcome")
	}
}

func TestUIPageCallsIgnoreAcknowledgmentBody(t *testing.T) {
	for _, method := range []buswire.Method[extwire.UIPageSessionParams, buswire.None]{
		extwire.UIPageDisposeMethod,
		extwire.UIPageSuspendMethod,
	} {
		t.Run(method.Name, func(t *testing.T) {
			caller := extensionCallFunc(func(_ context.Context, _ string, _ any, out any) error {
				if out != nil {
					t.Fatalf("acknowledgment decode destination = %T, want nil", out)
				}
				return context.Canceled
			})
			if _, err := buswire.Call(t.Context(), caller, method, extwire.UIPageSessionParams{Session: "page-1"}); err != context.Canceled {
				t.Fatalf("call error = %v, want %v", err, context.Canceled)
			}
		})
	}
}

type extensionCallFunc func(context.Context, string, any, any) error

func (f extensionCallFunc) Call(ctx context.Context, method string, params, out any) error {
	return f(ctx, method, params, out)
}

func checkMethodWire[P, R any](t *testing.T, method buswire.Method[P, R], name, request, reply string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		if method.Name != name {
			t.Fatalf("method = %q, want %q", method.Name, name)
		}
		checkJSONRoundTrip[P](t, request)
		checkJSONRoundTrip[R](t, reply)
	})
}

func checkJSONRoundTrip[T any](t *testing.T, want string) {
	t.Helper()
	var value T
	if err := json.Unmarshal([]byte(want), &value); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(value)
	if err != nil || string(got) != want {
		t.Errorf("%T wire = %s, %v, want %s", value, got, err, want)
	}
}
