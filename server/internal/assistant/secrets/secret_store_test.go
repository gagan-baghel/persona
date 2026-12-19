package secrets

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extmgr"
)

func TestSecretStoreAuthorizationRequiredMessageDoesNotClaimADesktopPrompt(t *testing.T) {
	msg := secretStoreErrMessage(&extmgr.SecretError{Code: "authorization_required"}, "fallback", false)
	for _, want := range []string{
		"Settings › Extensions › 1Password › Connection",
		"Check again",
		"approve the 1Password prompt",
		"no desktop prompt was triggered by the store check",
		"nothing was written",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q missing %q", msg, want)
		}
	}
	if strings.Contains(msg, "desktop prompt was shown") || strings.Contains(msg, "already prompted") {
		t.Fatalf("message falsely reports a desktop prompt: %q", msg)
	}
}
