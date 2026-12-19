package settings

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSettingsCardRedactsSecretFields(t *testing.T) {
	// Structured JSON values containing secret-named keys are redacted in ToolInput.
	redactedRaw := CardToolInput("persona_settings", "assistant.custom_cfg", "Config", "set",
		json.RawMessage(`{"host":"example.com","api_key":"example-secret-1234","nested":{"password":"example-pass-5678"}}`), nil, false)
	if strings.Contains(string(redactedRaw), "example-secret-1234") || strings.Contains(string(redactedRaw), "example-pass-5678") {
		t.Fatalf("secret field leaked in non-sensitive JSON tool_input: %s", string(redactedRaw))
	}
	if !strings.Contains(string(redactedRaw), `"host":"example.com"`) {
		t.Fatalf("non-secret field dropped from tool_input: %s", string(redactedRaw))
	}
}

func TestSettingsSensitiveKeys(t *testing.T) {
	// Sensitive setting key names must always be detected.
	for _, key := range []string{
		"mail.accounts",
		"provider.api_key",
		"auth.token",
		"service.password",
		"app.client_secret",
		"ssh.private_key",
		"db.credential",
		"bot.authorization",
		"hook.webhook_url",
	} {
		if !SensitiveKey(key) {
			t.Errorf("sensitive setting key %q was not classified as sensitive", key)
		}
	}
}
