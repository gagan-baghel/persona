package models

import (
	"context"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The settings view goes from the provider to models, and launcher uses go back to the provider.
type SecretReferenceView = extwire.SecretReferenceView
type LauncherReference = extwire.LauncherReference

// LauncherSecrets is the provider operations used by launchers and channels. The provider owns all retained values.
type LauncherSecrets interface {
	// LauncherSecret is reference's value for launcher on machine ("" for the manager's own calls).
	LauncherSecret(ctx context.Context, reference, launcher, machine string) (string, error)
	// RefreshLauncherSecret asks reference's provider again for launcher on machine and keeps what it gives.
	RefreshLauncherSecret(ctx context.Context, reference, launcher, machine string) error
	// ForgetLauncherSecrets drops what is kept of launcher's keys.
	ForgetLauncherSecrets(launcher string)
	// RetainLauncherSecrets drops what is kept of the launchers' keys that keep says are not theirs any more.
	RetainLauncherSecrets(ctx context.Context, keep func(launcher, machine, reference string) bool)
	SecretProviderOf(reference string) (extension.SecretProvider, bool)
	// SecretReference is reference as a settings field shows it.
	SecretReference(ctx context.Context, reference string) *SecretReferenceView
	// ChannelSecret is reference's value for channel's key, asked now and kept nowhere (the channel seals it): only
	// while the owner saves or rotates that key.
	ChannelSecret(ctx context.Context, reference, channel string) (string, error)
}

type SecretResolutionReason = extwire.SecretResolutionReason

const (
	SecretRevoked     = extwire.SecretRevoked
	SecretUnavailable = extwire.SecretUnavailable
	SecretUnknown     = extwire.SecretUnknown
)

// SecretResolutionError keeps the provider's code and retry delay in seconds. Only the localized message
// is safe to display. The full error chain remains available to errors.Is and errors.As.
type SecretResolutionError struct {
	code           string
	retryAfter     float64
	message, cause error
}

func NewSecretResolutionError(code string, retryAfter float64, message, cause error) *SecretResolutionError {
	return &SecretResolutionError{code: code, retryAfter: retryAfter, message: message, cause: cause}
}

func (e *SecretResolutionError) Error() string           { return e.message.Error() }
func (e *SecretResolutionError) Text(l i18n.Lang) string { return i18n.Localize(e.message, l) }
func (e *SecretResolutionError) Unwrap() error           { return e.cause }
func (e *SecretResolutionError) Code() string            { return e.code }
func (e *SecretResolutionError) RetryAfter() float64     { return e.retryAfter }

// Reason distinguishes a revoked launcher key from failures that leave the old value usable.
// A channel keeps its own sealed key in either case.
func (e *SecretResolutionError) Reason() SecretResolutionReason {
	switch e.code {
	case "not_found", "refused", "no_provider", "not_reference":
		return SecretRevoked
	case "not_signed_in", "provider_off", "rate_limited", "failed", "too_long":
		return SecretUnavailable
	default:
		return SecretUnknown
	}
}
