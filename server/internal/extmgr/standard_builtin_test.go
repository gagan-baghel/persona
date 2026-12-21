package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extmgr/testdata/standard"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const standardID = "fixture-standard"
const standardModule = "fixture-module"

func standardFixture() builtinext.StandardExtension {
	return builtinext.StandardExtension{
		Module:           standardModule,
		Subcommand:       "run-fixture",
		Summary:          "Run fixture",
		Manifest:         standard.Manifest,
		Locales:          map[string][]byte{"ja": []byte(`{"name":"Fixture JA","ui":{"home":"Home JA"}}`)},
		Run:              standard.Run,
		EnabledByDefault: true,
	}
}

func TestStandardBuiltinValidation(t *testing.T) {
	manager := newTestManager(t)
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	for _, invalid := range []struct{ old, replacement string }{
		{`"version"`, `"unknown"`}, {`"string"`, `"invalid-schema"`},
		{`"extension_protocol": 1`, `"extension_protocol": 99`}, {`"command": "fixture"`, `"command": "../fixture"`},
	} {
		desc := standardFixture()
		desc.Manifest = bytes.Replace(desc.Manifest, []byte(invalid.old), []byte(invalid.replacement), 1)
		if err := manager.addStandardBuiltin(registry, desc); err == nil {
			t.Errorf("accepted %s", invalid.replacement)
		}
	}
	desc := standardFixture()
	desc.Locales["ja"] = []byte(`{"name":1}`)
	if err := manager.addStandardBuiltin(registry, desc); err == nil || registry.Get(standardID) != nil {
		t.Fatal("invalid translations left a partial registration")
	}
	desc = standardFixture()
	desc.DisableBuiltinHandoff = true
	if err := manager.addStandardBuiltin(registry, desc); err != nil || registry.CanHandoffBuiltin(standardID) {
		t.Fatalf("handoff opt-out: %v", err)
	}
	if err := manager.addStandardBuiltin(registry, standardFixture()); err == nil || registry.CanHandoffBuiltin(standardID) {
		t.Fatal("duplicate registration changed the original handoff policy")
	}
}

func TestStandardBuiltinDefaults(t *testing.T) {
	manager := newTestManager(t)
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	desc := builtinext.StandardExtension{Subcommand: "run-fixture", Manifest: standard.Manifest, Run: standard.Run}
	if err := manager.addStandardBuiltin(registry, desc); err != nil {
		t.Fatal(err)
	}
	if installed := registry.Get(standardID); installed == nil || installed.Record.Enabled || !registry.CanHandoffBuiltin(standardID) {
		t.Fatal("a standard built-in should start disabled and allow official handoff")
	}
}

