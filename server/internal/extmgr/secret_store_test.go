package extmgr

import (
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/rpc"
)

func TestSecretStoreErrorMapsSafeCodesWithoutLeakingRawText(t *testing.T) {
	const leaked = "TOP_SECRET_VALUE_SHOULD_NEVER_LEAVE_STDERR"
	for _, tc := range []struct {
		code     string
		wantCode string
		wantWord string
	}{
		{"authorization_required", "authorization_required", "Connection"},
		{"locked", "locked", "locked or not authorized"},
		{"not_signed_in", "not_signed_in", "locked or not authorized"},
		{"op_missing", "op_missing", "not installed"},
		{"offline", "offline", "offline"},
		{"not_found", "not_found", "not found"},
		{"rate_limited", "rate_limited", "rate limit"},
		{"refused", "refused", "refused"},
		{"unknown_internal_code", "failed", "no secret values"},
	} {
		err := secretStoreError(&rpc.Error{Code: tc.code, Message: "op stderr: " + leaked})
		var se *SecretError
		if !errors.As(err, &se) {
			t.Fatalf("%s: want *SecretError, got %T (%v)", tc.code, err, err)
		}
		if se.Code != tc.wantCode {
			t.Errorf("%s: code = %q, want %q", tc.code, se.Code, tc.wantCode)
		}
		if !strings.Contains(se.Error(), tc.wantWord) {
			t.Errorf("%s: message %q missing %q", tc.code, se.Error(), tc.wantWord)
		}
		if strings.Contains(se.Error(), leaked) {
			t.Errorf("%s: message leaked raw provider text: %q", tc.code, se.Error())
		}
	}
	// Non-RPC errors still collapse to the fixed failed code without forwarding arbitrary error strings.
	if err := secretStoreError(errors.New("raw: " + leaked)); strings.Contains(err.Error(), leaked) {
		t.Fatalf("non-rpc error leaked raw text: %v", err)
	}
}

func TestSecretStoreAuthorizationRequiredPreservesDataAndDoesNotReclassifyLegacyCodes(t *testing.T) {
	data := []byte(`{"state":"cold","reason":"process_cold","legacy_code":"locked","action":"op.authorize"}`)
	err := secretStoreError(&rpc.Error{Code: "authorization_required", Message: "provider text must not leak", Data: data})
	var se *SecretError
	if !errors.As(err, &se) {
		t.Fatalf("want *SecretError, got %T", err)
	}
	state, reason, legacy, action, ok := se.StoreAuthorizationRequired()
	if !ok || state != "cold" || reason != "process_cold" || legacy != "locked" || action != "op.authorize" {
		t.Fatalf("authorization data = %q %q %q %q %t", state, reason, legacy, action, ok)
	}
	if !strings.Contains(se.Error(), "Settings › Extensions › 1Password › Connection") ||
		!strings.Contains(se.Error(), "Check again") ||
		!strings.Contains(se.Error(), "did not open a desktop prompt") {
		t.Fatalf("guidance does not point at explicit Check again without claiming a prompt: %q", se.Error())
	}

	// Data alone never upgrades a concrete legacy lock/sign-out/missing code to authorization_required.
	for _, code := range []string{"locked", "not_signed_in", "op_missing"} {
		legacyErr := secretStoreError(&rpc.Error{Code: code, Data: data})
		var legacy *SecretError
		if !errors.As(legacyErr, &legacy) || legacy.Code != code {
			t.Fatalf("%s was reclassified: %v", code, legacyErr)
		}
		if _, _, _, _, ok := legacy.StoreAuthorizationRequired(); ok {
			t.Fatalf("%s exposes authorization_required data through the legacy path", code)
		}
	}
}
