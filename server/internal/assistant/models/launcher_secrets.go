package models

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/launcherkey"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Launcher keys that are references (docs/extensions/secret-providers.md "Launcher keys", #3962): a model provider's
// key, or one computer's key for it, may be a reference such as op://vault/item/field in place of the key. It is
// sealed in the same field behind the extensions' marker (extension.SealedReference), so nothing else about a stored
// provider changes, and the provider extension that claims its scheme (internal/extmgr, in this process) gives the
// value wherever the key goes out: a computer's launchers.pull, the manager's own calls (main chat, quota, probe).
// Saving the reference in Settings is the owner's standing approval for that launcher; the manager keeps the value its
// provider gave, in memory and sealed in the database (extmgr secret_kept.go), until it is revoked: the launcher's key
// is no longer that reference (retainLauncherSecrets, at every store of the launchers), the provider goes, or it says
// the reference is gone. POST /api/v1/launchers/{name}/refresh-key asks the provider again (the secret was rotated).

// KeyReference is the reference a sealed key holds; false for a key, no key or one that does not open.
func (c *Component) KeyReference(sealed string) (string, bool) {
	if sealed == "" {
		return "", false
	}
	v, err := c.OpenKey(sealed)
	if err != nil {
		return "", false
	}
	return extension.ReferenceOf(v)
}

// openLauncherKey is a sealed key of launcher as it is used on machine ("" for the manager's own calls): the key, or
// the value its reference resolves to. A reference that does not resolve is the provider's error (*SecretResolutionError,
// in the asker's language), so a start it refuses says why.
func (c *Component) openLauncherKey(ctx context.Context, sealed, launcher, machine string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	v, err := c.OpenKey(sealed)
	if err != nil {
		return "", i18n.Err("assistant-models.err_key_decrypt")
	}
	ref, ok := extension.ReferenceOf(v)
	if !ok {
		return v, nil
	}
	if c.host.SecretRefs() == nil {
		return "", noSecretProvider(ref)
	}
	return c.host.SecretRefs().LauncherSecret(ctx, ref, launcher, machine)
}

// OpenManagedKey is a sealed key of launcher l as it is used on machine ("" for the manager's own calls). A channel's
// alias using the channel's own key opens it as the channel's (openChannelKey): no computer, no alias, no provider for
// a key the channel holds. A computer's own key for it, set explicitly, and every key of a launcher of its own go as
// before (openLauncherKey).
func (c *Component) OpenManagedKey(ctx context.Context, l StoredLauncher, sealed, machine string) (string, error) {
	if l.ChannelAlias != "" && sealed != "" && sealed == l.KeySealed {
		return c.openChannelKey(ctx, l.ChannelAlias, sealed)
	}
	return c.openLauncherKey(ctx, sealed, l.Name, machine)
}

// openRoutedManagedKey resolves and opens l's key for via. The trimmed via selects a computer's own key when present;
// only a nonempty via reads the machine-key store. It returns the selected sealed value so a caller's reference error
// handling inspects the credential actually opened, not necessarily l's global key.
func (c *Component) openRoutedManagedKey(ctx context.Context, l StoredLauncher, via string) (key, sealed, routed string, err error) {
	selection, err := launcherkey.Resolve(l.KeySealed, l.Name, via, func() ([]MachineKey, error) {
		keys, err := c.launcherMachineKeys(ctx)
		return keys[l.Name], err
	}, c.host.SameMachine)
	if err != nil {
		return "", selection.Sealed(), selection.Via(), err
	}
	key, err = c.OpenManagedKey(ctx, l, selection.Sealed(), selection.Via())
	return key, selection.Sealed(), selection.Via(), err
}

// openChannelKey is the key of channel, sealed: the value the channel keeps, with no computer and no provider asked
// (execution_channel_credentials.go). A channel that still holds a reference (folded in before its value was read,
// and never rotated since) is answered once per channel: what is kept of it for the channel itself, whichever alias
// or computer asks; rotate-key turns it into a value the channel keeps.
func (c *Component) openChannelKey(ctx context.Context, channel, sealed string) (string, error) {
	return c.openLauncherKey(ctx, sealed, channel, "")
}

func noSecretProvider(ref string) *SecretResolutionError {
	scheme, _ := extension.ReferenceScheme(ref)
	message := i18n.Err("hub-extension_secrets.no_provider", i18n.Args{"scheme": scheme + "://"})
	return NewSecretResolutionError("no_provider", 0, message, message)
}

