//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
)

// threeAliasChannel is a channel run by Claude Code and Codex, with a direct Messages connection: three aliases.
func threeAliasChannel(keyFields string) string {
	body := strings.Replace(credChannel(keyFields), `"bindings":[`, `"bindings":[{"api":"messages","alias":"gw-api","model":"m1"},`, 1)
	return body
}

// forgetCaches is a manager restart as far as the channel's key goes: nothing read is remembered.
func forgetCaches(s *Service) {
	s.models().ExecChannelState().Mu.Lock()
	s.models().ExecChannelState().At, s.models().ExecChannelState().List = time.Time{}, nil
	s.models().ExecChannelState().Mu.Unlock()
	s.models().InvalidateLauncherListCache("")
}

// A channel's key is the channel's: once it is entered, no pull on any computer, by any alias, before or after a
// restart, and none of the manager's own uses asks a secret provider, which may be locked with nobody there.
func TestChannelPullNeverAsksProvider(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	vault := &fakeLauncherSecrets{keeps: true, values: map[string]string{vaultChannelRef: vaultChannelValue}}
	s.refs = vault
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", threeAliasChannel(`"api_key_reference":"`+vaultChannelRef+`"`)); code != 200 {
		t.Fatal(code, raw)
	}
	vault.mu.Lock()
	vault.away = map[string]bool{vaultChannelRef: true} // locked: any ask fails
	vault.kept = nil                                    // and nothing extmgr kept answers for it
	vault.mu.Unlock()
	asked, _ := vault.noted()

	machines := []string{"mac", "sj-a", "sj-b", "win", "server"}
	for round := 0; round < 2; round++ {
		for _, m := range machines {
			for _, alias := range []string{"gw-claude", "gw-codex", "gw-api"} {
				if l, err := pull(t, s, m, alias, nil); err != nil || l.APIKey != vaultChannelValue {
					t.Fatalf("round %d: %s pulls %s: %q %v", round, m, alias, l.APIKey, err)
				}
			}
		}
		// the manager's own calls (main chat, probe, quota, balance) open the key the same way
		for _, l := range s.models().StoredLaunchers(ctx) {
			if k, err := s.models().OpenManagedKey(ctx, l, l.KeySealed, ""); err != nil || k != vaultChannelValue {
				t.Fatalf("round %d: the manager's own use of %s: %q %v", round, l.Name, k, err)
			}
		}
		forgetCaches(s)
	}
	if now, _ := vault.noted(); vault.channelAsks != 1 || len(now) != len(asked) {
		t.Fatalf("the provider was asked after the save: %d asks, %v", vault.channelAsks, now[len(asked):])
	}
	// No provider at all (a computer with no 1Password, or the extension switched off): the same.
	s.refs = nil
	if l, err := pull(t, s, "sj-a", "gw-codex", nil); err != nil || l.APIKey != vaultChannelValue {
		t.Fatalf("with no provider: %q %v", l.APIKey, err)
	}
}

// The stopgap of a launcher given a Hub-held key folds into a channel with replace_launchers unchanged: the alias
// keeps its name and key (fingerprint), and every computer gets it with no secret provider anywhere.
func TestFoldTempHubKeyLauncher(t *testing.T) {
	s, mux := launcherTestService(t)
	ctx := context.Background()
	const tempKey = "sk-test-temporary-hub-key-0042"
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw-claude","base_url":"https://gw.example.com","model":"m1","api_key":"`+tempKey+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	before, _ := s.models().ManagedNamed(ctx, "gw-claude")
	s.refs = nil // no provider extension at all
	folded := strings.Replace(credChannel(""), `"bindings"`, `"replace_launchers":["gw-claude"],"bindings"`, 1)
	code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", folded)
	if code != 200 || !strings.Contains(raw, `"key_source":"manual"`) || !strings.Contains(raw, `"key_fp_short":"`+s.models().ChannelKeyFingerprint(tempKey)+`"`) {
		t.Fatalf("fold = %d %s", code, raw)
	}
	after, ok := s.models().ManagedNamed(ctx, "gw-claude")
	if !ok || after.ChannelAlias != "gw" || after.KeySealed != before.KeySealed {
		t.Fatalf("the alias took another name or key: %+v", after)
	}
	for _, m := range []string{"mac", "sj-a", "win"} {
		for _, alias := range []string{"gw-claude", "gw-codex"} {
			if l, err := pull(t, s, m, alias, nil); err != nil || l.APIKey != tempKey {
				t.Fatalf("%s pulls %s: %q %v", m, alias, l.APIKey, err)
			}
		}
	}
	want := i18n.T(i18n.Default, "assistant-execution.err_rotate_manual", i18n.Args{"channel": "gw"})
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", ""); code != 400 || !strings.Contains(raw, want) {
		t.Fatalf("rotating a key typed in = %d %s", code, raw)
	}
	if c := storedChannelNamed(t, s, "gw"); c.KeySealed != before.KeySealed {
		t.Fatal("a refused rotation changed the key")
	}
}

