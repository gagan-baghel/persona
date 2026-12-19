package secrets

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestModelSecretsWithoutProvider(t *testing.T) {
	if ForModels(nil) != nil {
		t.Fatal("missing provider must stay nil")
	}
}

// failingSecrets returns a partial value and a wrapped failure. Neither the partial value nor the
// wrapper's diagnostic belongs in a model error, a log, or an HTTP response.
type failingSecrets struct {
	models.LauncherSecrets
	err error
}

func (f failingSecrets) LauncherSecret(context.Context, string, string, string) (string, error) {
	return testPassword, f.err
}

func (f failingSecrets) ChannelSecret(context.Context, string, string) (string, error) {
	return testPassword, f.err
}

func (f failingSecrets) RefreshLauncherSecret(context.Context, string, string, string) error {
	return f.err
}

func TestModelSecretErrorChain(t *testing.T) {
	provider := extmgr.NewSecretError("rate_limited", i18n.Args{"provider": "Example Vault"})
	provider.RetryAfter = 2.75
	wrapped := fmt.Errorf("%s: %w", testPassword, provider)
	refs := ForModels(failingSecrets{err: wrapped})
	check := func(value string, err error) {
		t.Helper()
		var resolution *models.SecretResolutionError
		var original *extmgr.SecretError
		if value != "" || !errors.As(err, &resolution) || !errors.Is(err, wrapped) || !errors.As(err, &original) || original != provider {
			t.Fatal("partial value escaped or the original provider error chain was lost")
		}
		if resolution.Code() != provider.Code || resolution.RetryAfter() != provider.RetryAfter || resolution.Reason() != models.SecretUnavailable {
			t.Fatal("rate limit details changed")
		}
		if err.Error() != provider.Error() {
			t.Fatal("wrapper text escaped into the error")
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			if i18n.Localize(err, lang) != provider.Text(lang) {
				t.Errorf("provider message changed in %s", lang)
			}
		}
	}
	check(refs.LauncherSecret(t.Context(), "exv://Example/item/gw", "gw", "mac"))
	check(refs.ChannelSecret(t.Context(), "exv://Example/item/gw", "gw"))
	check("", refs.RefreshLauncherSecret(t.Context(), "exv://Example/item/gw", "gw", "mac"))
	raw := errors.New(testPassword)
	if err := modelSecretError(raw); !errors.Is(err, raw) || strings.Contains(err.Error(), testPassword) {
		t.Fatal("unstructured provider diagnostic escaped or lost its cause")
	}
}

func TestModelSecretResolutionReasons(t *testing.T) {
	for _, tc := range []struct {
		code   string
		reason models.SecretResolutionReason
	}{
		{"not_found", models.SecretRevoked}, {"refused", models.SecretRevoked},
		{"no_provider", models.SecretRevoked}, {"not_reference", models.SecretRevoked},
		{"not_signed_in", models.SecretUnavailable}, {"provider_off", models.SecretUnavailable},
		{"rate_limited", models.SecretUnavailable}, {"failed", models.SecretUnavailable},
		{"too_long", models.SecretUnavailable}, {"future_code", models.SecretUnknown},
	} {
		t.Run(tc.code, func(t *testing.T) {
			provider := extmgr.NewSecretError(tc.code, i18n.Args{"provider": "Example Vault", "why": testPassword})
			err := modelSecretError(fmt.Errorf("%s: %w", testPassword, provider))
			var resolution *models.SecretResolutionError
			var original *extmgr.SecretError
			if !errors.As(err, &resolution) || resolution.Code() != tc.code || resolution.Reason() != tc.reason ||
				!errors.As(err, &original) || original != provider {
				t.Fatal("resolution lost its reason, code or original provider error")
			}
			for _, lang := range []i18n.Lang{"", i18n.En, i18n.ZhHans, i18n.Ja} {
				if strings.Contains(i18n.Localize(err, lang), testPassword) {
					t.Errorf("provider detail escaped in %s", lang)
				}
			}
		})
	}
}
