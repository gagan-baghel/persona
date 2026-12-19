package models

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Channel credentials (docs/assistant/execution-spec.md "Channel credentials"): a managed channel's key belongs to the
// channel, sealed with the manager's secret.key (sealKey) in its key_sealed. The owner types it in (source manual), or
// gives a secret reference (api_key_reference, source reference) that is read once, from its provider, while they
// save; the channel keeps the value and the reference it came from, and only an explicit rotation reads the
// reference again. A reference in api_key, where the key itself goes, is refused: it would be handed to the
// computers as though it were the key.

const (
	// ChannelKeyManual: the key was typed in.
	ChannelKeyManual = "manual"
	// ChannelKeyReference: the key was read from a secret provider (KeyReferenceSealed holds the reference).
	ChannelKeyReference = "reference"
	// channelKeyFingerprintInfo derives the key fingerprints' HMAC key from secret.key.
	channelKeyFingerprintInfo = "persona channel key fingerprint v1"
	// channelKeyFingerprintLen is how many hex digits of the HMAC a fingerprint keeps.
	channelKeyFingerprintLen = 16
)

// channelCredential says where a channel's key came from; never the key or the reference.
type channelCredential struct {
	// Source is channelKeyManual or channelKeyReference.
	Source string `json:"source"`
	// Provider is the provider extension a reference was read from.
	Provider string `json:"provider,omitempty"`
	// Fingerprint is the key's keyed hash, cut short (channelKeyFingerprint).
	Fingerprint string `json:"fp,omitempty"`
	// RotatedAt is when the key was entered or last rotated.
	RotatedAt time.Time `json:"rotated_at,omitzero"`
}

// channelKeyInput is a save's new key, sealed, with where it came from.
type channelKeyInput struct {
	keySealed, referenceSealed string
	credential                 channelCredential
}

// looksLikeReference: v is a secret reference (or one already marked as stored), not a key.
func looksLikeReference(v string) bool {
	if _, ok := extension.ReferenceOf(v); ok {
		return true
	}
	_, ok := extension.ReferenceScheme(v)
	return ok
}

// readChannelKeyInput checks the key fields of in and seals what they give; nil when they give none (the key there
// stays). A reference is read here, once, from its provider: the owner is saving, so the provider may ask them.
// Called before models.mu is taken.
func (c *Component) readChannelKeyInput(ctx context.Context, in proto.ChannelConfig, now time.Time) (*channelKeyInput, error) {
	switch {
	case in.APIKey != "" && in.APIKeyReference != "":
		return nil, i18n.Err("assistant-models_launchers.err_key_value_or_reference")
	case in.APIKey != "":
		if looksLikeReference(in.APIKey) {
			return nil, i18n.Err("assistant-execution.err_channel_key_is_reference", i18n.Args{"channel": in.Name})
		}
		return c.sealChannelKey(in.APIKey, "", channelCredential{Source: ChannelKeyManual}, now)
	case in.APIKeyReference != "":
		value, provider, err := c.readChannelReference(ctx, in.APIKeyReference, in.Name)
		if err != nil {
			return nil, err
		}
		return c.sealChannelKey(value, in.APIKeyReference, channelCredential{Source: ChannelKeyReference, Provider: provider}, now)
	}
	return nil, nil
}

// readChannelReference is reference's value for channel's key, asked of its provider now, and that provider's
// extension. Errors are in the asker's words (the provider's *SecretResolutionError among them).
func (c *Component) readChannelReference(ctx context.Context, reference, channel string) (value, provider string, err error) {
	if _, ok := extension.ReferenceScheme(reference); !ok {
		return "", "", i18n.Err("hub-extension_secrets.not_reference")
	}
	refs := c.host.SecretRefs()
	if refs == nil {
		return "", "", noSecretProvider(reference)
	}
	p, ok := refs.SecretProviderOf(reference)
	if !ok {
		return "", "", noSecretProvider(reference)
	}
	v, err := refs.ChannelSecret(ctx, reference, channel)
	if err != nil {
		return "", "", err
	}
	if v = strings.TrimSpace(v); v == "" || looksLikeReference(v) {
		message := i18n.Err("hub-extension_secrets.not_found", i18n.Args{"provider": p.Name})
		return "", "", NewSecretResolutionError("not_found", 0, message, message)
	}
	return v, p.Extension, nil
}