// A launcher whose key is a reference folds in as the value read for it (what extmgr kept for the launcher, else its
// provider while the owner saves): the channel keeps the value and the reference, and its computers never ask.
func TestFoldReferenceLauncherKeepsValue(t *testing.T) {
	s, mux := launcherTestService(t)
	vault := &fakeLauncherSecrets{keeps: true, values: map[string]string{vaultChannelRef: vaultChannelValue}}
	s.refs = vault
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw-claude","base_url":"https://gw.example.com","model":"m1","api_key_reference":"`+vaultChannelRef+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	vault.mu.Lock()
	vault.away = map[string]bool{vaultChannelRef: true} // locked now: the fold answers from what was kept
	vault.mu.Unlock()
	folded := strings.Replace(credChannel(""), `"bindings"`, `"replace_launchers":["gw-claude"],"bindings"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", folded); code != 200 {
		t.Fatal(code, raw)
	}
	c := storedChannelNamed(t, s, "gw")
	if openedKey(t, s, c.KeySealed) != vaultChannelValue || openedKey(t, s, c.KeyReferenceSealed) != extension.SealedReference(vaultChannelRef) ||
		c.Credential == nil || c.Credential.Source != models.ChannelKeyReference || c.Credential.Provider != "example-vault" {
		t.Fatalf("folded = %+v %+v", c, c.Credential)
	}
	vault.mu.Lock()
	vault.kept = nil
	vault.mu.Unlock()
	asked, _ := vault.noted()
	for _, m := range []string{"mac", "sj-a", "win"} {
		if l, err := pull(t, s, m, "gw-codex", nil); err != nil || l.APIKey != vaultChannelValue {
			t.Fatalf("%s: %q %v", m, l.APIKey, err)
		}
	}
	if now, _ := vault.noted(); len(now) != len(asked) {
		t.Fatalf("pulls asked: %v", now[len(asked):])
	}
}

// A channel folded in while its launcher's reference could not be read keeps the reference (as before): it is
// answered once for the channel, never per alias or computer, until rotate-key reads it into a value the channel
// keeps. Rotation asks only when asked, replaces the value and fingerprint, moves the revision only when the value is
// another, and a failure leaves the value working.
func TestRotateChannelKey(t *testing.T) {
	s, mux := launcherTestService(t)
	vault := &fakeLauncherSecrets{keeps: true, values: map[string]string{}}
	s.refs = vault
	// gw-claude's key is a reference, saved while it read; then nothing kept and the item gone for a while.
	vault.values[vaultChannelRef] = vaultChannelValue
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/launchers", `{"name":"gw-claude","base_url":"https://gw.example.com","model":"m1","api_key_reference":"`+vaultChannelRef+`"}`); code != 200 {
		t.Fatal(code, raw)
	}
	vault.mu.Lock()
	vault.kept, vault.away = nil, map[string]bool{vaultChannelRef: true}
	vault.mu.Unlock()
	folded := strings.Replace(credChannel(""), `"bindings"`, `"replace_launchers":["gw-claude"],"bindings"`, 1)
	if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw", folded); code != 200 || !strings.Contains(raw, `"key_source":"reference"`) {
		t.Fatal(code, raw)
	}
	if c := storedChannelNamed(t, s, "gw"); c.Credential != nil || c.KeyReferenceSealed != "" {
		t.Fatalf("an unread reference is kept as it was: %+v", c)
	}
	// The provider answers again: the reference is read once for the channel, whichever alias and computer.
	vault.mu.Lock()
	vault.away = nil
	vault.mu.Unlock()
	asked, _ := vault.noted()
	for _, m := range []string{"mac", "sj-a", "win"} {
		for _, alias := range []string{"gw-claude", "gw-codex"} {
			if l, err := pull(t, s, m, alias, nil); err != nil || l.APIKey != vaultChannelValue {
				t.Fatalf("legacy %s %s: %q %v", m, alias, l.APIKey, err)
			}
		}
	}
	if now, _ := vault.noted(); len(now)-len(asked) != 1 || now[len(now)-1] != keptName(vaultChannelRef, "gw", "") {
		t.Fatalf("a channel's reference is asked once, for the channel: %v", now[len(asked):])
	}

	// rotate-key reads it into a value the channel keeps (what the channel holds changed: a value for a reference).
	code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", "")
	if code != 200 || !strings.Contains(raw, `"changed":true`) || !strings.Contains(raw, `"key_source":"reference"`) || strings.Contains(raw, vaultChannelValue) {
		t.Fatalf("rotate = %d %s", code, raw)
	}
	c := storedChannelNamed(t, s, "gw")
	if openedKey(t, s, c.KeySealed) != vaultChannelValue || c.Credential == nil || c.Credential.Fingerprint != s.models().ChannelKeyFingerprint(vaultChannelValue) {
		t.Fatalf("after the first rotation: %+v", c)
	}
	v, _ := s.models().ChannelCatalogView(context.Background())
	if v.Rollbacks[0].Action != "rotate" || v.Rollbacks[0].Channel != "gw" {
		t.Fatalf("the rotation is a rollback point: %+v", v.Rollbacks[0])
	}
	// The same value again: recorded, the revision unmoved, so no computer pulls again.
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", ""); code != 200 || !strings.Contains(raw, `"changed":false`) {
		t.Fatalf("rotate to the same value = %d %s", code, raw)
	}
	if same := storedChannelNamed(t, s, "gw"); same.Rev() != c.Rev() || same.KeySealed == "" {
		t.Fatalf("the same value moved the revision: %+v", same)
	}

	// The secret was rotated at its source: rotate-key takes the new value, and the computers pull it.
	const newValue = "sk-test-from-vault-gw-0002"
	vault.mu.Lock()
	vault.values[vaultChannelRef] = newValue
	vault.mu.Unlock()
	asks := vault.channelAsks
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", `{}`); code != 200 || !strings.Contains(raw, `"changed":true`) {
		t.Fatalf("rotate to a new value = %d %s", code, raw)
	}
	rotated := storedChannelNamed(t, s, "gw")
	if vault.channelAsks != asks+1 || rotated.Credential.Fingerprint == c.Credential.Fingerprint || rotated.Rev() == c.Rev() {
		t.Fatalf("rotation: asks %d, %+v", vault.channelAsks-asks, rotated.Credential)
	}
	if l, err := pull(t, s, "sj-a", "gw-codex", nil); err != nil || l.APIKey != newValue {
		t.Fatalf("after the rotation: %q %v", l.APIKey, err)
	}

	// A failure changes nothing: locked is 503, gone is 409, the value kept goes on working either way.
	vault.mu.Lock()
	vault.away = map[string]bool{vaultChannelRef: true}
	vault.mu.Unlock()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", ""); code != 503 ||
		!strings.Contains(raw, `"launcher_key_unresolved"`) || !strings.Contains(raw, `"kept":true`) || !strings.Contains(raw, `"secret_code":"not_signed_in"`) {
		t.Fatalf("locked = %d %s", code, raw)
	}
	vault.mu.Lock()
	vault.away = nil
	delete(vault.values, vaultChannelRef)
	vault.mu.Unlock()
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", ""); code != 409 || !strings.Contains(raw, `"secret_code":"not_found"`) || !strings.Contains(raw, `"kept":true`) {
		t.Fatalf("gone = %d %s", code, raw)
	}
	if after := storedChannelNamed(t, s, "gw"); after.KeySealed != rotated.KeySealed || after.Updated != rotated.Updated {
		t.Fatal("a failed rotation changed the channel")
	}
	if l, err := pull(t, s, "win", "gw-claude", nil); err != nil || l.APIKey != newValue {
		t.Fatalf("after failed rotations: %q %v", l.APIKey, err)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/nope/rotate-key", ""); code != 404 {
		t.Fatalf("unknown channel = %d %s", code, raw)
	}
	if code, raw := launcherCall(t, mux, "POST", "/api/v1/execution/channels/gw/rotate-key", `{"revision":999}`); code != 409 {
		t.Fatalf("stale revision = %d %s", code, raw)
	}
}
