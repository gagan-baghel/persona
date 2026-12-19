package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
)

func TestBuiltinMarketUpgradeSurfaces(t *testing.T) {
	h, _, _ := marketHub(t)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	rec := extension.MarketRecord{ID: "official", Spec: extension.Official.Spec,
		Signature: extension.MarketSignature{State: extension.SigSigned, KeyID: keyIDText(t, key.text)}}
	httpOnly := &extension.Runtime{HTTP: true, RPC: "none"}
	rpcOnly := &extension.Runtime{}
	both := &extension.Runtime{HTTP: true}
	ui := map[string]json.RawMessage{"ui": json.RawMessage(`[{"id":"home","title":"Home","placement":"nav_page",
		"web_bundle":{"tier":"static","entry":"index.html","files":[{"path":"index.html","bytes":0,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"}]}}]`)}
	for index, test := range []struct {
		name      string
		old, next *extension.Runtime
		points    map[string]json.RawMessage
		want      bool
	}{
		{"HTTP", httpOnly, httpOnly, ui, true},
		{"missing HTTP", httpOnly, rpcOnly, ui, false},
		{"RPC", rpcOnly, rpcOnly, ui, true},
		{"missing RPC", rpcOnly, httpOnly, ui, false},
		{"both", both, both, ui, true},
		{"lost RPC", both, httpOnly, ui, false},
		{"lost HTTP", both, rpcOnly, ui, false},
		{"lost program", both, nil, ui, false},
		{"added RPC", httpOnly, both, ui, true},
		{"UI only", nil, nil, ui, true},
		{"program only", rpcOnly, rpcOnly, nil, true},
		{"no surface", nil, nil, nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			old := &extension.Manifest{ID: fmt.Sprintf("surface-%d", index), Runtime: test.old, Contributes: test.points}
			if err := h.extensions.reg.AddBuiltin(old, "", false); err != nil {
				t.Fatal(err)
			}
			h.extensions.reg.AllowBuiltinHandoff(old.ID)
			next := &extension.Manifest{ID: old.ID, Runtime: test.next, Contributes: test.points}
			if got := h.builtinMarketUpgrade(rec, &extension.MarketEntry{Parsed: next}); got != test.want {
				t.Fatalf("upgrade offered = %v, want %v", got, test.want)
			}
		})
	}
}

