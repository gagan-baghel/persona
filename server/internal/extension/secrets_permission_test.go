package extension

import (
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestManagedSecretsPermission(t *testing.T) {
	parse := func(grant string) (*Manifest, error) {
		return Parse([]byte(strings.Replace(exampleManifest, `"permissions": {`, `"permissions": {"secrets":`+grant+`,`, 1)))
	}
	for _, invalid := range []string{`{}`, `{"keys":[]}`, `{"keys":["*"]}`, `{"keys":["vault/*"]}`, `{"keys":["../vault"]}`, `{"keys":["a","a"]}`, `{"keys":["a"],"patterns":["*"]}`, `{"keys":["` + strings.Repeat("a", 129) + `"]}`} {
		if _, err := parse(invalid); err == nil {
			t.Errorf("accepted invalid grant %s", invalid)
		}
	}
	manifest, err := parse(`{"keys":["vault_key","profile/key"]}`)
	if err != nil {
		t.Fatal(err)
	}
	grant := manifest.Permissions.Secrets
	if !grant.Allows("profile/key") || grant.Allows("profile/Key") || grant.Allows("vault_key/other") || (*SecretsPermission)(nil).Allows("vault_key") {
		t.Fatal("secret access was not an exact, case-sensitive grant")
	}
	keys := make([]string, 33)
	for index := range keys {
		keys[index] = "key-" + strconv.Itoa(index)
	}
	if (&SecretsPermission{Keys: keys[:32]}).validate() != nil || (&SecretsPermission{Keys: keys}).validate() == nil {
		t.Fatal("expected a maximum of 32 distinct keys")
	}
}

func TestManagedSecretsConsent(t *testing.T) {
	manifest := func(keys ...string) *Manifest {
		return &Manifest{Permissions: Permissions{Secrets: &SecretsPermission{Keys: keys}}}
	}
	old, next := manifest("vault_key"), manifest("vault_key", "new_key")
	current := &Extension{Full: old, Record: Record{Granted: old.Permissions}}
	if !MorePermissions(current, next) || !AutoUpgradeNeedsConsent(current, next) || Digest(old) == Digest(next) || Digest(next) != Digest(manifest("new_key", "vault_key")) {
		t.Fatal("adding a managed key must require consent, reordering must not")
	}
	if !next.Permissions.Covers(old.Permissions) || (Permissions{HubAPI: true, Storage: &StoragePermission{Keys: []string{"vault_key"}}}).Covers(old.Permissions) {
		t.Fatal("unrelated authority covered a managed secret or narrowing expanded access")
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.Ja, i18n.ZhHans} {
		all, added := ExplainIn(lang, next), AddedIn(lang, old, next)
		if len(all) != 1 || len(added) != 1 || !strings.Contains(all[0].Detail, "vault_key") || strings.Contains(added[0].Detail, "vault_key") || !strings.Contains(added[0].Detail, "new_key") || strings.Contains(added[0].Title, "extension-permissions.") {
			t.Fatalf("%s: all=%v added=%v", lang, all, added)
		}
	}
}
