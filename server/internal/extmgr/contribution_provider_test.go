package extmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const reviewAlias = "weekly-review"

func providerHost(t *testing.T, ids ...string) *Manager {
	t.Helper()
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	store := recycledExtensionStore(t)
	h.store, h.opts.Store = store, store
	h.opts.BuiltinModuleAliases = ids
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	return h
}

func loadProviders(t *testing.T, h *Manager, compiled ...string) *extension.Registry {
	t.Helper()
	reg := extension.NewRegistry(h.extensions.root, h.store.(extension.Store), nil, 0)
	reg.PlanGuard = h.guardExtensionPlan
	reg.VerifyContribution = h.verifyContribution
	h.extensions.reg = reg
	for _, id := range compiled {
		desc := builtinext.StandardExtension{Module: id, Subcommand: id, Manifest: providerManifest(t, id), EnabledByDefault: true}
		if err := h.addStandardBuiltin(reg, desc); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	reloadMarkets(h)
	return reg
}

func providerManifest(t *testing.T, id string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("../../extensions", id, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// Exercise catalog verification, archive integrity, plan consent and persisted
// provenance. No process is started by the registry in these contract tests.
func signedProvider(t *testing.T, h *Manager, key marketKey, id, version string, manifest []byte) *extension.Extension {
	t.Helper()
	ctx, reg := t.Context(), h.extensions.reg
	dir := declarativePackage(t, string(manifest))
	writePackageFile(t, dir, id, "#!/bin/sh\nexit 0\n")
	setVersion(t, dir, version)
	pkg := tarDir(t, dir)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(pkg) }))
	t.Cleanup(server.Close)
	index := marketIndex(t, "Official", marketEntry(t, dir, server.URL+"/package.tar.gz", pkg))
	now := time.Now()
	record := extension.MarketRecord{ID: "official", Spec: extension.Official.Spec, SigningKey: key.text, Index: key.sign(index), FetchedAt: &now}
	if key.text != extension.Official.SigningKey {
		record.ID, record.Spec = "community", "github:example/community"
		record.SigningKey, record.TrustedKeys = "", []string{key.text}
	}
	if err := h.marketStore().PutExtensionMarket(ctx, record); err != nil {
		t.Fatal(err)
	}
	h.extensions.markets.client = server.Client()
	reloadMarkets(h)
	if err := h.marketsLoad(ctx); err != nil {
		t.Fatal(err)
	}
	rec, entry, err := h.marketEntry(record.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	market, err := h.market(rec)
	if err != nil {
		t.Fatal(err)
	}
	upgrade := ""
	if reg.GetExact(id) != nil {
		upgrade = id
	}
	pv, err := reg.PreviewMarket(ctx, market, rec.ID, entry, upgrade)
	if err != nil {
		t.Fatal(err)
	}
	var p *extension.Extension
	if upgrade == "" {
		p, err = reg.Install(ctx, pv.ID, pv.Digest, "owner")
	} else {
		p, err = reg.UpgradePlan(ctx, id, pv.ID, pv.Digest, nil, "owner")
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The host contract must match each shipped manifest even when none of the
// corresponding programs is registered in the binary.
func TestProviderAliasContractsPostgres(t *testing.T) {
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	ids := settings.BuiltinModuleAliases()
	h := providerHost(t, ids...)
	loadProviders(t, h)
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			signedProvider(t, h, key, id, "1.1.0", providerManifest(t, id))
			slot, err := h.BuiltinInstallation(t.Context(), id)
			if err != nil || !slot.FreshOfficial() || slot.provider.Record.TrustedBuiltin() {
				t.Fatalf("fresh provider for shipped manifest: %v", err)
			}
		})
	}
}