// sealKeyReference checks a reference for launcher's key (machine's own when set) and seals it: one of a scheme an
// enabled provider extension claims, that resolves. A reference the launcher's key already is answers from what is
// kept of it (nobody is asked: the provider may be locked); a new one is asked for now. Called before models.mu is
// taken: it may ask the provider.
func (c *Component) sealKeyReference(ctx context.Context, ref, launcher, machine string) (string, error) {
	ref = strings.TrimSpace(ref)
	if _, ok := extension.ReferenceScheme(ref); !ok {
		return "", i18n.Err("hub-extension_secrets.not_reference")
	}
	if c.host.SecretRefs() == nil {
		return "", noSecretProvider(ref)
	}
	if _, ok := c.host.SecretRefs().SecretProviderOf(ref); !ok {
		return "", noSecretProvider(ref)
	}
	if _, err := c.host.SecretRefs().LauncherSecret(ctx, ref, launcher, machine); err != nil {
		return "", err
	}
	return c.SealKey(extension.SealedReference(ref))
}

// sealKeyReferences seals in's references (api_key_reference, machine_key_references) into it. Saving one again (or
// changing anything else: the scope, the model, the proxy) keeps what is kept of it; a key that changes is dropped
// once the launchers are stored (retainLauncherSecrets), and refresh-key asks for a rotated secret.
func (c *Component) sealKeyReferences(ctx context.Context, in *LauncherInput) error {
	if in.APIKeyReference != nil && strings.TrimSpace(*in.APIKeyReference) != "" {
		sealed, err := c.sealKeyReference(ctx, *in.APIKeyReference, in.Name, "")
		if err != nil {
			return err
		}
		in.keyRefSealed = sealed
	}
	for machine, ref := range in.MachineKeyReferences {
		if ref == nil || strings.TrimSpace(*ref) == "" {
			continue
		}
		sealed, err := c.sealKeyReference(ctx, *ref, in.Name, machine)
		if err != nil {
			return err
		}
		if in.machineRefsSealed == nil {
			in.machineRefsSealed = map[string]string{}
		}
		in.machineRefsSealed[machine] = sealed
	}
	return nil
}

func (c *Component) forgetLauncherSecrets(launcher string) {
	if c.host.SecretRefs() != nil {
		c.host.SecretRefs().ForgetLauncherSecrets(launcher)
	}
}

// retainLauncherSecrets drops what is kept of the launchers' keys that are not theirs any more, by list (the launchers
// as stored, channels' aliases too) and keys (the computers' own keys): a launcher gone, a key that is another
// reference now or no reference. Called after the launchers were stored.
func (c *Component) retainLauncherSecrets(ctx context.Context, list []StoredLauncher, keys []MachineKey) {
	if c.host.SecretRefs() == nil {
		return
	}
	c.host.SecretRefs().RetainLauncherSecrets(ctx, func(launcher, machine, ref string) bool {
		if machine == "" && slices.ContainsFunc(list, func(l StoredLauncher) bool {
			// a channel's own reference, kept for the channel (openChannelKey)
			got, ok := c.KeyReference(l.KeySealed)
			return l.ChannelAlias == launcher && ok && got == ref
		}) {
			return true
		}
		i := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == launcher })
		if i < 0 {
			return false
		}
		sealed := list[i].KeySealed
		if machine != "" {
			sealed = c.keySealedFor(list[i], keys, machine)
		}
		got, ok := c.KeyReference(sealed)
		return ok && got == ref
	})
}

// launcherKeyUse is one of a launcher's keys that is a reference: for machine's own key, or the launcher's ("").
type launcherKeyUse struct {
	Machine, reference string
}

// launcherKeyUses are launcher's keys that are references: its own, then each computer's own.
func (c *Component) launcherKeyUses(l StoredLauncher, keys []MachineKey) []launcherKeyUse {
	var out []launcherKeyUse
	if ref, ok := c.KeyReference(l.KeySealed); ok {
		out = append(out, launcherKeyUse{reference: ref})
	}
	for _, k := range keys {
		if k.Launcher != l.Name || k.Machine == "" {
			continue
		}
		if ref, ok := c.KeyReference(k.KeySealed); ok {
			out = append(out, launcherKeyUse{Machine: k.Machine, reference: ref})
		}
	}
	return out
}

// withKeyReferences fills the managed views' key_reference and machine_key_references: where a key is a reference,
// the reference and what it names, never a value.
func (c *Component) withKeyReferences(ctx context.Context, views []LauncherView, keys []MachineKey) {
	view := func(ref string) *SecretReferenceView {
		if c.host.SecretRefs() == nil {
			return &SecretReferenceView{Reference: ref, Title: ref}
		}
		return c.host.SecretRefs().SecretReference(ctx, ref)
	}
	for i := range views {
		if views[i].Source != "persona" {
			continue
		}
		if ref, ok := c.KeyReference(views[i].keySealed); ok {
			views[i].KeyReference = view(ref)
		}
		for _, k := range keys {
			if k.Launcher != views[i].Name {
				continue
			}
			if ref, ok := c.KeyReference(k.KeySealed); ok {
				if views[i].MachineKeyReferences == nil {
					views[i].MachineKeyReferences = map[string]*SecretReferenceView{}
				}
				views[i].MachineKeyReferences[k.Machine] = view(ref)
			}
		}
	}
}