func TestBuiltinMarketUpgradeNodeProgram(t *testing.T) {
	h, phone, _ := marketHub(t)
	dir := helperPackage(t)
	mid := stageOfficialVoice(t, h, phone, dir)
	rec, entry, err := h.marketEntry(mid, "example-helper")
	if err != nil {
		t.Fatal(err)
	}
	old, err := extension.Parse(entry.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	old.Node.HTTP = true
	if err := h.extensions.reg.AddBuiltin(old, "", false); err != nil {
		t.Fatal(err)
	}
	h.extensions.reg.AllowBuiltinHandoff(old.ID)
	for _, test := range []struct {
		name   string
		change func(*extension.Manifest)
	}{
		{"compatible", nil},
		{"missing program", func(next *extension.Manifest) { next.Node = nil }},
		{"missing HTTP", func(next *extension.Manifest) { next.Node.HTTP = false }},
		{"missing RPC", func(next *extension.Manifest) { next.Node.RPC = "none" }},
		{"machines field", func(next *extension.Manifest) { next.Node.Machines = "other" }},
		{"missing system", func(next *extension.Manifest) { delete(next.Node.Command.ByPlatform, "linux-amd64") }},
		{"lost architecture", func(next *extension.Manifest) {
			delete(next.Node.Command.ByPlatform, "darwin-arm64")
			next.Node.Command.ByPlatform["darwin-amd64"] = "node/helper-mac"
		}},
		{"restricted picker", func(next *extension.Manifest) {
			next.Configuration = json.RawMessage(`{"type":"object","properties":{"computers":{"type":"array","items":{"type":"string","format":"machine","x-os":["darwin"]}}}}`)
		}},
		{"lost multi-machine selection", func(next *extension.Manifest) {
			next.Configuration = json.RawMessage(`{"type":"object","properties":{"computers":{"type":"array","maxItems":1,"items":{"type":"string","format":"machine","x-os":["darwin","linux"]}}}}`)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			next, err := extension.Parse(entry.Manifest)
			if err != nil {
				t.Fatal(err)
			}
			next.Node.HTTP = true
			if test.change != nil {
				test.change(next)
				next.Runtime = &extension.Runtime{HTTP: true}
			}
			if got := h.builtinMarketUpgrade(rec, &extension.MarketEntry{Parsed: next}); got != (test.change == nil) {
				t.Fatalf("upgrade offered = %v", got)
			}
		})
	}
}

func TestBuiltinMarketUpgradeWithoutShell(t *testing.T) {
	ctx := t.Context()
	h := provenanceTestManager(t, nil, nil, "")
	store := h.store.(extension.Store)
	open := func() *extension.Registry {
		reg := extension.NewRegistry(h.extensions.root, store, nil, h.build.Number)
		reg.PlanGuard = h.guardExtensionPlan
		h.extensions.reg = reg
		return reg
	}
	reg := open()
	desc := standardFixture()
	desc.EnabledByDefault = false
	if err := h.addStandardBuiltin(reg, desc); err != nil {
		t.Fatal(err)
	}
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	dir, assets := t.TempDir(), t.TempDir()
	server := httptest.NewTLSServer(http.FileServer(http.Dir(assets)))
	t.Cleanup(server.Close)
	if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	publish := func(version string, manifest []byte) (extension.MarketRecord, *extension.MarketEntry) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), manifest, 0644); err != nil {
			t.Fatal(err)
		}
		setVersion(t, dir, version)
		pkg := tarDir(t, dir)
		name := version + ".tar.gz"
		if err := os.WriteFile(filepath.Join(assets, name), pkg, 0644); err != nil {
			t.Fatal(err)
		}
		index := marketIndex(t, "Official", marketEntry(t, dir, server.URL+"/"+name, pkg))
		now := time.Now()
		rec := extension.MarketRecord{ID: "official", Spec: extension.Official.Spec, SigningKey: key.text, Index: key.sign(index), FetchedAt: &now}
		if err := h.marketStore().PutExtensionMarket(ctx, rec); err != nil {
			t.Fatal(err)
		}
		h.extensions.markets.client = server.Client()
		reloadMarkets(h)
		if err := h.marketsLoad(ctx); err != nil {
			t.Fatal(err)
		}
		rec, entry, err := h.marketEntry(rec.ID, standardID)
		if err != nil {
			t.Fatalf("signed %s: %v", version, err)
		}
		return rec, entry
	}
	rec, entry := publish("1.1.0", desc.Manifest)
	market, err := h.market(rec)
	if err != nil {
		t.Fatal(err)
	}
	preview := func() *extension.Preview {
		t.Helper()
		pv, err := reg.PreviewMarket(ctx, market, rec.ID, entry, standardID)
		if err != nil {
			t.Fatal(err)
		}
		return pv
	}
	first := preview()
	if _, err := reg.UpgradePlan(ctx, standardID, first.ID, first.Digest, nil, "test"); err != nil {
		t.Fatal(err)
	}
	reg = open()
	if err := reg.Load(ctx); err != nil {
		t.Fatal(err)
	}
	old := reg.SnapshotExact(standardID)
	if reg.CanHandoffBuiltin(standardID) || old == nil || !old.Record.VerifiedBuiltinPredecessor() || old.Record.Version != "1.1.0" {
		t.Fatalf("expected a verified package without the built-in: %+v", old)
	}
	rec, entry = publish("2.0.0", desc.Manifest)
	if items := h.catalog("", rec.ID); len(items) != 1 || items[0].Upgradable {
		t.Fatalf("offered an incompatible data version: %+v", items)
	}
	incompatible := preview()
	if _, err := reg.UpgradePlan(ctx, standardID, incompatible.ID, incompatible.Digest, nil, "test"); err == nil {
		t.Fatal("directly staged incompatible package passed the final plan guard")
	}
	rec, entry = publish("1.2.0", bytes.Replace(desc.Manifest, []byte(`"storage":`), []byte(`"network":["api.example.com"],"storage":`), 1))
	if items := h.catalog("", rec.ID); len(items) != 1 || !items[0].Upgradable {
		t.Fatalf("shell-less catalog: %+v", items)
	}
	for _, test := range []struct {
		name   string
		change func(*extension.MarketRecord, *extension.MarketEntry)
	}{
		{"private market", func(src *extension.MarketRecord, _ *extension.MarketEntry) { src.Spec = "github:example/other" }},
		{"different provider", func(src *extension.MarketRecord, _ *extension.MarketEntry) { src.ID = "another" }},
		{"unsigned", func(src *extension.MarketRecord, _ *extension.MarketEntry) {
			src.Signature.State = extension.SigUnsigned
		}},
		{"wrong signer", func(src *extension.MarketRecord, _ *extension.MarketEntry) { src.Signature.KeyID = "other" }},
		{"rename", func(_ *extension.MarketRecord, next *extension.MarketEntry) { next.Replaces = "other" }},
		{"forged ID", func(_ *extension.MarketRecord, next *extension.MarketEntry) { next.Parsed.ID = "other" }},
		{"same release", func(_ *extension.MarketRecord, next *extension.MarketEntry) { next.Parsed.Version = "1.1.0" }},
		{"downgrade", func(_ *extension.MarketRecord, next *extension.MarketEntry) { next.Parsed.Version = "1.0.0" }},
		{"lost RPC", func(_ *extension.MarketRecord, next *extension.MarketEntry) {
			next.Parsed.Runtime = &extension.Runtime{HTTP: true, RPC: "none"}
		}},
		{"missing disabled UI", func(_ *extension.MarketRecord, next *extension.MarketEntry) {
			next.Parsed.Contributes = map[string]json.RawMessage{"ui": json.RawMessage(`[{"id":"home","title":"Home","placement":"extension_page"}]`)}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			src, next, manifest := rec, *entry, *entry.Parsed
			next.Parsed = &manifest
			test.change(&src, &next)
			if h.builtinMarketUpgrade(src, &next) {
				t.Fatal("offered an incompatible successor")
			}
		})
	}
	if _, err := reg.Preview(ctx, "dir:"+dir, standardID); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("local package with the official ID: %v", err)
	}
	unsigned := &extension.MarketEntry{Parsed: entry.Parsed, Manifest: entry.Manifest, Packages: entry.Packages}
	if _, err := reg.PreviewMarket(ctx, market, rec.ID, unsigned, standardID); err == nil {
		t.Fatal("public fields alone proved catalog provenance")
	}
	pv := preview()
	if !pv.MorePermissions || pv.Digest == old.Record.GrantedDigest {
		t.Fatal("preview did not disclose the expanded grant")
	}
	for _, digest := range []string{"", old.Record.GrantedDigest} {
		if _, err := reg.UpgradePlan(ctx, standardID, pv.ID, digest, nil, "test"); err == nil {
			t.Fatal("accepted an expansion without fresh approval")
		}
		if current := reg.SnapshotExact(standardID); current.Record.Version != old.Record.Version || current.Record.GrantedDigest != old.Record.GrantedDigest {
			t.Fatal("rejected consent changed the installation")
		}
	}
	changed := old.Record
	changed.GrantedDigest = "changed-after-preview"
	if err := store.PutExtension(ctx, changed); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.UpgradePlan(ctx, standardID, pv.ID, pv.Digest, nil, "test"); !errors.Is(err, extension.ErrSettingsMoved) {
		t.Fatalf("stale permission snapshot: %v", err)
	}
	if err := store.PutExtension(ctx, old.Record); err != nil {
		t.Fatal(err)
	}
	updated, err := reg.UpgradePlan(ctx, standardID, pv.ID, pv.Digest, nil, "test")
	if err != nil || !updated.Record.VerifiedBuiltinPredecessor() || updated.Record.Version != "1.2.0" || updated.Record.GrantedDigest != pv.Digest || updated.Record.Enabled {
		t.Fatalf("confirmed shell-less upgrade: %+v, %v", updated, err)
	}
	rec, entry = publish("1.3.0", desc.Manifest)
	for _, test := range []struct {
		name   string
		change func(*extension.Record)
	}{
		{"verified", nil},
		{"no handoff", func(row *extension.Record) { row.BuiltinPredecessor = false }},
		{"attached", func(row *extension.Record) { row.Remote = &extension.Remote{Package: true} }},
		{"wrong data version", func(row *extension.Record) { row.Version = "1.1.0" }},
		{"directory", func(row *extension.Record) { row.Origin = "dir:fixture" }},
		{"private signer", func(row *extension.Record) { row.MarketKey = newMarketKey(t).text }},
		{"unsigned predecessor", func(row *extension.Record) { row.MarketKey = "" }},
		{"another slot", func(row *extension.Record) { row.Origin = extension.MarketOrigin(rec.ID, "other") }},
		{"forged manifest", func(row *extension.Record) {
			row.Manifest = bytes.Replace(row.Manifest, []byte(standardID), []byte("other"), 1)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := updated.Record
			if test.change != nil {
				test.change(&row)
			}
			if err := store.PutExtension(ctx, row); err != nil {
				t.Fatal(err)
			}
			if err := open().Load(ctx); err != nil {
				t.Fatal(err)
			}
			if got := h.builtinMarketUpgrade(rec, entry); got != (test.change == nil) {
				t.Fatalf("upgrade offered = %v", got)
			}
		})
	}
}

