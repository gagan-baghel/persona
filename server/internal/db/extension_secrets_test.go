package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/secretkey"
)

func secretFixture(t *testing.T, database *DB, id string, keys ...string) (extension.Record, extension.StorageScope) {
	t.Helper()
	at := time.Now().UTC()
	row := extension.Record{ID: id, Source: extension.SourceInstalled, Origin: "market:example/" + id, MarketKey: "fixture-key", Version: "1.0.0",
		Manifest: []byte(`{}`), Enabled: true, NewInstallation: true, InstalledAt: at, UpdatedAt: at,
		Granted: extension.Permissions{Secrets: &extension.SecretsPermission{Keys: keys}}}
	if err := database.PrepareExtensionReinstall(t.Context(), &row); err != nil {
		t.Fatal(err)
	}
	if err := database.PutExtension(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	scope := extension.StorageScope{Plugin: row.StorageKey(), PublicID: id, Run: "fixture-run", InstalledAt: at, UpdatedAt: at, Secrets: row.Granted.Secrets, Start: true}
	if _, err := database.ExtensionStorage(t.Context(), scope, fixtureInitial(), fixtureStorageUpdate("read")); err != nil {
		t.Fatal(err)
	}
	scope.Start = false
	return row, scope
}

func withManagedFixture(ctx context.Context, database *DB, scope extension.StorageScope, use func(*ManagedSecrets) error) error {
	return database.Transaction(ctx, func(tx pgx.Tx) error {
		store, err := OpenManagedSecrets(ctx, tx, scope)
		if err != nil {
			return err
		}
		return use(store)
	})
}

func putManagedFixture(ctx context.Context, database *DB, scope extension.StorageScope, master []byte, key, value string) (wire.SecretsPutResult, error) {
	var result wire.SecretsPutResult
	err := withManagedFixture(ctx, database, scope, func(store *ManagedSecrets) error {
		sealed, err := secretkey.SealWithAAD(master, value, store.AAD(key))
		if err != nil {
			return err
		}
		result, err = store.Put(ctx, key, sealed, true)
		return err
	})
	return result, err
}

func TestManagedSecretsAtomicInitializationAndFences(t *testing.T) {
	database := open(t)
	ctx := t.Context()
	row, scope := secretFixture(t, database, "managed-race", "vault_key", "second")
	cleanupStorageFixture(t, database, row.ID)
	master := mustKey(t)
	var runners sync.WaitGroup
	var results [12]wire.SecretsPutResult
	for index := range results {
		runners.Go(func() {
			result, err := putManagedFixture(ctx, database, scope, master, "vault_key", fmt.Sprintf("candidate-%d", index))
			if err != nil {
				t.Error(err)
			}
			results[index] = result
		})
	}
	runners.Wait()
	winner := -1
	for index, result := range results {
		if result.Created {
			if winner >= 0 {
				t.Fatal("multiple initializers won")
			}
			winner = index
		}
		if result.UpdatedAt.IsZero() || !result.UpdatedAt.Equal(results[0].UpdatedAt) {
			t.Fatal("initializers did not observe one committed timestamp")
		}
	}
	if winner < 0 {
		t.Fatal("no winner")
	}
	if err := withManagedFixture(ctx, database, scope, func(store *ManagedSecrets) error {
		sealed, _, err := store.Get(ctx, "vault_key")
		if err != nil || strings.Contains(sealed, "candidate-") {
			return errors.New("expected only ciphertext")
		}
		plain, err := secretkey.OpenWithAAD(master, sealed, store.AAD("vault_key"))
		if err != nil || plain != fmt.Sprintf("candidate-%d", winner) {
			return errors.New("losing initializer overwrote the winner")
		}
		if _, err := secretkey.OpenWithAAD(master, sealed, store.AAD("second")); err == nil {
			return errors.New("changed key name opened ciphertext")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*extension.StorageScope){
		func(stale *extension.StorageScope) { stale.Run = "former" },
		func(stale *extension.StorageScope) { stale.InstalledAt = stale.InstalledAt.Add(time.Second) },
		func(stale *extension.StorageScope) { stale.UpdatedAt = stale.UpdatedAt.Add(time.Second) },
		func(stale *extension.StorageScope) {
			stale.Secrets = &extension.SecretsPermission{Keys: []string{"other"}}
		},
		func(stale *extension.StorageScope) { stale.Owner = true },
	} {
		stale := scope
		change(&stale)
		if err := withManagedFixture(ctx, database, stale, func(*ManagedSecrets) error { return nil }); err == nil {
			t.Fatal("invalid process scope admitted")
		}
	}
	scope.Secrets = &extension.SecretsPermission{Keys: []string{"second"}}
	if _, err := database.pool.Exec(ctx, `UPDATE plugins SET granted=$2 WHERE id=$1`, row.StorageKey(), extension.Permissions{Secrets: scope.Secrets}); err != nil {
		t.Fatal(err)
	}
	if err := withManagedFixture(ctx, database, scope, func(store *ManagedSecrets) error {
		list, err := store.List(ctx)
		if err != nil || len(list.Keys) != 0 {
			return errors.New("a removed grant was still visible")
		}
		if _, _, err := store.Get(ctx, "vault_key"); !errors.Is(err, extension.ErrStorageDenied) {
			return errors.New("a removed grant was still readable")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := database.pool.Exec(ctx, `UPDATE plugins SET enabled=false WHERE id=$1`, row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := putManagedFixture(ctx, database, scope, master, "second", "disabled"); !errors.Is(err, extension.ErrStorageScope) {
		t.Fatal("disabled installation still has access", err)
	}
}

func TestManagedSecretsRotationAndExplicitRestore(t *testing.T) {
	ctx := t.Context()
	database, err := Open(ctx, migratedDatabase(t, ManagerSet), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	old, next := mustKey(t), mustKey(t)
	row, scope := secretFixture(t, database, "managed-retained", "vault_key")
	_, other := secretFixture(t, database, "managed-other", "vault_key")
	for _, target := range []extension.StorageScope{scope, other} {
		if _, err := putManagedFixture(ctx, database, target, old, "vault_key", "fixture-"+target.Plugin); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.DeleteExtensionRecordRetainingData(ctx, row, true); err != nil {
		t.Fatal(err)
	}
	values, err := database.SealedValues(ctx)
	if err != nil || len(values) != 2 {
		t.Fatal("rotation inventory", len(values), err)
	}
	for _, value := range values {
		if _, err := secretkey.OpenWithAAD(old, value.Sealed, value.AAD); err != nil {
			t.Fatal("missing context in rotation inventory")
		}
	}
	report, err := database.ResealSecrets(ctx, reseal(next, old), "", nil)
	if err != nil || report.Resealed != 2 || len(report.Unreadable) != 0 {
		t.Fatal("rotation skipped active or retained secrets", report, err)
	}
	_, fresh := secretFixture(t, database, row.ID, "vault_key")
	if err := withManagedFixture(ctx, database, fresh, func(store *ManagedSecrets) error {
		keys, err := store.List(ctx)
		if err != nil || len(keys.Keys) != 0 {
			return errors.New("reinstall inherited retained keys")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	owner := fresh
	owner.Owner = true
	spaces, err := database.RetainedExtensionStorage(ctx, owner)
	if err != nil || len(spaces) != 1 {
		t.Fatal("retention metadata", err)
	}
	restore := func() error {
		return database.RestoreExtensionStorage(ctx, owner, spaces[0].ID, "fixture-request", "fixture-hash", fixtureInitial(), fixtureStorageUpdate("read"))
	}
	if _, err := putManagedFixture(ctx, database, fresh, next, "vault_key", "new-installation"); err != nil {
		t.Fatal(err)
	}
	if err := restore(); !errors.Is(err, extension.ErrStorageScope) {
		t.Fatal("restore did not protect an occupied destination", err)
	}
	if err := withManagedFixture(ctx, database, fresh, func(store *ManagedSecrets) error {
		_, err := store.Delete(ctx, "vault_key")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	fresh.Start = true
	if _, err := database.ExtensionStorage(ctx, fresh, fixtureInitial(), fixtureStorageUpdate("read")); err != nil {
		t.Fatal(err)
	}
	fresh.Start = false
	var sealed string
	if err := withManagedFixture(ctx, database, fresh, func(store *ManagedSecrets) error {
		var err error
		sealed, _, err = store.Get(ctx, "vault_key")
		if err != nil {
			return err
		}
		plain, err := secretkey.OpenWithAAD(next, sealed, store.AAD("vault_key"))
		if err != nil || plain != "fixture-"+row.ID {
			return errors.New("explicit restore did not preserve the rotated key")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := withManagedFixture(ctx, database, other, func(store *ManagedSecrets) error {
		_, err := secretkey.OpenWithAAD(next, sealed, store.AAD("vault_key"))
		if err == nil {
			return errors.New("another installation opened the restored key")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