// sealChannelKey seals value (and the reference it was read from, if any) as a channel's key entered now.
func (c *Component) sealChannelKey(value, reference string, cred channelCredential, now time.Time) (*channelKeyInput, error) {
	in := &channelKeyInput{credential: cred}
	var err error
	if in.keySealed, err = c.SealKey(value); err != nil {
		return nil, err
	}
	if reference != "" {
		if in.referenceSealed, err = c.SealKey(extension.SealedReference(reference)); err != nil {
			return nil, err
		}
	}
	in.credential.Fingerprint, in.credential.RotatedAt = c.ChannelKeyFingerprint(value), now
	return in, nil
}

// ChannelKeyFingerprint tells value apart from other keys without saying anything about it: an HMAC-SHA256 under a
// key derived from secret.key, cut short; "" when that key cannot be derived. It changes when secret.key is rotated.
func (c *Component) ChannelKeyFingerprint(value string) string {
	if value == "" || c.models.secret == nil {
		return ""
	}
	k, err := c.models.secret.Derive(channelKeyFingerprintInfo, 32)
	if err != nil {
		return ""
	}
	m := hmac.New(sha256.New, k)
	m.Write([]byte(value))
	return hex.EncodeToString(m.Sum(nil))[:channelKeyFingerprintLen]
}

// foldedCredential is what a key a channel took over from a launcher it folded in is recorded as: a key typed in
// (fingerprinted, entered now); nil for one that is a reference or does not open, which keeps its old path.
func (c *Component) foldedCredential(sealed string, now time.Time) *channelCredential {
	if sealed == "" {
		return nil
	}
	v, err := c.OpenKey(sealed)
	if err != nil || looksLikeReference(v) {
		return nil
	}
	return &channelCredential{Source: ChannelKeyManual, Fingerprint: c.ChannelKeyFingerprint(v), RotatedAt: now}
}

// channelConfigView is c as Settings shows it, with where its key came from. A channel saved before that was recorded says
// it from the key itself: a reference (with its provider), or a key typed in, fingerprinted.
func (s *Component) channelConfigView(c StoredChannel, caps map[string]proto.RuntimeCapability) proto.ChannelConfig {
	v := c.View(caps)
	cred := c.Credential
	if cred == nil && c.KeySealed != "" {
		if raw, err := s.OpenKey(c.KeySealed); err == nil {
			if ref, ok := extension.ReferenceOf(raw); ok {
				cred = &channelCredential{Source: ChannelKeyReference}
				if s.host.SecretRefs() != nil {
					if p, ok := s.host.SecretRefs().SecretProviderOf(ref); ok {
						cred.Provider = p.Extension
					}
				}
			} else {
				cred = &channelCredential{Source: ChannelKeyManual, Fingerprint: s.ChannelKeyFingerprint(raw)}
			}
		}
	}
	if cred != nil && c.KeySealed != "" {
		v.KeySource, v.KeyProvider, v.KeyFingerprintShort, v.KeyRotatedAt = cred.Source, cred.Provider, cred.Fingerprint, cred.RotatedAt
	}
	return v
}

// ---- folding a launcher whose key is a reference ----

// foldedKey is the value of a launcher's key that is a reference, read for a fold: was is the launcher's sealed key it
// was read for (the fold takes it only while the launcher still has that key).
type foldedKey struct {
	was, value, provider string
}

