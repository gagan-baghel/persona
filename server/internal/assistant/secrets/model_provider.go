package secrets

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
)

var _ models.LauncherSecrets = (*extmgr.Manager)(nil)

// ForModels adapts the provider's failures for launchers and channels without hiding its other
// capabilities from the manager. A missing provider stays absent.
func ForModels(provider models.LauncherSecrets) models.LauncherSecrets {
	if provider == nil {
		return nil
	}
	return modelSecrets{provider}
}

// Reference descriptions and retention operations pass straight through to the owner.
type modelSecrets struct{ models.LauncherSecrets }

func (p modelSecrets) LauncherSecret(ctx context.Context, reference, launcher, machine string) (string, error) {
	return modelSecretValue(p.LauncherSecrets.LauncherSecret(ctx, reference, launcher, machine))
}

func (p modelSecrets) ChannelSecret(ctx context.Context, reference, channel string) (string, error) {
	return modelSecretValue(p.LauncherSecrets.ChannelSecret(ctx, reference, channel))
}

func (p modelSecrets) RefreshLauncherSecret(ctx context.Context, reference, launcher, machine string) error {
	return modelSecretError(p.LauncherSecrets.RefreshLauncherSecret(ctx, reference, launcher, machine))
}

func modelSecretValue(value string, err error) (string, error) {
	if err != nil {
		return "", modelSecretError(err)
	}
	return value, nil
}

func modelSecretError(err error) error {
	if err == nil {
		return nil
	}
	var se *extmgr.SecretError
	if !errors.As(err, &se) {
		return models.NewSecretResolutionError("failed", 0, i18n.Err("extension-status.failed"), err)
	}
	// Wrapper text and the free-form provider detail in "why" can contain credentials.
	var message error = se
	var m *i18n.Message
	if errors.As(se, &m) && m.Args["why"] != nil {
		message = i18n.Err(m.Key, i18n.Args{"provider": m.Args["provider"], "why": i18n.Err("extension-status.failed")})
	}
	return models.NewSecretResolutionError(se.Code, se.RetryAfter, message, err)
}
