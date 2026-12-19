package extmgr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// The triage_rules exemption for the Messages hand-off is source- and slot-aware (#23281 review): the imessage id
// plus the hand-off shape identify the slot, but only the package verified against the pinned official market may
// skip the generic inbox triage gate. A dev directory, browser upload, remote plugin or private-market package with
// the same shape is an ordinary extension and must still declare triage_rules.
func TestIMessageTriageRulesExemptPolicy(t *testing.T) {
	good := imessageLike(imessageTestVersion)
	officialSource := extension.Source{Kind: "market", Path: "official/" + imessagewire.ID}
	if !imessageTriageRulesExempt(good, officialSource, true) {
		t.Fatal("the verified official-market imessage package must consume the exemption")
	}

	// Every untrusted source, even with the exact good shape, keeps the generic gate.
	for _, src := range []extension.Source{
		{Kind: extension.SourceDev},
		{Kind: "upload", Path: "imessage.tar.gz"},
		{Kind: "remote", RPCSocket: "/tmp/imessage.sock"},
		{Kind: "dir", Path: "/tmp/imessage-dev"},
		{Kind: "https", Path: "https://example.com/imessage.tar.gz"},
		// A private market is a market source but is not verified against the pinned official key.
		{Kind: "market", Path: "private/imessage"},
	} {
		if imessageTriageRulesExempt(good, src, false) {
			t.Fatalf("the imessage shape from untrusted source %+v must not be exempt", src)
		}
	}
	// A market source without the official verification flag is the private-market case.
	if imessageTriageRulesExempt(good, officialSource, false) {
		t.Fatal("an unverified market imessage package must not be exempt")
	}

	// The official flag alone is not enough: the slot shape must match.
	badShape := imessageLike(imessageTestVersion)
	badShape.Node = nil
	if imessageTriageRulesExempt(badShape, officialSource, true) {
		t.Fatal("an imessage-id manifest without the hand-off shape must not be exempt")
	}
	otherID := imessageLike(imessageTestVersion)
	otherID.ID = "voice"
	otherID.Runtime.HTTP = true // the voice/volc shape rule wants an HTTP runtime
	if imessageTriageRulesExempt(otherID, officialSource, true) {
		t.Fatal("the exemption is scoped to the imessage slot id")
	}
	if imessageTriageRulesExempt(nil, officialSource, true) {
		t.Fatal("a nil manifest must not be exempt")
	}
}

// TestIMessageTriageGateBlocksUntrustedShapes drives the real wired registry (the same
// imessageTriageRulesExempt the hub installs in attachExtensions) through every non-official admission path with the
// good imessage hand-off manifest that deliberately omits triage_rules. Before the source-aware fix each of these
// was exempt on manifest id/shape alone and reached installation validation; now the generic triage gate rejects it.
func TestIMessageTriageGateBlocksUntrustedShapes(t *testing.T) {
	h, _, _ := marketHub(t)
	reg := h.extensions.reg
	ctx := t.Context()
	dir := imessagePackageDir(t, imessageTestVersion) // the good shape; its configuration has only machines, no triage_rules

	assertTriageRejected := func(t *testing.T, err error) {
		t.Helper()
		if err == nil {
			t.Fatal("the imessage-shaped package without triage_rules was accepted from an untrusted source")
		}
		if !strings.Contains(err.Error(), extension.TriageRulesField) {
			t.Fatalf("expected the triage_rules gate error, got: %v", err)
		}
	}

	t.Run("dev", func(t *testing.T) {
		_, err := reg.AddDevContext(ctx, dir, nil, nil)
		assertTriageRejected(t, err)
	})

	t.Run("upload", func(t *testing.T) {
		pkg := tarDir(t, dir)
		_, err := reg.PreviewUpload(ctx, "imessage.tar.gz", bytes.NewReader(pkg), "")
		assertTriageRejected(t, err)
	})

	t.Run("remote", func(t *testing.T) {
		reg.RemoteManifest = func(context.Context, extension.Remote) (*extension.Manifest, error) {
			return imessageLike(imessageTestVersion), nil
		}
		_, err := reg.Preview(ctx, "remote:rpc=/tmp/persona-imessage-triage-test.sock", "")
		assertTriageRejected(t, err)
	})

	t.Run("private market", func(t *testing.T) {
		pkg := tarDir(t, dir)
		sum := sha256.Sum256(pkg)
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(pkg)
		}))
		t.Cleanup(srv.Close)
		spec, err := extension.ParseMarket(srv.URL + "/index.json")
		if err != nil {
			t.Fatal(err)
		}
		mk := &extension.Market{Spec: spec, Client: srv.Client()}
		raw, err := json.Marshal(imessageLike(imessageTestVersion))
		if err != nil {
			t.Fatal(err)
		}
		m, err := extension.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		e := &extension.MarketEntry{
			Manifest: raw,
			Parsed:   m,
			Packages: []extension.MarketPackage{{URL: srv.URL + "/pkg.tar.gz", SHA256: hex.EncodeToString(sum[:])}},
		}
		_, err = reg.PreviewMarket(ctx, mk, "private-imessage-market", e, "")
		assertTriageRejected(t, err)
	})
}