func TestProviderKeyRotationPostgres(t *testing.T) {
	for _, kind := range []string{"fresh", "handoff"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			old, next := newMarketKey(t), newMarketKey(t)
			useOfficialMarket(t, "github:example/plugins", old.text)
			h := providerHost(t, reviewAlias)
			if kind == "handoff" {
				loadProviders(t, h, reviewAlias)
			} else {
				loadProviders(t, h)
			}
			signedProvider(t, h, old, reviewAlias, "1.1.0", providerManifest(t, reviewAlias))
			rec, _, err := h.marketEntry("official", reviewAlias)
			if err != nil {
				t.Fatal(err)
			}
			loadProviders(t, h)
			slot, err := h.BuiltinInstallation(ctx, reviewAlias)
			if err != nil {
				t.Fatal(err)
			}
			runtime := testInstallationRuntime(t, slot, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
			if err := runtime.proc.Wait(ctx); err != nil {
				t.Fatal(err)
			}
			changes := settings.NewModuleChanges(nil)
			changes.BindAliases(h)
			check := func() {
				t.Helper()
				view := assistantwire.ModuleSwitchView{}
				if err := h.ProjectModuleAliases(ctx, &view); err != nil || !slices.Contains(view.HotReload, reviewAlias) ||
					!slices.Contains(changes.Features(ctx, nil), "module."+reviewAlias) {
					t.Fatalf("lost switch or module flag: %+v %v", view, err)
				}
			}
			check()

			// Rotate the catalog signature without upgrading the installed package.
			catalog, err := extension.ParseCatalog(rec.Index, old.text)
			if err != nil {
				t.Fatal(err)
			}
			extension.Official.SigningKey = next.text
			extension.Official.PreviousSigningKeys = []string{old.text}
			rec.SigningKey, rec.Index = next.text, next.sign(catalog.Payload)
			if err := h.marketStore().PutExtensionMarket(ctx, rec); err != nil {
				t.Fatal(err)
			}
			reg := loadProviders(t, h)
			check()
			rotated, err := h.BuiltinInstallation(ctx, reviewAlias)
			if err != nil || rotated.FreshOfficial() != (kind == "fresh") || rotated.provider.Record.MarketKey != old.text ||
				!rotated.provider.Record.InstalledAt.Equal(slot.provider.Record.InstalledAt) {
				t.Fatalf("rotation changed installation identity: %v", err)
			}
			if err := rotated.SetEnabled(ctx, false, "owner"); err != nil {
				t.Fatal(err)
			}
			if kind == "fresh" {
				for _, key := range []string{"", newMarketKey(t).text} {
					p := reg.SnapshotExact(reviewAlias)
					p.Record.MarketKey = key
					if reg.ContributionProvider(ctx, p) {
						t.Fatal("accepted an unsigned or forged package from the official catalog")
					}
				}
			}
		})
	}
}