func TestVolcBuiltinMarketHandoff(t *testing.T) {
	ctx := context.Background()
	needsVolcModule(t)
	h, phone, _ := marketHub(t)
	reg := h.extensions.reg
	if !reg.CanHandoffBuiltin(volcSpeechID) {
		t.Fatal("Volc speech was not registered for handoff")
	}

	// Stage the package while the owner's existing speech extension is switched off.
	built := reg.SnapshotExact(volcSpeechID)
	ref := "volc/volc"
	pinned := h.TranscriptionInstall(ref)
	if pinned == "" {
		t.Fatal("missing initial speech selection")
	}
	row := built.Record
	row.InstalledAt = time.Now().UTC().Truncate(time.Microsecond)
	row.UpdatedAt = row.InstalledAt
	row.Config = json.RawMessage(`{"read_answers":true}`)
	if err := h.store.(*marketTestStore).PutExtension(ctx, row); err != nil {
		t.Fatal(err)
	}
	sealed, err := h.sealKey("saved-speech-fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.(*marketTestStore).PutExtensionSecret(ctx, row.ID, "key", sealed); err != nil {
		t.Fatal(err)
	}
	reg = restartExtensions(h)
	mid := officialVolcPackage(t, h, phone)
	mux := h.routes()
	code, out := call(t, mux, "GET", "/api/v1/extensions/-/catalog", phone, "")
	if code != 200 {
		t.Fatalf("catalog response %d %+v", code, out)
	}
	entries, _ := out["extensions"].([]any)
	if len(entries) != 1 {
		t.Fatalf("catalog entries %+v", entries)
	}
	item := entries[0].(map[string]any)
	if item["upgradable"] != true || item["installed_source"] != extension.SourceBuiltin {
		t.Fatalf("catalog item %+v", item)
	}

	rec, entry, err := h.marketEntry(mid, volcSpeechID)
	if err != nil {
		t.Fatal(err)
	}
	// A private catalog and an unrelated or incomplete provider cannot take this slot.
	private := rec
	private.Spec = "github:example/other"
	incomplete := *entry
	incompleteManifest := *entry.Parsed
	incompleteManifest.Contributes = nil
	incomplete.Parsed = &incompleteManifest
	if h.builtinMarketUpgrade(private, entry) || h.builtinMarketUpgrade(rec, &incomplete) {
		t.Fatal("unrelated catalog or incomplete provider offered a built-in upgrade")
	}

	code, preview := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone, fmt.Sprintf(`{"market":%q,"extension":%q}`, mid, volcSpeechID))
	if code != 200 || preview["upgrade"] != true {
		t.Fatalf("handoff preview %d %+v", code, preview)
	}
	spec := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview["preview_id"], preview["permissions_digest"])
	code, installed := call(t, mux, "POST", "/api/v1/extensions/"+volcSpeechID+"/-/upgrade", phone, spec)
	if code != 200 {
		t.Fatalf("handoff %d %+v", code, installed)
	}
	current := reg.SnapshotExact(volcSpeechID)
	if current == nil || current.Record.Source != extension.SourceInstalled || !current.Record.BuiltinPredecessor || current.Record.Enabled || !trustedVolcSpeech(current) {
		t.Fatalf("installed record %+v", current)
	}
	if row := capabilityExtensionAt(t, h, volcSpeechID); row.Origin != "installed_extension" ||
		row.Provider.Module != "volc" || !row.Provider.Official || row.ReadOnly || row.Provider.Loaded {
		t.Fatalf("the catalog lost the disabled Volcengine package: %+v", row)
	}
	if !h.IsTranscriptionContribution(ref) || h.TranscriptionInstall(ref) != pinned {
		t.Fatal("stable transcription reference no longer resolves")
	}
	if got := string(reg.SavedConfig(current)); got != `{"read_answers":true}` {
		t.Fatalf("settings after handoff %s", got)
	}
	// A restarted host registers the built-in factory before the installed row is
	// loaded, so rollback can return to the actual built-in executable.
	reg = restartExtensions(h)
	// From here the installed package starts under the real sandbox default, as in the package's other tests that run
	// it (volcHub): the test market's key is not a trusted one, so the package needs a sandbox this machine can start.
	if support := sandbox.Probe(); !support.Available() {
		t.Skip(support.Why)
	}
	h.extensions.sandboxes.noDefault = false
	reloaded := reg.SnapshotExact(volcSpeechID)
	if reloaded == nil || reloaded.Record.Source != extension.SourceInstalled || reloaded.Record.Enabled || !reloaded.Record.InstalledAt.Equal(row.InstalledAt) || h.TranscriptionInstall(ref) != pinned {
		t.Fatalf("reload selected %+v", reloaded)
	}
	if err := reg.SetEnabled(ctx, volcSpeechID, true, "test"); err != nil {
		t.Fatal(err)
	}
	if provider := reg.SnapshotExact(volcSpeechID); !provider.SpeechAllowed() || h.extensions.get(volcSpeechID).proc == nil {
		t.Fatalf("installed provider unavailable: %s, %s", provider.Problem, viewOf(h, volcSpeechID).Status)
	}
	waitLong(t, "installed speech process is active", func() bool {
		hp := h.extensions.get(volcSpeechID)
		return hp != nil && hp.proc != nil && hp.proc.Ready() && hp.healthy(ctx)
	})
	packaged := h.extensions.get(volcSpeechID)
	if info, err := h.TranscriptionInfo(ctx, ref); err != nil || info.Protocol != 1 || info.Setup != "" {
		t.Fatalf("installed transcription status: %+v %v", info, err)
	}
	code, speech := call(t, mux, "GET", "/api/v1/extensions/volc/speech/volc/info", phone, "")
	if code != 200 || speech["protocol"] != 1.0 || speech["setup"] != nil {
		t.Fatalf("installed speech route %d %+v", code, speech)
	}
	code, rolled := call(t, mux, "POST", "/api/v1/extensions/"+volcSpeechID+"/-/rollback", phone, `{}`)
	if code != 200 {
		t.Fatalf("rollback %d %+v", code, rolled)
	}
	if packaged.proc.Generation() != 0 {
		t.Fatal("packaged process survived rollback")
	}
	waitLong(t, "restored built-in speech process is active", func() bool {
		hp := h.extensions.get(volcSpeechID)
		return hp != nil && hp != packaged && hp.proc != nil && hp.proc.Ready() && hp.healthy(ctx)
	})
	current = reg.SnapshotExact(volcSpeechID)
	if current == nil || current.Record.Source != extension.SourceBuiltin || !trustedVolcSpeech(current) || h.TranscriptionInstall(ref) != pinned || !current.Record.Enabled || string(reg.SavedConfig(current)) != `{"read_answers":true}` {
		t.Fatalf("restored record %+v", current)
	}
	if keys, err := reg.Secrets(ctx, row.ID); err != nil || keys["key"] != "saved-speech-fixture" || !current.Record.InstalledAt.Equal(row.InstalledAt) {
		t.Fatal("rollback lost the original installation or its key")
	}
}