func TestStandardBuiltinKeepsPreexistingMarketInstall(t *testing.T) {
	standards := builtinext.StandardExtensions(moduleswitch.Set{})
	for _, id := range []string{githubwire.ID, mailID} {
		t.Run(id, func(t *testing.T) {
			i := slices.IndexFunc(standards, func(desc builtinext.StandardExtension) bool { return desc.Module == id })
			if i < 0 {
				t.Skip("the standard built-in is absent from this build")
			}
			h := newTestManager(t)
			off := slices.DeleteFunc(h.modules().IDs(), func(module string) bool { return module == id })
			h.SyncModules(moduleswitch.Off(off...))
			store := newExtensionStore()
			h.store = store
			h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
			h.extensions.reg = extension.NewRegistry(h.extensions.root, store, nil, h.build.Number)
			h.extensions.reg.TriageRulesExempt = func(m *extension.Manifest, _ extension.Source, official bool) bool {
				return official && githubHandoff(m)
			}
			key := newMarketKey(t)
			useOfficialMarket(t, "github:example/plugins", key.text)
			manifest, err := extension.Parse(standards[i].Manifest)
			if err != nil {
				t.Fatal(err)
			}
			manifest.Runtime.Command = extension.Command{Path: id} // signedProvider writes the program as <id>
			raw, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			// Install into an empty registry to reproduce a package installed before the built-in was available.
			installed := signedProvider(t, h, key, id, "0.5.7", raw)
			market, ok := h.moduleMarket(t.Context(), extension.FromMarket(installed.Record.Origin))
			if !ok || installed.Record.VerifiedProvenance(market) != extension.OfficialSigned() || installed.Record.BuiltinPredecessor {
				t.Fatal("expected an independent installation verified by the official market")
			}

			h.connectors = connector.NewRegistry(nil)
			h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
			h.extensions.sandboxes.noDefault = true
			h.attachExtensions(t.Context())
			if hp := h.extensions.get(id); hp != nil {
				t.Cleanup(hp.stop)
			}
			t.Cleanup(func() { h.connectors.RemoveAndWait(id) })
			got := h.extensions.reg.SnapshotExact(id)
			if got == nil {
				t.Fatal("installation missing after startup")
			}
			if got.Record.Source != extension.SourceInstalled || got.Record.Version != installed.Record.Version ||
				!got.Record.Enabled || got.Problem != "" {
				t.Fatalf("loaded %s %s with enabled=%v and problem %q, want the enabled market installation",
					got.Record.Source, got.Record.Version, got.Record.Enabled, got.Problem)
			}
			if got.Record.BuiltinPredecessor || !got.Record.InstalledAt.Equal(installed.Record.InstalledAt) {
				t.Fatal("startup turned the independent installation into a built-in successor")
			}
			if _, err := h.extensions.reg.Rollback(t.Context(), id, "owner"); !errors.Is(err, extension.ErrNoRollback) {
				t.Fatalf("independent package acquired a rollback target: %v", err)
			}
			if id == githubwire.ID {
				checkModuleConnectorCatalog(t, h, id, extension.SourceInstalled)
			}
		})
	}
}