func TestProviderFreshOfficialPostgres(t *testing.T) {
	ctx := t.Context()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	h := providerHost(t, reviewAlias)
	reg := loadProviders(t, h)
	manifest := providerManifest(t, reviewAlias)
	installed := signedProvider(t, h, key, reviewAlias, "1.1.0", manifest)
	check := func(enabled bool) Installation {
		t.Helper()
		slot, err := h.BuiltinInstallation(ctx, reviewAlias)
		if err != nil {
			t.Fatalf("signed package without a compiled predecessor: %v", err)
		}
		row := slot.provider.Record
		if !slot.FreshOfficial() || slot.Enabled() != enabled || row.TrustedBuiltin() || row.BuiltinPredecessor || row.InstalledAt.UnixMicro() != installed.Record.InstalledAt.UnixMicro() {
			t.Fatal("wrong installation identity or switch")
		}
		view := assistantwire.ModuleSwitchView{}
		if err := h.ProjectModuleAliases(ctx, &view); err != nil || !slices.Contains(view.HotReload, reviewAlias) || slices.Contains(view.Disabled, reviewAlias) == enabled || len(view.Loaded) != 0 {
			t.Fatalf("alias: %+v, %v", view, err)
		}
		provider := capabilityExtensionAt(t, h, reviewAlias).Provider
		if !provider.Official || !provider.HotAlias || provider.Loaded {
			t.Fatalf("catalog: %+v", provider)
		}
		return slot
	}
	slot := check(true)
	if err := slot.SetEnabled(ctx, false, "owner"); err != nil {
		t.Fatal(err)
	}
	reg = loadProviders(t, h)
	disabled := check(false)
	if _, err := disabled.Archive(ctx, "index", nil); !errors.Is(err, storage.ErrDenied) {
		t.Fatalf("fresh installation reached the built-in archive: %v", err)
	}
	var approved extension.BuiltinSwitches
	if err := h.SnapshotModuleAliases(ctx, &assistantwire.ModuleSwitchView{}, &approved); err != nil {
		t.Fatal(err)
	}
	commit := h.store.(*db.DB).ModuleSwitchCommit(ctx, func(json.RawMessage) (json.RawMessage, error) { return json.RawMessage(`{"disabled":[]}`), nil })
	// A stale card cannot switch even an unchanged alias after trust is lost.
	h.extensions.markets.byID["official"].rec.Signature.State = extension.SigInvalid
	if err := disabled.SetEnabled(ctx, true, "owner"); !errors.Is(err, extension.ErrSettingsMoved) {
		t.Fatalf("stale individual switch: %v", err)
	}
	if err := h.ReplaceModuleAliases(ctx, approved, nil, "owner", commit); !errors.Is(err, extension.ErrSettingsMoved) {
		t.Fatalf("stale batch: %v", err)
	}
	reloadMarkets(h)
	check(false)
	if err := h.ReplaceModuleAliases(ctx, approved, map[string]bool{reviewAlias: true}, "owner", commit); err != nil {
		t.Fatal(err)
	}
	check(true)
	signedProvider(t, h, key, reviewAlias, "1.2.0", manifest)
	if v, b, ok := reg.RollbackTargetFor(reg.SnapshotExact(reviewAlias)); !ok || b || v != "1.1.0" {
		t.Fatalf("package rollback target: %s %t %t", v, b, ok)
	}
	if _, err := reg.Rollback(ctx, reviewAlias, "owner"); err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, _, ok := reg.RollbackTargetFor(reg.SnapshotExact(reviewAlias)); ok {
		t.Fatal("invented a built-in rollback target")
	}
	if _, err := reg.Rollback(ctx, reviewAlias, "owner"); !errors.Is(err, extension.ErrNoRollback) {
		t.Fatal("rollback without predecessor succeeded")
	}
	if err := reg.Uninstall(ctx, reviewAlias, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if loadProviders(t, h).GetExact(reviewAlias) != nil {
		t.Fatal("uninstall invented a built-in")
	}
	if _, err := h.BuiltinInstallation(ctx, reviewAlias); !errors.Is(err, extension.ErrIdentity) {
		t.Fatal(err)
	}
}

// A persisted handoff is still a successor after the shell is removed.
// Only a build with the yielded program can restore it.
func TestProviderBuiltinHandoffPostgres(t *testing.T) {
	ctx := t.Context()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	h := providerHost(t, reviewAlias)
	store := h.store.(*db.DB)
	loadProviders(t, h, reviewAlias)
	builtin, err := h.BuiltinInstallation(ctx, reviewAlias)
	if err != nil || builtin.FreshOfficial() || !builtin.provider.Record.TrustedBuiltin() {
		t.Fatalf("built-in: %v", err)
	}
	first := builtin.provider.Record
	scope := func(row extension.Record) extension.StorageScope {
		return extension.StorageScope{Plugin: row.ID, PublicID: row.ID, InstalledAt: row.InstalledAt, UpdatedAt: row.UpdatedAt, Granted: row.Granted.Storage, Run: "test", Start: true}
	}
	read := func(data json.RawMessage, _ string) (json.RawMessage, any, bool, error) {
		return data, string(data), false, nil
	}
	history := json.RawMessage(`{"private":true}`)
	if _, err := store.ExtensionStorage(ctx, scope(first), history, read); err != nil {
		t.Fatal(err)
	}
	if err := store.PutExtensionSecret(ctx, reviewAlias, "previous", "sealed"); err != nil {
		t.Fatal(err)
	}
	manifest := providerManifest(t, reviewAlias)
	successor := signedProvider(t, h, key, reviewAlias, "1.1.0", manifest)
	if !successor.Record.VerifiedBuiltinPredecessor() || successor.Record.InstalledAt.UnixMicro() != first.InstalledAt.UnixMicro() {
		t.Fatal("handoff lost the built-in generation")
	}
	reg := loadProviders(t, h)
	slot, err := h.BuiltinInstallation(ctx, reviewAlias)
	if err != nil || slot.FreshOfficial() || !slot.AppointmentRevision().TrustedBuiltin {
		t.Fatalf("successor without shell: %v", err)
	}
	if data, err := store.ExtensionStorage(ctx, scope(slot.provider.Record), json.RawMessage(`{}`), read); err != nil || !sameValue([]byte(data.(string)), history) {
		t.Fatalf("history: %v, %v", data, err)
	}
	if _, _, ok := reg.RollbackTargetFor(slot.provider); ok {
		t.Fatal("offered a missing built-in")
	}
	if _, err := reg.Rollback(ctx, reviewAlias, "owner"); !errors.Is(err, extension.ErrNoBuiltinRollback) || !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("missing shell: %v", err)
	}
	reg = loadProviders(t, h, reviewAlias)
	if _, b, ok := reg.RollbackTargetFor(reg.SnapshotExact(reviewAlias)); !ok || !b {
		t.Fatal("lost the yielded program")
	}
	back, err := reg.Rollback(ctx, reviewAlias, "owner")
	if err != nil || back.Record.Source != extension.SourceBuiltin || back.Record.InstalledAt.UnixMicro() != first.InstalledAt.UnixMicro() {
		t.Fatalf("rollback: %v", err)
	}
	if secrets, err := store.ExtensionSecrets(ctx, reviewAlias); err != nil || secrets["previous"] != "sealed" {
		t.Fatalf("rollback lost credentials: %v", err)
	}

	// Retire the successor without a shell. Installing the same official ID
	// again must not reattach its built-in data or restore historic grants.
	signedProvider(t, h, key, reviewAlias, "1.1.0", manifest)
	reg = loadProviders(t, h)
	if err := reg.Uninstall(ctx, reviewAlias, true, "owner"); err != nil {
		t.Fatal(err)
	}
	if reg.GetExact(reviewAlias) != nil {
		t.Fatal("resurrected an absent built-in")
	}
	reduced := bytes.Replace(manifest, []byte(`"appointments.read",`), nil, 1)
	fresh := signedProvider(t, h, key, reviewAlias, "1.2.0", reduced)
	slot, err = h.BuiltinInstallation(ctx, reviewAlias)
	if err != nil || !slot.FreshOfficial() || slot.AppointmentRevision().TrustedBuiltin || fresh.Record.InstalledAt.Equal(first.InstalledAt) || slices.Contains(fresh.Record.Granted.Hub, extension.ScopeAppointmentsRead) {
		t.Fatalf("reinstall inherited an old grant or generation: %v", err)
	}
	if secrets, err := store.ExtensionSecrets(ctx, reviewAlias); err != nil || len(secrets) != 0 {
		t.Fatalf("reinstall inherited credentials: %v", err)
	}
	if _, err := store.ExtensionStorage(ctx, scope(first), history, read); !errors.Is(err, extension.ErrStorageScope) {
		t.Fatalf("old runtime: %v", err)
	}
	if data, err := store.ExtensionStorage(ctx, scope(fresh.Record), json.RawMessage(`{}`), read); err != nil || data != "{}" {
		t.Fatalf("new space: %v, %v", data, err)
	}
	retained, err := store.RetainedExtensionStorage(ctx, extension.StorageScope{Owner: true, PublicID: reviewAlias})
	if err != nil || len(retained) != 1 || retained[0].Generation.UnixMicro() != first.InstalledAt.UnixMicro() {
		t.Fatalf("old space was not retained separately: %+v %v", retained, err)
	}
}