// LauncherReferences are the stored providers' keys that hold references, for the provider extensions' details.
func (c *Component) LauncherReferences(ctx context.Context) []LauncherReference {
	var out []LauncherReference
	stored := c.StoredLaunchers(ctx)
	name := func(launcher string) string {
		for _, l := range stored {
			if l.Name == launcher && l.DisplayName != "" {
				return l.DisplayName
			}
		}
		return launcher
	}
	for _, l := range stored {
		if ref, ok := c.KeyReference(l.KeySealed); ok {
			out = append(out, LauncherReference{Launcher: l.Name, LauncherName: name(l.Name), Reference: ref})
		}
	}
	var keys []MachineKey
	if st := c.host.Store(); st != nil {
		_, _ = MemoSetting(ctx, st, LaunchersMachineKeysKey, &keys)
	}
	for _, k := range keys {
		if !slices.ContainsFunc(stored, func(l StoredLauncher) bool { return l.Name == k.Launcher }) {
			continue
		}
		if ref, ok := c.KeyReference(k.KeySealed); ok {
			out = append(out, LauncherReference{Launcher: k.Launcher, LauncherName: name(k.Launcher), Machine: k.Machine, Reference: ref})
		}
	}
	return out
}

// A revoked reference drops the provider's retained launcher value. A channel owns
// its sealed copy and keeps it on every failure. Only the localized error is public.
func writeKeyRefreshError(w http.ResponseWriter, failure *SecretResolutionError, machine string, keepSealed bool) {
	status, kept := http.StatusServiceUnavailable, true
	if failure.Reason() == SecretRevoked {
		status, kept = http.StatusConflict, keepSealed
	}
	body := apierr.CodeBody(w, status, proto.CodeLauncherKeyUnresolved, failure)
	body["secret_code"], body["kept"] = failure.Code(), kept
	if machine != "" {
		body["machine"] = machine
	}
	apierr.WriteBody(w, status, body)
}

// refreshLauncherKey is POST /api/v1/launchers/{name}/refresh-key: each of the launcher's keys that is a reference is
// asked for again, its own first, then each computer's own. All answered: {launcher, refreshed: [{machine?}]}. The
// first that is not: launcher_key_unresolved with the provider's words and secret_code; kept says whether what was
// kept of it still answers (true for a failure that may pass: not signed in, the provider off, rate limited, a
// timeout; false when the provider said it is gone or refused it, which dropped it).
func (c *Component) refreshLauncherKey(w http.ResponseWriter, r *http.Request) {
	ctx, name := r.Context(), r.PathValue("name")
	list, err := c.ReadStoredLaunchers(ctx)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	i := slices.IndexFunc(list, func(l StoredLauncher) bool { return l.Name == name })
	if i < 0 {
		apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-models_launchers.err_not_managed"))
		return
	}
	keys, err := c.ReadMachineKeys(ctx)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	uses := c.launcherKeyUses(list[i], keys)
	if len(uses) == 0 {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("hub-extension_secrets.not_reference"))
		return
	}
	refs := c.host.SecretRefs()
	if refs == nil {
		writeKeyRefreshError(w, noSecretProvider(uses[0].reference), uses[0].Machine, false)
		return
	}
	for _, u := range uses {
		if err := refs.RefreshLauncherSecret(ctx, u.reference, name, u.Machine); err != nil {
			var se *SecretResolutionError
			if !errors.As(err, &se) {
				se = NewSecretResolutionError("failed", 0, i18n.Err("extension-status.failed"), err)
			}
			writeKeyRefreshError(w, se, u.Machine, false)
			return
		}
	}
	c.InvalidateLauncherListCache("")
	c.pushNodeLaunchers(ctx, "", list, keys) // the computers pull the new value
	refreshed := make([]map[string]string, 0, len(uses))
	for _, u := range uses {
		m := map[string]string{}
		if u.Machine != "" {
			m["machine"] = u.Machine
		}
		refreshed = append(refreshed, m)
	}
	apierr.WriteJSON(w, map[string]any{"launcher": c.withKeyMachines(ctx, []LauncherView{c.launcherView(list[i])})[0],
		"refreshed": refreshed})
}