func pluginsNeedTriageNames(t *testing.T, h *Manager) []string {
	t.Helper()
	raw, err := pluginsCall(t, h, assistantwire.PluginsNeedTriage, map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Names []string `json:"names"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out.Names
}

// Upgrading built-in imessage to the verified official package must succeed without an inbox.triage model
// (no 409 needs_triage_model), must not block clearing inbox.triage (422 triage_model_in_use), and must
// allow disabling and re-enabling without a triage model.
func TestIMessageOfficialHandoffUpgradeWithoutTriageModel(t *testing.T) {
	needsIMessageModule(t)
	h, phone := imessageCutoverHub(t, "")
	setUpBuiltinIMessageRow(t, h, []string{"mac"}, true)
	if code, out := imessagePutAI(t, h, false); code != 200 {
		t.Fatalf("set Hand to Persona off: %d %+v", code, out)
	}
	mid := stageOfficialIMessageMarket(t, h, phone, imessagePackageDir(t, imessageTestVersion))
	withTriageModel(t, h, false)

	handoffIMessage(t, h, phone, mid)
	waitLong(t, "the package's single imessage connector", func() bool {
		return imessageOneConnectorIs(h, true)
	})

	p := h.extensions.reg.SnapshotExact(imessageExtensionID)
	if p == nil || p.Record.Source != extension.SourceInstalled || !p.Record.Enabled || !p.Record.VerifiedBuiltinPredecessor() {
		t.Fatalf("official imessage handoff without triage model did not stick: %+v", p)
	}
	if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
		t.Fatalf("official imessage provider must not block clearing inbox.triage, got %v", got)
	}

	mux := h.routes()
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("disable official imessage: %d %+v", code, out)
	}
	if err := h.extensions.reg.CheckEnable(t.Context(), imessageExtensionID, true); err != nil {
		t.Fatalf("CheckEnable official imessage without triage model: %v", err)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("re-enable official imessage without triage model: %d %+v", code, out)
	}
	if p := h.extensions.reg.SnapshotExact(imessageExtensionID); p == nil || !p.Record.Enabled {
		t.Fatalf("official imessage was not re-enabled: %+v", p)
	}
}

// On every build tag, an already-installed verified official imessage package (including one verified with a
// retired official signing key) can be disabled and re-enabled with triageUsable=false and is excluded from
// plugins.need_triage, while ordinary inbox extensions without fallback are still gated and reported.
func TestIMessageOfficialEnableAndNeedTriageOnAllBuilds(t *testing.T) {
	h, phone, _ := marketHub(t)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	dir := imessagePackageDir(t, imessageTestVersion)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	if err := h.store.(extension.Store).PutExtension(t.Context(), officialIMessageRow(imessageTestMarket, true, `{"machines":["mac"]}`)); err != nil {
		t.Fatal(err)
	}
	restartWithIMessageMarket(t, h)
	withTriageModel(t, h, false)

	if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
		t.Fatalf("official imessage must not appear in plugins.need_triage, got %v", got)
	}

	mux := h.routes()
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("disable official imessage: %d %+v", code, out)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("re-enable official imessage without triage model: %d %+v", code, out)
	}

	// Install an ordinary inbox extension alongside official imessage: only the ordinary extension needs triage.
	pkg := notesPackage(t, "1.0.0")
	editManifest(t, pkg, asInbox(false, true))
	pv := previewDir(t, h, pkg)
	if code, out := install(t, h, pv); code != 409 || out["code"] != "needs_triage_model" {
		t.Fatalf("ordinary inbox extension installed without triage model: %d %+v", code, out)
	}
	withTriageModel(t, h, true)
	if code, out := install(t, h, pv); code != 200 {
		t.Fatalf("ordinary inbox extension with triage model: %d %+v", code, out)
	}
	if got := pluginsNeedTriageNames(t, h); !slices.Equal(got, []string{"Example Notes"}) {
		t.Fatalf("plugins.need_triage = %v, want [Example Notes]", got)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/plugins/example-notes/-/enabled", h.cfg.Token, `{"enabled": false}`); code != 200 {
		t.Fatalf("disable example-notes: %d %+v", code, out)
	}
	withTriageModel(t, h, false)
	if code, out := call(t, mux, "PUT", "/api/v1/plugins/example-notes/-/enabled", h.cfg.Token, `{"enabled": true}`); code != 409 || out["code"] != "needs_triage_model" {
		t.Fatalf("re-enabling ordinary inbox extension without triage model: %d %+v", code, out)
	}

	// A package signed with a retired official signing key keeps the exemption on re-enable and plugins.need_triage.
	retired := newMarketKey(t)
	prev := extension.Official.PreviousSigningKeys
	extension.Official.PreviousSigningKeys = append(slices.Clone(prev), retired.text)
	t.Cleanup(func() { extension.Official.PreviousSigningKeys = prev })

	row := officialIMessageRow(imessageTestMarket, true, `{"machines":["mac"]}`)
	row.MarketKey = retired.text
	if err := h.store.(extension.Store).PutExtension(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	restartWithIMessageMarket(t, h)
	withTriageModel(t, h, false)
	if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
		t.Fatalf("retired-key official imessage must not appear in plugins.need_triage, got %v", got)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("disable retired-key official imessage: %d %+v", code, out)
	}
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("re-enable retired-key official imessage without triage model: %d %+v", code, out)
	}
}

// Security boundary: only a package verified against the pinned official market AND matching the Messages
// hand-off manifest shape is exempted for its imessage connector. Untrusted origins, private markets, wrong
// signing keys, wrong manifest shapes, extra non-fallback inbox connectors, and other extension IDs still fail
// with errNeedsTriageModel when triageUsable is false.
func TestIMessageInboxTriageExemptionSecurityBoundary(t *testing.T) {
	h, _, _ := marketHub(t)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	seedIMessageOfficialMarket(h)
	// Seed a private market alongside the official market.
	ms := h.marketsState()
	ms.mu.Lock()
	ms.byID["private"] = &marketState{rec: extension.MarketRecord{ID: "private", Spec: "https://private.example/plugins/index.json"}}
	ms.mu.Unlock()
	withTriageModel(t, h, false)

	goodManifest := imessageLike(imessageTestVersion)
	goodRecord := officialIMessageRow(imessageTestMarket, false, `{"machines":["mac"]}`)

	if err := h.canEnableExtension(t.Context(), goodRecord, goodManifest); err != nil {
		t.Fatalf("verified official hand-off imessage should be exempt, got: %v", err)
	}

	noNode := imessageLike(imessageTestVersion)
	noNode.Node = nil

	denoRuntime := imessageLike(imessageTestVersion)
	denoRuntime.Runtime = &extension.Runtime{Mode: extension.RuntimeDeno}

	nodeHTTP := imessageLike(imessageTestVersion)
	nodeHTTP.Node.HTTP = true

	linuxNode := imessageLike(imessageTestVersion)
	linuxNode.Node.Command = extension.Command{ByPlatform: map[string]string{"linux-amd64": "bin/imessage"}}

	extraConfig := imessageLike(imessageTestVersion)
	extraConfig.Configuration = json.RawMessage(`{"type":"object","properties":{"machines":{"type":"array","items":{"type":"string"}},"triage_rules":{"type":"string"}}}`)

	extraConnector := imessageLike(imessageTestVersion)
	bothConns, err := json.Marshal([]extension.ConnectorItem{
		{ID: imessagewire.ID, Name: "信息", Capabilities: []string{"status", "inbox"}},
		{ID: "extra", Name: "Extra", Capabilities: []string{"status", "inbox"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	extraConnector.Contributes["connectors"] = bothConns

	otherIDManifest := imessageLike(imessageTestVersion)
	otherIDManifest.ID = "other-inbox"
	otherIDRecord := goodRecord
	otherIDRecord.ID = "other-inbox"
	otherIDRecord.Origin = extension.MarketOrigin(imessageTestMarket, "other-inbox")

	wrongKey := newMarketKey(t)

	for _, tc := range []struct {
		name string
		rec  extension.Record
		m    *extension.Manifest
	}{
		{"dir origin", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: "dir:/tmp/imessage"}, goodManifest},
		{"upload origin", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: "upload:imessage.tar.gz"}, goodManifest},
		{"https origin", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: "https://example.com/imessage.tar.gz"}, goodManifest},
		{"remote plugin", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: goodRecord.Origin, MarketKey: goodRecord.MarketKey, Remote: &extension.Remote{RPCSocket: "/tmp/imessage.sock"}}, goodManifest},
		{"dev source", extension.Record{ID: imessagewire.ID, Source: extension.SourceDev, Origin: "dev:/tmp/imessage"}, goodManifest},
		{"private market", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: extension.MarketOrigin("private", imessagewire.ID), MarketKey: goodRecord.MarketKey}, goodManifest},
		{"unknown market", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: extension.MarketOrigin("missing", imessagewire.ID), MarketKey: goodRecord.MarketKey}, goodManifest},
		{"empty market key", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: goodRecord.Origin, MarketKey: ""}, goodManifest},
		{"wrong market key", extension.Record{ID: imessagewire.ID, Source: extension.SourceInstalled, Origin: goodRecord.Origin, MarketKey: wrongKey.text}, goodManifest},
		{"official wrong shape: no node", goodRecord, noNode},
		{"official wrong shape: deno runtime", goodRecord, denoRuntime},
		{"official wrong shape: node http", goodRecord, nodeHTTP},
		{"official wrong shape: linux node", goodRecord, linuxNode},
		{"official wrong shape: extra config", goodRecord, extraConfig},
		{"official extra inbox connector", goodRecord, extraConnector},
		{"other extension id", otherIDRecord, otherIDManifest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !h.needsTriageModel(tc.rec, tc.m) {
				t.Fatalf("%s: needsTriageModel = false, want true", tc.name)
			}
			err := h.canEnableExtension(t.Context(), tc.rec, tc.m)
			if !errors.Is(err, errNeedsTriageModel) {
				t.Fatalf("%s: canEnableExtension = %v, want errNeedsTriageModel", tc.name, err)
			}
		})
	}
}