func TestProviderIsolationPostgres(t *testing.T) {
	ctx := t.Context()
	const healthy = "briefing"
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	for _, scenario := range []string{"upload", "upload with shell", "private market", "missing contribution", "missing package"} {
		t.Run(scenario, func(t *testing.T) {
			h := providerHost(t, healthy, reviewAlias)
			reg := loadProviders(t, h)
			signedProvider(t, h, key, healthy, "1.1.0", providerManifest(t, healthy))
			manifest := providerManifest(t, reviewAlias)
			reason := assistantwire.CapabilityReasonCodeOwnerUnverified
			switch scenario {
			case "upload", "upload with shell":
				dir := declarativePackage(t, string(manifest))
				writePackageFile(t, dir, reviewAlias, "#!/bin/sh\nexit 0\n")
				installLocalArchive(t, reg, dir)
				if scenario == "upload with shell" {
					reg = loadProviders(t, h, reviewAlias)
					reason = assistantwire.CapabilityReasonCodeModuleLoadFailed
				}
			case "private market":
				signedProvider(t, h, newMarketKey(t), reviewAlias, "1.1.0", manifest)
			case "missing contribution":
				other := bytes.Replace(manifest, []byte(`"reviews"`), []byte(`"other"`), 1)
				signedProvider(t, h, key, reviewAlias, "1.1.0", other)
			case "missing package":
				p := signedProvider(t, h, key, reviewAlias, "1.1.0", manifest)
				if err := os.Remove(extension.ManifestPath(p.Dir)); err != nil {
					t.Fatal(err)
				}
				reg = loadProviders(t, h)
				reason = assistantwire.CapabilityReasonCodeModuleLoadFailed
			}
			view := assistantwire.ModuleSwitchView{Loaded: []string{reviewAlias}, HotReload: []string{reviewAlias}, Enabled: []string{reviewAlias}}
			if err := h.ProjectModuleAliases(ctx, &view); err != nil || view.Unavailable[reviewAlias] != reason || len(view.Unavailable) != 1 || !slices.Equal(view.HotReload, []string{healthy}) || len(view.Enabled)+len(view.Loaded) != 0 {
				t.Fatalf("projection: %+v %v", view, err)
			}
			if p := capabilityExtensionAt(t, h, reviewAlias).Provider; p.HotAlias || p.Official || p.Loaded {
				t.Fatalf("invalid provider: %+v", p)
			}
			if _, err := h.BuiltinInstallation(ctx, reviewAlias); !errors.Is(err, extension.ErrIdentity) {
				t.Fatalf("untrusted slot: %v", err)
			}
			if err := h.SnapshotModuleAliases(ctx, &view, &extension.BuiltinSwitches{}); !errors.Is(err, extension.ErrIdentity) {
				t.Fatalf("incomplete approval: %v", err)
			}
			disable := func(id string) error {
				return h.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: id, State: assistantwire.ModuleSwitchStateDisabled}, "owner")
			}
			if err := disable(reviewAlias); !errors.Is(err, extension.ErrIdentity) {
				t.Fatalf("switched an invalid provider: %v", err)
			}
			if err := disable(healthy); err != nil || reg.GetExact(healthy).Record.Enabled {
				t.Fatalf("healthy switch: %v", err)
			}
		})
	}
}
