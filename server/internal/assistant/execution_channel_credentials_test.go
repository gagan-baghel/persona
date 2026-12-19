//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	vaultChannelRef   = "exv://Example/item/gw"
	vaultChannelValue = "sk-test-from-vault-gw-0001"
)

// credChannel is testChannel with its key fields replaced by keyFields (`"api_key":"…"` or `"api_key_reference":"…"`,
// or "" for none).
func credChannel(keyFields string) string {
	body := strings.Replace(testChannel, `"api_key":"`+fakeKey+`",`, "", 1)
	if keyFields == "" {
		return body
	}
	return strings.Replace(body, `{"base_url"`, `{`+keyFields+`,"base_url"`, 1)
}

// storedChannelNamed is the channel called name as it is stored.
func storedChannelNamed(t *testing.T, s *Service, name string) models.StoredChannel {
	t.Helper()
	list, err := s.models().ReadChannelCatalog(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no channel %s in %+v", name, list)
	return models.StoredChannel{}
}

func openedKey(t *testing.T, s *Service, sealed string) string {
	t.Helper()
	v, err := s.models().OpenKey(sealed)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var shortFingerprint = regexp.MustCompile(`^[0-9a-f]{16}$`)

// A secret reference where the key itself goes is refused, never sealed as though it were the key; a key and a
// reference together are refused too. Nothing is stored and no provider is asked.
func TestChannelReferenceRejectedInApiKey(t *testing.T) {
	s, mux := launcherTestService(t)
	vault := &fakeLauncherSecrets{values: map[string]string{vaultChannelRef: vaultChannelValue}}
	s.refs = vault
	isRef := i18n.T(i18n.Default, "assistant-execution.err_channel_key_is_reference", i18n.Args{"channel": "gw"})
	both := i18n.T(i18n.Default, "assistant-models_launchers.err_key_value_or_reference", nil)
	marked, _ := json.Marshal(extension.SealedReference(vaultChannelRef))
	for body, want := range map[string]string{
		credChannel(`"api_key":"op://Private/gateway/credential"`):                    isRef,
		credChannel(`"api_key":"  exv://Example/item/gw  "`):                          isRef,
		credChannel(`"api_key":` + string(marked)):                                    isRef,
		credChannel(`"api_key":"sk-x","api_key_reference":"` + vaultChannelRef + `"`): both,
	} {
		code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body)
		if code != 400 || !strings.Contains(raw, want) {
			t.Fatalf("%s: want 400 with %q, got %d %s", body, want, code, raw)
		}
	}
	if list, _ := s.models().ReadChannelCatalog(context.Background()); len(list) != 0 {
		t.Fatalf("a refused save stored %+v", list)
	}
	if len(s.models().StoredLaunchers(context.Background())) != 0 {
		t.Fatal("a refused save made aliases")
	}
	if vault.channelAsks != 0 || len(vault.resolved) != 0 {
		t.Fatalf("a refused save asked the provider: %d %v", vault.channelAsks, vault.resolved)
	}
}

// api_key_reference is read once, while the owner saves: the value is sealed into the channel's key, the reference
// beside it, with where it came from and a fingerprint. Pulls, and saves that leave the key alone, never ask again.
func TestChannelKeyReferenceReadOnceOnSave(t *testing.T) {
	s, mux := launcherTestService(t)
	vault := &fakeLauncherSecrets{values: map[string]string{vaultChannelRef: vaultChannelValue}}
	s.refs = vault

	for body, want := range map[string]string{
		credChannel(`"api_key_reference":"nop://Example/item/gw"`):      i18n.T(i18n.Default, "hub-extension_secrets.no_provider", i18n.Args{"scheme": "nop://"}),
		credChannel(`"api_key_reference":"exv://Example/item/missing"`): i18n.T(i18n.Default, "hub-extension_secrets.not_found", i18n.Args{"provider": "Example Vault"}),
		credChannel(`"api_key_reference":"not a reference"`):            i18n.T(i18n.Default, "hub-extension_secrets.not_reference", nil),
	} {
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", body); code != 400 || !strings.Contains(raw, want) {
			t.Fatalf("%s: want 400 with %q, got %d %s", body, want, code, raw)
		}
	}
	vault.channelAsks = 0

	code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", credChannel(`"api_key_reference":"`+vaultChannelRef+`"`))
	if code != 200 {
		t.Fatal(code, raw)
	}
	if vault.channelAsks != 1 {
		t.Fatalf("the save asks the provider once, got %d", vault.channelAsks)
	}
	if strings.Contains(raw, vaultChannelValue) || strings.Contains(raw, vaultChannelRef) || strings.Contains(raw, "key_sealed") {
		t.Fatalf("the view shows the key or the reference: %s", raw)
	}
	if !strings.Contains(raw, `"key_source":"reference"`) || !strings.Contains(raw, `"key_provider":"example-vault"`) || !strings.Contains(raw, `"key_fp_short":"`) {
		t.Fatalf("the view says where the key came from: %s", raw)
	}
	c := storedChannelNamed(t, s, "gw")
	if got := openedKey(t, s, c.KeySealed); got != vaultChannelValue {
		t.Fatalf("key_sealed holds %q, want the value", got)
	}
	if got := openedKey(t, s, c.KeyReferenceSealed); got != extension.SealedReference(vaultChannelRef) {
		t.Fatalf("key_reference_sealed holds %q", got)
	}
	if c.Credential == nil || c.Credential.Source != models.ChannelKeyReference || c.Credential.Provider != "example-vault" ||
		!shortFingerprint.MatchString(c.Credential.Fingerprint) || c.Credential.Fingerprint != s.models().ChannelKeyFingerprint(vaultChannelValue) ||
		c.Credential.RotatedAt.IsZero() {
		t.Fatalf("credential = %+v", c.Credential)
	}

	// The computers get the value from the channel, the provider unasked, whichever computer pulls.
	vault.away = map[string]bool{vaultChannelRef: true} // the provider can't answer now (nobody to approve)
	asked, _ := vault.noted()
	for _, machine := range []string{"m1", "m2", "server"} {
		for _, alias := range []string{"gw-claude", "gw-codex"} {
			l, err := pull(t, s, machine, alias, nil)
			if err != nil || l.APIKey != vaultChannelValue {
				t.Fatalf("%s pulls %s: %q %v", machine, alias, l.APIKey, err)
			}
		}
	}
	if now, _ := vault.noted(); vault.channelAsks != 1 || len(now) != len(asked) {
		t.Fatalf("pulls asked the provider: %d %v", vault.channelAsks, now)
	}

	// A save that leaves the key alone keeps it and where it came from, unasked.
	renamed := strings.Replace(credChannel(""), `{"base_url"`, `{"display_name":"Gateway","base_url"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", renamed); code != 200 {
		t.Fatal(code, raw)
	}
	after := storedChannelNamed(t, s, "gw")
	if vault.channelAsks != 1 || after.KeySealed != c.KeySealed || after.KeyReferenceSealed != c.KeyReferenceSealed ||
		after.Credential == nil || *after.Credential != *c.Credential || after.DisplayName != "Gateway" {
		t.Fatalf("a rename changed the key: %d %+v", vault.channelAsks, after)
	}

	// A key typed in over it: manual, the reference gone.
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", credChannel(`"api_key":"`+fakeKey+`"`)); code != 200 {
		t.Fatal(code, raw)
	}
	manual := storedChannelNamed(t, s, "gw")
	if openedKey(t, s, manual.KeySealed) != fakeKey || manual.KeyReferenceSealed != "" || manual.Credential == nil ||
		manual.Credential.Source != models.ChannelKeyManual || manual.Credential.Provider != "" ||
		manual.Credential.Fingerprint != s.models().ChannelKeyFingerprint(fakeKey) || manual.Credential.Fingerprint == c.Credential.Fingerprint {
		t.Fatalf("typed in: %+v %+v", manual, manual.Credential)
	}
	if l, err := pull(t, s, "m1", "gw-claude", nil); err != nil || l.APIKey != fakeKey {
		t.Fatalf("pull after typing it in: %q %v", l.APIKey, err)
	}
}

// The Hub-held key of a launcher folded into a channel stays as it is, recorded as typed in; a channel saved before
// keys were recorded still says where its key came from, and keeps the key on a save that gives none.
func TestFoldKeepsHubHeldKey(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw-claude","base_url":"https://old.example.com","model":"m1","api_key":"`+fakeKey+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	before, _ := s.models().ManagedNamed(ctx, "gw-claude")
	folded := strings.Replace(credChannel(""), `"bindings"`, `"replace_launchers":["gw-claude"],"bindings"`, 1)
	code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", folded)
	if code != 200 {
		t.Fatal(code, raw)
	}
	c := storedChannelNamed(t, s, "gw")
	if c.KeySealed != before.KeySealed || c.Credential == nil || c.Credential.Source != models.ChannelKeyManual ||
		c.Credential.Fingerprint != s.models().ChannelKeyFingerprint(fakeKey) {
		t.Fatalf("folded = %+v %+v", c, c.Credential)
	}
	for _, alias := range []string{"gw-claude", "gw-codex"} {
		if l, err := pull(t, s, "m1", alias, nil); err != nil || l.APIKey != fakeKey {
			t.Fatalf("%s after the fold: %q %v", alias, l.APIKey, err)
		}
	}

	// As a channel saved before keys were recorded: no credential.
	c.Credential = nil
	if err := s.store().PutSetting(ctx, models.ExecChannelsKey, []models.StoredChannel{c}); err != nil {
		t.Fatal(err)
	}
	s.models().ExecChannelState().Set([]models.StoredChannel{c})
	v, err := s.models().ChannelCatalogView(ctx)
	if err != nil || len(v.Channels) != 1 || v.Channels[0].KeySource != models.ChannelKeyManual ||
		v.Channels[0].KeyFingerprintShort != s.models().ChannelKeyFingerprint(fakeKey) {
		t.Fatalf("an old channel's view = %+v %v", v.Channels, err)
	}
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", credChannel("")); code != 200 {
		t.Fatal(code, raw)
	}
	if kept := storedChannelNamed(t, s, "gw"); kept.KeySealed != before.KeySealed {
		t.Fatalf("a save with no key dropped the old one: %+v", kept)
	}
	if l, err := pull(t, s, "m1", "gw-claude", nil); err != nil || l.APIKey != fakeKey {
		t.Fatalf("old channel pull: %q %v", l.APIKey, err)
	}
}
