package extmgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/rpc"
)

func managedProcess(t *testing.T, database *db.DB) (*Manager, *host.Proc) {
	t.Helper()
	at := time.Now().UTC().Truncate(time.Microsecond)
	manifest := json.RawMessage(`{"manifest_version":1,"id":"fixture-storage","name":"Managed fixture","version":"1.0.0","engines":{"extension_protocol":1},"runtime":{"command":"fixture"},"permissions":{"secrets":{"keys":["vault_key","second"]}},"contributes":{"ui":[{"id":"home","title":"Fixture","placement":"extension_page"}]}}`)
	parsed, err := extension.Parse(manifest)
	if err != nil {
		t.Fatal(err)
	}
	row := extension.Record{ID: parsed.ID, Source: extension.SourceInstalled, Version: parsed.Version, Manifest: manifest, Enabled: true,
		InstalledAt: at, UpdatedAt: at, Granted: parsed.Permissions, GrantedDigest: extension.Digest(parsed)}
	if err := database.PutExtension(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	return managedProcessForRow(t, database, row)
}

func managedProcessForRow(t *testing.T, database *db.DB, row extension.Record) (*Manager, *host.Proc) {
	t.Helper()
	manager := newTestManager(t)
	manager.store, manager.opts.Store = database, database
	root := extensionsRoot(manager.cfg.dir, manager.logf)
	mustWrite(t, filepath.Join(root, "installed", row.StorageKey(), row.Version, extension.ManifestFile), string(row.Manifest))
	startTestExtensions(t, manager)
	program, adapter, facade := storageAdapterProgram(t)
	return manager, startStorageTestProcess(t, manager, program, adapter, facade)
}

func TestManagedSecretsProcessPostgres(t *testing.T) {
	database := isolatedExtensionStore(t)
	manager, process := managedProcess(t, database)
	ctx := t.Context()
	program := manager.extensions.reg.SnapshotExact("fixture-storage")
	if !process.Spec().PrivateOutput {
		t.Fatal("managed program logs are not private")
	}
	_, err := manager.extensions.secretsCall(ctx, program, "secrets.list", json.RawMessage(`{}`))
	storageExpectCode(t, err, extension.CodePermissionDenied)
	key := wire.SecretsKeyParams{Key: "vault_key"}
	put := wire.SecretsPutParams{Key: key.Key, Value: "synthetic-private-material", IfAbsent: true}
	var written wire.SecretsPutResult
	if _, err := manager.secret.Key(); err != nil {
		t.Fatal(err)
	}
	storageExpectCode(t, storageProcessCall(t, process, "storage.request", wire.StorageEmptyParams{}, nil), extension.CodePermissionDenied)
	storageExpectCode(t, storageProcessCall(t, process, "secrets.get", wire.SecretsKeyParams{Key: "other"}, nil), extension.CodePermissionDenied)
	storageExpectCode(t, storageProcessCall(t, process, "secrets.list", map[string]string{"plugin": "other"}, nil), "invalid_params")
	storageExpectCode(t, storageProcessCall(t, process, "secrets.put", wire.SecretsPutParams{Key: key.Key, Value: strings.Repeat("é", 8193)}, nil), "invalid_params")
	var get wire.SecretsGetResult
	if err := storageProcessCall(t, process, "secrets.get", key, &get); err != nil || get.Exists || get.Value != "" || !get.UpdatedAt.IsZero() {
		t.Fatal("unexpected absent result", err)
	}
	if err := storageProcessCall(t, process, "secrets.put", put, &written); err != nil || !written.Created || written.UpdatedAt.IsZero() {
		t.Fatal("initial write failed", err)
	}
	stamp := written.UpdatedAt
	other := wire.SecretsPutParams{Key: key.Key, Value: "second-candidate", IfAbsent: true}
	if err := storageProcessCall(t, process, "secrets.put", other, &written); err != nil || written.Created || !written.UpdatedAt.Equal(stamp) {
		t.Fatal("conditional write replaced the winner", err)
	}
	if err := storageProcessCall(t, process, "secrets.get", key, &get); err != nil || !get.Exists || get.Value != put.Value || !get.UpdatedAt.Equal(stamp) {
		t.Fatal("winner could not be read", err)
	}
	var list json.RawMessage
	if err := storageProcessCall(t, process, "secrets.list", wire.SecretsListParams{}, &list); err != nil || wire.ValidateResult("secrets.list", list) != nil || strings.Contains(string(list), put.Value) || !strings.Contains(string(list), key.Key) {
		t.Fatal("expected key metadata only", err)
	}
	var sealed, state string
	if err := database.QueryRow(ctx, `SELECT s.sealed,b.state::text FROM extension_secrets s JOIN extension_storage_spaces b ON b.id=s.space_id WHERE s.plugin=$1 AND s.key_name=$2`, program.Record.StorageKey(), key.Key).Scan(&sealed, &state); err != nil || sealed == "" || strings.Contains(sealed, put.Value) || strings.Contains(state, put.Value) || strings.Contains(state, sealed) {
		t.Fatal("managed value was not isolated", err)
	}
	other.Key, other.IfAbsent = "second", false
	if err := storageProcessCall(t, process, "secrets.put", other, &written); err != nil || !written.Created {
		t.Fatal("second key failed", err)
	}
	other.Value = strings.Repeat("é", 8192)
	if err := storageProcessCall(t, process, "secrets.put", other, &written); err != nil || written.Created {
		t.Fatal("16 KiB replacement failed", err)
	}
	if err := database.Transaction(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE extension_secrets SET sealed=$1 WHERE plugin=$2 AND key_name=$3`, sealed, program.Record.StorageKey(), other.Key)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	second := wire.SecretsKeyParams{Key: other.Key}
	err = storageProcessCall(t, process, "secrets.get", second, nil)
	var public *rpc.Error
	if !errors.As(err, &public) || public.Code != "secrets_unavailable" || strings.Contains(err.Error(), sealed) || strings.Contains(err.Error(), put.Value) || strings.Contains(err.Error(), "authentication") {
		t.Fatal("substituted ciphertext did not fail privately")
	}
	var deleted wire.SecretsDeleteResult
	for _, expect := range []bool{true, false} {
		if err := storageProcessCall(t, process, "secrets.delete", second, &deleted); err != nil || deleted.Deleted != expect {
			t.Fatal("delete failed", err)
		}
	}
	secondManager, replacement := managedProcessForRow(t, database, program.Record)
	if _, err := secondManager.secret.Key(); err != nil {
		t.Fatal(err)
	}
	if err := storageProcessCall(t, replacement, "secrets.list", wire.SecretsListParams{}, &list); err != nil {
		t.Fatal(err)
	}
	storageExpectCode(t, storageProcessCall(t, process, "secrets.get", key, nil), "storage_retired")
}

func TestManagedSecretsNoSealingKeyPostgres(t *testing.T) {
	database := isolatedExtensionStore(t)
	manager, process := managedProcess(t, database)
	put := wire.SecretsPutParams{Key: "vault_key", Value: "must-not-be-persisted"}
	for _, invalid := range []bool{false, true} {
		if invalid {
			if err := os.WriteFile(manager.secretKeyPath(), []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		storageExpectCode(t, storageProcessCall(t, process, "secrets.put", put, nil), "secrets_unavailable")
	}
	var count int
	if err := database.QueryRow(t.Context(), `SELECT count(*) FROM extension_secrets`).Scan(&count); err != nil || count != 0 {
		t.Fatal("unsealed write reached the database", err)
	}
}