func TestStandardBuiltinGrantDeltaPostgres(t *testing.T) {
	manager := newTestManager(t)
	store := isolatedExtensionStore(t)
	manager.store, manager.opts.Store = store, store
	manager.extensions = newExtensionsWith(manager.cfg.dir, nil, manager.logf, manager)
	ctx := t.Context()
	load := func(version, extra string) *extension.Registry {
		t.Helper()
		registry := extension.NewRegistry(t.TempDir(), store, nil, 0)
		desc := standardFixture()
		desc.Manifest = bytes.Replace(desc.Manifest, []byte("1.0.0"), []byte(version), 1)
		desc.Manifest = bytes.Replace(desc.Manifest, []byte(`"storage":`), []byte(extra+`"storage":`), 1)
		if err := manager.addStandardBuiltin(registry, desc); err != nil {
			t.Fatal(err)
		}
		if err := registry.Load(ctx); err != nil {
			t.Fatal(err)
		}
		return registry
	}
	registry := load("1.0.0", "")
	before := registry.Snapshot(standardID).Record
	config := []byte(`{"label":"saved"}`)
	if err := registry.SetConfig(ctx, standardID, config, "owner"); err != nil {
		t.Fatal(err)
	}
	registry = load("1.1.0", "")
	current := registry.Snapshot(standardID).Record
	if !current.Enabled || current.Version != "1.1.0" || !sameValue(current.Config, config) || current.GrantedDigest != before.GrantedDigest || current.InstalledAt.UnixMicro() != before.InstalledAt.UnixMicro() {
		t.Fatal("unchanged scope did not upgrade in place")
	}
	checkStandardInstallation(t, manager, registry.Snapshot(standardID))
	seed := storage.NewSeed(current.Granted.Storage)
	if err := seed.Put("state", []byte("history")); err != nil {
		t.Fatal(err)
	}
	initial, err := seed.Encode()
	if err != nil {
		t.Fatal(err)
	}
	scope := extension.StorageScope{Plugin: standardID, PublicID: standardID, InstalledAt: current.InstalledAt, UpdatedAt: current.UpdatedAt, Granted: current.Granted.Storage, Run: "fixture", Start: true}
	if _, err := store.ExtensionStorage(ctx, scope, initial, func(data json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
		return data, nil, false, nil
	}); err != nil {
		t.Fatal(err)
	}
	const added = `"network":["example.org"],`
	registry = load("1.2.0", added)
	approved := registry.Snapshot(standardID)
	if !approved.Record.Enabled || len(approved.Record.Granted.Network) != 0 || len(approved.Manifest.Permissions.Network) != 0 || approved.Record.GrantedDigest != before.GrantedDigest {
		t.Fatal("expanded manifest changed the running grant without consent")
	}
	if err := registry.SetEnabled(ctx, standardID, false, "owner"); err != nil {
		t.Fatal(err)
	}
	registry = load("1.2.0", added)
	manager.extensions.reg = registry
	slot, err := manager.BuiltinInstallation(ctx, standardID)
	if err != nil || slot.Enabled() {
		t.Fatalf("disabled installation: %v", err)
	}
	if data, err := slot.Archive(ctx, "state", nil); err != nil || string(data) != "history" {
		t.Fatalf("disabled archive lost its persisted scope: %q, %v", data, err)
	}
	if err := registry.SetEnabled(ctx, standardID, true, "owner"); err != nil || len(registry.Snapshot(standardID).Record.Granted.Network) != 0 {
		t.Fatalf("ordinary enable changed the grant: %v", err)
	}
	code, response := call(t, manager.routes(), "GET", "/api/v1/extensions/"+standardID+"/-/", manager.cfg.Token, "")
	var detail ExtensionDetail
	raw, err := json.Marshal(response)
	if code != 200 || err != nil || json.Unmarshal(raw, &detail) != nil {
		t.Fatalf("reading owner approval detail: %d %v", code, response)
	}
	if detail.PendingVersion != "1.2.0" || detail.PendingDigest == "" || len(detail.PendingPermissions) != 1 || detail.PendingPermissions[0].Key != "network" {
		t.Fatalf("expected only the new network grant: %+v", detail.PendingPermissions)
	}
	const path = "/api/v1/extensions/" + standardID + "/-/upgrade"
	body := fmt.Sprintf(`{"approve_builtin":true,"permissions_digest":%q}`, detail.PendingDigest)
	if code, _ := call(t, manager.routes(), "POST", path, deviceToken("dev_phone", roleFull), body); code != 403 {
		t.Fatalf("non-owner approval: %d", code)
	}
	if code, _ := call(t, manager.routes(), "POST", path, manager.cfg.Token, `{"approve_builtin":true,"permissions_digest":"stale"}`); code != 409 {
		t.Fatalf("stale approval: %d", code)
	}
	if code, out := call(t, manager.routes(), "POST", path, manager.cfg.Token, body); code != 200 {
		t.Fatal(code, out)
	}
	registry = load("1.2.0", added)
	updated := registry.Snapshot(standardID)
	if updated.PendingBuiltin != nil || !updated.Record.Enabled || !sameValue(updated.Record.Config, config) || !slices.Equal(updated.Record.Granted.Network, []string{"example.org"}) || updated.Record.GrantedDigest != detail.PendingDigest {
		t.Fatal("owner approval did not survive reload")
	}
	if err := registry.SetEnabled(ctx, standardID, false, "owner"); err != nil {
		t.Fatal(err)
	}
	registry = load("1.3.0", "")
	manager.extensions.reg = registry
	slot, err = manager.BuiltinInstallation(ctx, standardID)
	if err != nil || slot.Enabled() {
		t.Fatalf("disabled installation after narrowing: %v", err)
	}
	if data, err := slot.Archive(ctx, "state", nil); err != nil || string(data) != "history" {
		t.Fatalf("narrowing broke a dormant archive: %q, %v", data, err)
	}
	if err := slot.SetEnabled(ctx, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if active := registry.Snapshot(standardID); active.Record.Version != "1.3.0" || len(active.Record.Granted.Network) != 0 || active.PendingBuiltin != nil {
		t.Fatal("enabling did not apply the narrower contract")
	}
}

func TestStandardBuiltinRejectsFullHub(t *testing.T) {
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	desc := standardFixture()
	desc.Manifest = bytes.Replace(desc.Manifest, []byte(`"storage":`), []byte(`"hub_api":true,"storage":`), 1)
	if err := newTestManager(t).addStandardBuiltin(registry, desc); err == nil || registry.Get(standardID) != nil {
		t.Fatal("standard built-in accepted legacy full hub access")
	}
}

type standardStore struct {
	*marketTestStore
	*storageMemory
}

func TestStandardBuiltinStorageBoundary(t *testing.T) {
	manifest, err := extension.Parse(standard.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	if err := registry.AddBuiltin(manifest, "", true); err != nil {
		t.Fatal(err)
	}
	legacy := registry.SnapshotExact(standardID)
	legacy.Record.InstalledAt, legacy.Record.UpdatedAt = time.Now(), time.Now()
	if _, err := (&extensions{}).storageScope(legacy, "legacy-run"); !errors.Is(err, storage.ErrDenied) {
		t.Fatalf("legacy built-in obtained business storage: %v", err)
	}
}

func checkStandardInstallation(t *testing.T, manager *Manager, current *extension.Extension) {
	t.Helper()
	rows, err := manager.store.(extension.Store).Extensions(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(rows, func(row extension.Record) bool { return row.ID == standardID })
	if index < 0 {
		t.Fatal("missing plugins row before business storage access")
	}
	row := rows[index]
	if !row.Enabled || row.Source != current.Record.Source || row.StorageKey() != standardID || row.UpdatedAt.IsZero() ||
		row.InstalledAt.UnixMicro() != current.Record.InstalledAt.UnixMicro() || row.UpdatedAt.UnixMicro() != current.Record.UpdatedAt.UnixMicro() {
		t.Fatalf("persisted %s installation does not match the active runtime", current.Record.Source)
	}
	if row.GrantedDigest != extension.Digest(current.Full) || row.Granted.Storage == nil || !slices.Equal(row.Granted.Storage.Keys, []string{"state"}) {
		t.Fatal("persisted grants do not match the standard package")
	}
}

func renderStandard(t *testing.T, manager *Manager, key, state string) (wire.View, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	runtime := manager.extensions.get(standardID)
	if runtime == nil || runtime.proc == nil {
		t.Fatalf("missing process: %+v", runtime)
	}
	var view wire.View
	err := runtime.proc.Call(ctx, "ui.render", wire.UIParams{Contribution: "home", UIVersion: 6, State: state, Values: map[string]string{"key": key}}, &view)
	return view, err
}

func TestStandardBuiltinLifecycle(t *testing.T) {
	if os.Getenv("PERSONA_TEST_STANDARD_HOST") == "" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStandardBuiltinLifecycle$", "-test.v")
		cmd.Env = append(os.Environ(), "PERSONA_TEST_STANDARD_HOST=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("isolated host: %v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	desc := standardFixture()
	builtinext.RegisterStandard(desc)
	t.Setenv("STANDARD_FIXTURE_PRIVATE", "manager-only")
	manager := newTestManagerWithModules(t, moduleswitch.Set{})
	if base := os.Getenv(dbtest.Env); base != "" {
		own, drop, err := dbtest.Own(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(drop)
		t.Setenv(dbtest.Env, own)
		database := storagePostgres(t)
		manager.store, manager.opts.Store = database, database
	} else {
		initial, err := json.Marshal(storage.NewState())
		if err != nil {
			t.Fatal(err)
		}
		store := &standardStore{&marketTestStore{newExtensionStore()}, &storageMemory{data: initial}}
		manager.store, manager.opts.Store = store, store
	}
	startTestExtensions(t, manager)
	registry := manager.extensions.reg
	compiled := registry.SnapshotExact(standardID)
	if compiled == nil || !registry.CanHandoffBuiltin(standardID) || compiled.Record.InstalledAt.IsZero() ||
		compiled.L10n.UITitle(i18n.Ja, "home", "") != "Home JA" || !slices.Equal(compiled.Manifest.Items("ui"), []string{"home"}) {
		t.Fatalf("standard built-in not mounted with its defaults: %+v", compiled)
	}
	dataDir := registry.DataDir(standardID)
	check := func(source, title, write, want string) {
		t.Helper()
		current := registry.SnapshotExact(standardID)
		if current == nil || current.Record.Source != source || current.Record.StorageKey() != standardID || current.Record.InstalledAt.UnixMicro() != compiled.Record.InstalledAt.UnixMicro() {
			t.Fatalf("installation changed: %+v", current)
		}
		checkStandardInstallation(t, manager, current)
		view, err := renderStandard(t, manager, "state", write)
		if err != nil || view.Title != title || view.State != want || view.Fallback != dataDir {
			t.Fatalf("%s: got %+v, %v", source, view, err)
		}
		_, err = renderStandard(t, manager, "private", "")
		storageExpectCode(t, err, extension.CodePermissionDenied)
	}
	check(extension.SourceBuiltin, "1.0.0:fresh", "before", "before")
	t.Run("ProcessGeneration", func(t *testing.T) {
		proc := manager.extensions.get(standardID).proc
		release := proc.Hold()
		defer release()
		before, ok := BindInstallation(t.Context(), manager, standardID)
		if !ok || !before.Current(t.Context()) {
			t.Fatal("running installation did not bind")
		}
		generation := proc.Generation()
		proc.Restart()
		waitLong(t, "replacement process", func() bool { return proc.Generation() > generation })
		after, ok := BindInstallation(t.Context(), manager, standardID)
		if !ok || !after.Current(t.Context()) || !before.SamePackage(after) || before.Current(t.Context()) {
			t.Fatal("restart must invalidate only the original binding")
		}
	})
	if os.Getenv(dbtest.Env) != "" {
		t.Run("PostgresRunFence", func(t *testing.T) {
			replacement := newTestManagerWithModules(t, moduleswitch.Set{})
			other := storagePostgres(t)
			replacement.store, replacement.opts.Store = other, other
			startTestExtensions(t, replacement)
			checkStandardInstallation(t, replacement, compiled)
			if view, err := renderStandard(t, replacement, "state", ""); err != nil || view.State != "before" {
				t.Fatalf("replacement lost committed state: %+v, %v", view, err)
			}
			_, err := renderStandard(t, manager, "state", "stale")
			storageExpectCode(t, err, "storage_retired")
		})
	}
	if err := registry.SetEnabled(t.Context(), standardID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if runtime := manager.extensions.get(standardID); runtime != nil && runtime.proc != nil {
		t.Fatal("disabled extension retained its process")
	}
	if err := registry.SetEnabled(t.Context(), standardID, true, "test"); err != nil {
		t.Fatal(err)
	}
	check(extension.SourceBuiltin, "1.0.0:fresh", "", "before")
	if err := registry.SetConfig(t.Context(), standardID, []byte(`{"label":"saved"}`), "test"); err != nil {
		t.Fatal(err)
	}
	cycleModule := func() {
		t.Helper()
		manager.SyncModules(moduleswitch.Off(standardModule))
		registry = restartExtensions(manager)
		manager.startExtensions(t.Context())
		if registry.Get(standardID) != nil || manager.extensions.get(standardID) != nil || !slices.Contains(registry.DormantKeys(), standardID) {
			t.Fatal("disabled module exposed or lost the installation")
		}
		manager.SyncModules(moduleswitch.Set{})
		registry = restartExtensions(manager)
		manager.startExtensions(t.Context())
	}
	cycleModule()
	check(extension.SourceBuiltin, "1.0.0:saved", "", "before")
	dir := t.TempDir()
	manifest := bytes.Replace(standard.Manifest, []byte("1.0.0"), []byte("2.0.0"), 1)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), manifest, 0644); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nexec %q run-fixture 2.0.0\n", selfExecutable())
	if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Preview(t.Context(), "dir:"+dir, standardID); err == nil {
		t.Fatal("unsigned package could take the built-in slot")
	}
	marketID := stageOfficialVoice(t, manager, deviceToken("dev_phone", roleFull), dir)
	record, entry, err := manager.marketEntry(marketID, standardID)
	if err != nil || !manager.builtinMarketUpgrade(record, entry) {
		t.Fatalf("official stdio upgrade not offered: %v", err)
	}
	market, err := manager.market(record)
	if err != nil {
		t.Fatal(err)
	}
	handoff := func() {
		t.Helper()
		if err := manager.marketsLoad(t.Context()); err != nil {
			t.Fatal(err)
		}
		preview, err := registry.PreviewMarket(t.Context(), market, marketID, entry, standardID)
		if err != nil {
			t.Fatal(err)
		}
		installed, err := registry.UpgradePlan(t.Context(), standardID, preview.ID, preview.Digest, nil, "test")
		if err != nil || !installed.Record.VerifiedBuiltinPredecessor() {
			t.Fatalf("official handoff failed: %v", err)
		}
	}
	handoff()
	check(extension.SourceInstalled, "2.0.0:saved", "", "before")
	check(extension.SourceInstalled, "2.0.0:saved", "after", "after")
	cycleModule()
	if _, err := registry.Rollback(t.Context(), standardID, "test"); err != nil {
		t.Fatal(err)
	}
	check(extension.SourceBuiltin, "1.0.0:saved", "", "after")
	if os.Getenv(dbtest.Env) != "" {
		handoff()
		stopped := func() {
			t.Helper()
			fresh := registry.SnapshotExact(standardID)
			if fresh == nil || fresh.Record.Source != extension.SourceBuiltin || fresh.Record.Enabled || !fresh.Record.TrustedBuiltin() || fresh.Record.InstalledAt.UnixMicro() == compiled.Record.InstalledAt.UnixMicro() || !sameValue(fresh.Record.Config, []byte(`{}`)) {
				t.Fatalf("expected a stopped, fresh installation after uninstall: %+v", fresh)
			}
			if runtime := manager.extensions.get(standardID); runtime != nil && runtime.proc != nil {
				t.Fatal("compiled producer returned after uninstall")
			}
			slot, err := manager.BuiltinInstallation(t.Context(), standardID)
			if err != nil || slot.Enabled() {
				t.Fatal(err)
			}
			if raw, err := slot.Archive(t.Context(), "state", nil); err != nil || len(raw) != 0 {
				t.Fatalf("fresh shell exposed an old archive: %q %v", raw, err)
			}
		}
		if err := registry.Uninstall(t.Context(), standardID, true, "test"); err != nil {
			t.Fatal(err)
		}
		stopped()
		registry = restartExtensions(manager)
		manager.startExtensions(t.Context())
		stopped()
		if err := registry.SetEnabled(t.Context(), standardID, true, "test"); err != nil {
			t.Fatal(err)
		}
		fresh := registry.SnapshotExact(standardID)
		if fresh == nil || fresh.Record.InstalledAt.Equal(compiled.Record.InstalledAt) {
			t.Fatal("expected a fresh built-in after keep-data uninstall")
		}
		if fresh.Problem != "" || fresh.Record.InstalledAt.IsZero() {
			t.Fatalf("built-in failed to load after keep-data uninstall: %s", fresh.Problem)
		}
		compiled = fresh
		_, err := renderStandard(t, manager, "state", "")
		storageExpectCode(t, err, "not_found")
		check(extension.SourceBuiltin, "1.0.0:fresh", "new", "new")
		handoff()
		check(extension.SourceInstalled, "2.0.0:saved", "", "new")
		if err := registry.Uninstall(t.Context(), standardID, true, "test"); err != nil {
			t.Fatalf("verified handoff left the old retention unclaimed: %v", err)
		}
		stopped()
		if err := registry.SetEnabled(t.Context(), standardID, true, "test"); err != nil {
			t.Fatal(err)
		}
		if err := registry.SetConfig(t.Context(), standardID, []byte(`{"label":"recent"}`), "test"); err != nil {
			t.Fatal(err)
		}
		compiled = registry.SnapshotExact(standardID)
		handoff()
		check(extension.SourceInstalled, "2.0.0:recent", "latest", "latest")
		if err := registry.Uninstall(t.Context(), standardID, false, "test"); err != nil {
			t.Fatal(err)
		}
		stopped()
	}
}