// readFoldedKeys reads, before models.mu is taken, the values of the references the launchers in.ReplaceLaunchers
// hold as their keys: what is kept of each for that launcher on the manager, else its provider now (the owner is
// saving). The channel then keeps the value, so its computers never ask the provider. One that cannot be read now is
// left out: the channel keeps the reference, as a channel folded in before did, until rotate-key reads it.
func (c *Component) readFoldedKeys(ctx context.Context, in proto.ChannelConfig) map[string]foldedKey {
	if len(in.ReplaceLaunchers) == 0 || c.host.SecretRefs() == nil {
		return nil
	}
	list, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		return nil
	}
	out := map[string]foldedKey{}
	for _, name := range in.ReplaceLaunchers {
		i := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == name && l.ChannelAlias == "" })
		if i < 0 {
			continue
		}
		ref, ok := c.KeyReference(list[i].KeySealed)
		if !ok {
			continue
		}
		v, err := c.host.SecretRefs().LauncherSecret(ctx, ref, name, "")
		if v = strings.TrimSpace(v); err != nil || v == "" || looksLikeReference(v) {
			c.host.Logf("execution: fold %s into %s: its key's reference is kept as it is until rotate-key: %v", name, in.Name, err)
			continue
		}
		p, _ := c.host.SecretRefs().SecretProviderOf(ref)
		out[name] = foldedKey{was: list[i].KeySealed, value: v, provider: p.Extension}
	}
	return out
}

// ---- rotation ----

// errChannelKeyManual refuses to rotate a key typed in: there is no source to read again.
var errChannelKeyManual = errors.New("channel key has no reference to rotate from")

// channelKeyReference is the reference channel c's key was read from, or still is (a channel folded in before its
// value was read); false for a key typed in, or none.
func (s *Component) channelKeyReference(c StoredChannel) (string, bool) {
	if ref, ok := s.KeyReference(c.KeyReferenceSealed); ok {
		return ref, true
	}
	return s.KeyReference(c.KeySealed)
}

// rotateChannelKey is POST /api/v1/execution/channels/{name}/rotate-key: the only use of a channel's key that asks its
// provider after the save that entered it. The reference is read again now (the owner asked for it, so the provider
// may ask them) and, read, replaces the value the channel keeps, its fingerprint and rotated_at; differs says the value
// is another one, and only then do the computers pull again (the channel's revision moves on). A failure changes
// nothing: the value kept goes on working. Errors: errChannelNotFound, errChannelKeyManual, errChannelRevision (the
// channel's key changed meanwhile, or revision is not the catalog's), the provider's (*SecretResolutionError) or words.
func (s *Component) rotateChannelKey(ctx context.Context, name string, revision *int64) (differs bool, err error) {
	catalog, err := s.ReadChannelCatalog(ctx)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(catalog, func(c StoredChannel) bool { return c.Name == name })
	if i < 0 {
		return false, errChannelNotFound
	}
	ref, ok := s.channelKeyReference(catalog[i])
	if !ok {
		return false, errChannelKeyManual
	}
	value, provider, err := s.readChannelReference(ctx, ref, name)
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	key, err := s.sealChannelKey(value, ref, channelCredential{Source: ChannelKeyReference, Provider: provider}, now)
	if err != nil {
		return false, err
	}
	s.models.Mu.Lock()
	defer s.models.Mu.Unlock()
	r, err := s.readChannelRecords(ctx)
	if err != nil {
		return false, err
	}
	if revision != nil && *revision != r.state.Revision {
		return false, ErrChannelRevision
	}
	j := slices.IndexFunc(r.catalog, func(c StoredChannel) bool { return c.Name == name })
	if j < 0 {
		return false, errChannelNotFound
	}
	// Two rotations can resolve the same reference concurrently, even without a catalog revision.
	if got, ok := s.channelKeyReference(r.catalog[j]); !ok || got != ref || r.catalog[j].KeySealed != catalog[i].KeySealed {
		return false, ErrChannelRevision
	}
	c := r.catalog[j]
	old, oerr := s.OpenKey(c.KeySealed)
	differs = oerr != nil || old != value
	cred := key.credential
	c.KeySealed, c.KeyReferenceSealed, c.Credential = key.keySealed, key.referenceSealed, &cred
	if differs {
		c.Updated = now // the computers drop what they pulled and pull the new value
	}
	r.point(now, "rotate", name, nil, nil)
	r.catalog = slices.Clone(r.catalog)
	r.catalog[j] = c
	return differs, s.storeChannelRecords(ctx, r)
}
