//go:build persona_without_imessage || persona_core_only

package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestIMessageOrphanBuiltinRowAdoptedByOfficialPackage(t *testing.T) {
	h, phone, _ := marketHub(t)
	_, _ = imessageNode(t, h, imessageConnectorAnswer)
	ctx := context.Background()
	orphan := savedIMessageBuiltin()
	if err := h.store.(*marketTestStore).PutExtension(ctx, orphan); err != nil {
		t.Fatal(err)
	}
	if reg := restartExtensions(h); reg.Get(imessageExtensionID) != nil || reg.SnapshotExact(imessageExtensionID) != nil {
		t.Fatal("the orphan built-in imessage row must stay dormant and unlisted on a build without the module")
	}

	mid := stageOfficialIMessageMarket(t, h, phone, imessagePackageDirExiting(t, "1.0.0"))
	if item := imessageCatalogItem(t, h, phone); item["installed"] != nil || item["upgradable"] == true {
		t.Fatalf("the dormant orphan must be offered as an install/adoption, not an upgrade: %+v", item)
	}
	mux := h.routes()
	code, preview := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone,
		fmt.Sprintf(`{"market":%q,"extension":"imessage"}`, mid))
	if code != 200 || preview["upgrade"] == true {
		t.Fatalf("adoption preview %d %+v", code, preview)
	}
	code, installed := call(t, mux, "POST", "/api/v1/extensions/-/install", phone,
		fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview["preview_id"], preview["permissions_digest"]))
	if code != 200 {
		t.Fatalf("adoption install %d %+v", code, installed)
	}
	if opID, _ := installed["operation_id"].(string); opID != "" {
		waitOp(t, h, opID, opSucceeded, opFailed)
	}
	p := h.extensions.reg.SnapshotExact(imessageExtensionID)
	if p == nil {
		t.Fatal("the adopted imessage row is not listed")
	}
	rec := p.Record
	if rec.Source != extension.SourceInstalled || !rec.VerifiedBuiltinPredecessor() ||
		rec.PreviousOrigin != "builtin:imessage" || rec.PreviousVersion != "1.2.3" || rec.Version != imessageTestVersion {
		t.Fatalf("the adoption did not take the built-in slot: %+v", rec)
	}
	if !sameValue(rec.Config, orphan.Config) {
		t.Fatalf("the orphan's Mac config was not kept: %s", rec.Config)
	}
	if !rec.Enabled {
		t.Fatal("the adoption must keep the orphan's enabled switch")
	}
	if got := h.reportModules(); !slices.Contains(got, extwire.ModuleProvider{ID: "imessage", On: true}) {
		t.Fatalf("reportModules after adoption %+v, want imessage on", got)
	}
	h.connectors = connector.NewRegistry(nil) // a restart rebuilds the connector registry too
	reg := restartExtensions(h)
	reloadMarkets(h)
	p2 := reg.SnapshotExact(imessageExtensionID)
	if p2 == nil || p2.Record.Source != extension.SourceInstalled || !sameValue(p2.Record.Config, orphan.Config) {
		t.Fatalf("the adoption did not survive a restart: %+v", p2)
	}
}

// (f) A local directory upload of an imessage package over the dormant built-in orphan is refused with the identity
// error; the orphan row and its config stay as they were.
func TestIMessageLocalUploadOverOrphanRefused(t *testing.T) {
	h, _, _ := marketHub(t)
	_, _ = imessageNode(t, h, imessageConnectorAnswer)
	ctx := context.Background()
	orphanManifest := `{"manifest_version":1,"id":"imessage","name":"信息（iMessage）","version":"1.2.3",` +
		`"contributes":{"connectors":[{"id":"imessage","name":"信息"}]},` +
		`"configuration":` + string(imessageConfigSchema()) + `,"node":{"command":"builtin","machines":"machines"}}`
	at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	orphanConfig := json.RawMessage(`{"machines":["mac"]}`)
	store := h.store.(*marketTestStore)
	if err := store.PutExtension(ctx, extension.Record{
		ID: imessageExtensionID, Source: extension.SourceBuiltin, Version: "1.2.3", Manifest: json.RawMessage(orphanManifest),
		Config: orphanConfig, Enabled: true, InstalledAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	restartExtensions(h)
	before := storedIMessageRow(t, h)

	mux := h.routes()
	master := h.cfg.Token
	// The upload declares triage_rules so it clears the generic admission gate (the source-aware exemption is only
	// for the verified official market); it must then be refused by the dormant-slot identity guard at commit.
	code, pv := call(t, mux, "POST", "/api/v1/plugins/-/preview", master,
		`{"source": "dir:`+imessagePackageDirWithTriage(t, "2.0.0")+`"}`)
	if code != 200 || pv["preview_id"] == nil {
		t.Fatalf("the triage-compliant local upload should preview past admission: %d %+v", code, pv)
	}
	code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"]))
	if code == 200 || (!strings.Contains(fmt.Sprint(out), "identity") && !strings.Contains(fmt.Sprint(out), "身份")) {
		t.Fatalf("the local upload was installed over the orphan: %d %+v", code, out)
	}
	after := storedIMessageRow(t, h)
	if after.Source != before.Source || after.Version != before.Version || !sameValue(after.Config, before.Config) ||
		after.Enabled != before.Enabled {
		t.Fatalf("the refused upload changed the orphan row:\nbefore %+v\nafter  %+v", before, after)
	}
	if h.extensions.reg.Get(imessageExtensionID) != nil {
		t.Fatal("the refused upload is listed")
	}
}

// On builds without the compiled-in imessage module (persona_without_imessage / persona_core_only), both fresh
// catalog install and dormant built-in orphan adoption of the verified official imessage package succeed without
// an inbox.triage model.
func TestIMessageOfficialFreshInstallAndOrphanAdoptWithoutTriageModel(t *testing.T) {

	t.Run("fresh install", func(t *testing.T) {
		h, phone, _ := marketHub(t)
		mid := stageOfficialIMessageMarket(t, h, phone, imessagePackageDirExiting(t, imessageTestVersion))
		withTriageModel(t, h, false)

		mux := h.routes()
		code, pv := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone,
			fmt.Sprintf(`{"market":%q,"extension":"imessage"}`, mid))
		if code != 200 {
			t.Fatalf("fresh preview: %d %+v", code, pv)
		}
		code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", phone,
			fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"]))
		if code != 200 {
			t.Fatalf("fresh install without triage model: %d %+v", code, out)
		}
		if opID, _ := out["operation_id"].(string); opID != "" {
			waitOp(t, h, opID, opSucceeded, opFailed)
		}
		p := h.extensions.reg.SnapshotExact(imessageExtensionID)
		if p == nil || p.Record.Source != extension.SourceInstalled || !p.Record.Enabled {
			t.Fatalf("fresh official imessage install missing/disabled: %+v", p)
		}
		if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
			t.Fatalf("fresh official imessage must not require triage model, got %v", got)
		}
		if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": false}`); code != 200 {
			t.Fatalf("disable: %d %+v", code, out)
		}
		if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", phone, `{"enabled": true}`); code != 200 {
			t.Fatalf("re-enable without triage model: %d %+v", code, out)
		}
	})

	t.Run("orphan adoption", func(t *testing.T) {
		h, phone, _ := marketHub(t)
		_, _ = imessageNode(t, h, imessageConnectorAnswer)
		orphanManifest := `{"manifest_version":1,"id":"imessage","name":"信息（iMessage）","version":"1.2.3",` +
			`"contributes":{"connectors":[{"id":"imessage","name":"信息","capabilities":["status","tools","events","inbox","archive","machines"],"kinds":["dm","group"]}]},` +
			`"configuration":` + string(imessageConfigSchema()) + `,"node":{"command":"builtin","machines":"machines"}}`
		at := time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
		orphanConfig := json.RawMessage(`{"machines":["mac"]}`)
		if err := h.store.(*marketTestStore).PutExtension(t.Context(), extension.Record{
			ID: imessageExtensionID, Source: extension.SourceBuiltin, Version: "1.2.3", Manifest: json.RawMessage(orphanManifest),
			Config: orphanConfig, Enabled: true, InstalledAt: at, UpdatedAt: at,
		}); err != nil {
			t.Fatal(err)
		}
		restartExtensions(h)

		mid := stageOfficialIMessageMarket(t, h, phone, imessagePackageDirExiting(t, imessageTestVersion))
		withTriageModel(t, h, false)

		mux := h.routes()
		code, pv := call(t, mux, "POST", "/api/v1/extensions/-/catalog/preview", phone,
			fmt.Sprintf(`{"market":%q,"extension":"imessage"}`, mid))
		if code != 200 {
			t.Fatalf("adoption preview: %d %+v", code, pv)
		}
		code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", phone,
			fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"]))
		if code != 200 {
			t.Fatalf("orphan adoption without triage model: %d %+v", code, out)
		}
		if opID, _ := out["operation_id"].(string); opID != "" {
			waitOp(t, h, opID, opSucceeded, opFailed)
		}
		p := h.extensions.reg.SnapshotExact(imessageExtensionID)
		if p == nil || p.Record.Source != extension.SourceInstalled || !p.Record.Enabled || !p.Record.VerifiedBuiltinPredecessor() ||
			!sameValue(p.Record.Config, orphanConfig) {
			t.Fatalf("adopted official imessage row unexpected: %+v", p)
		}
		if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
			t.Fatalf("adopted official imessage must not require triage model, got %v", got)
		}
	})
}

// End-to-end HTTP checks on builds without built-in imessage: local dir, private market, and wrong-shape
// official-market imessage packages (declaring triage_rules to pass preview) still return 409 needs_triage_model
// on install and re-enable when triageUsable=false, and still appear in plugins.need_triage when enabled.
func TestIMessageUntrustedAndWrongShapeStillNeedTriageHTTP(t *testing.T) {

	verifyGatedLifecycle := func(t *testing.T, h *Manager, auth string, preview func() map[string]any) {
		t.Helper()
		mux := h.routes()
		withTriageModel(t, h, false)
		pv := preview()
		spec := fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, pv["preview_id"], pv["permissions_digest"])
		code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", auth, spec)
		if code != 409 || out["code"] != "needs_triage_model" {
			t.Fatalf("install without triage model = %d %+v, want 409 needs_triage_model", code, out)
		}
		if h.extensions.reg.Get(imessageExtensionID) != nil {
			t.Fatal("refused package must not be installed")
		}

		withTriageModel(t, h, true)
		code, out = call(t, mux, "POST", "/api/v1/extensions/-/install", auth, spec)
		if code != 200 {
			t.Fatalf("install with triage model = %d %+v, want 200", code, out)
		}
		if opID, _ := out["operation_id"].(string); opID != "" {
			waitOp(t, h, opID, opSucceeded, opFailed)
		}
		if got := pluginsNeedTriageNames(t, h); len(got) != 1 {
			t.Fatalf("enabled untrusted/wrong-shape imessage must block clearing inbox.triage, got %v", got)
		}

		if code, out := call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", auth, `{"enabled": false}`); code != 200 {
			t.Fatalf("disable = %d %+v", code, out)
		}
		if got := pluginsNeedTriageNames(t, h); len(got) != 0 {
			t.Fatalf("disabled package must not block clearing inbox.triage, got %v", got)
		}
		withTriageModel(t, h, false)
		code, out = call(t, mux, "PUT", "/api/v1/extensions/imessage/-/enabled", auth, `{"enabled": true}`)
		if code != 409 || out["code"] != "needs_triage_model" {
			t.Fatalf("re-enable without triage model = %d %+v, want 409 needs_triage_model", code, out)
		}
		if p := h.extensions.reg.Get(imessageExtensionID); p == nil || p.Record.Enabled {
			t.Fatalf("refused re-enable left extension enabled: %+v", p)
		}
	}

	t.Run("local dir", func(t *testing.T) {
		h, _, _ := marketHub(t)
		dir := imessagePackageDirWithTriage(t, "2.0.0")
		verifyGatedLifecycle(t, h, h.cfg.Token, func() map[string]any {
			code, pv := call(t, h.routes(), "POST", "/api/v1/extensions/-/preview", h.cfg.Token, `{"source":"dir:`+dir+`"}`)
			if code != 200 {
				t.Fatalf("dir preview = %d %+v", code, pv)
			}
			return pv
		})
	})

	t.Run("private market", func(t *testing.T) {
		h, phone, _ := marketHub(t)
		dir := imessagePackageDirWithTriage(t, "2.0.0")
		pkg := tarDir(t, dir)
		var srv *httptest.Server
		srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/plugins/index.json":
				ix, _ := json.Marshal(map[string]any{"market_version": 1, "name": "Private",
					"extensions": []any{marketEntry(t, dir, srv.URL+"/plugins/imessage.tar.gz", pkg)}})
				_, _ = w.Write(ix)
			case "/plugins/imessage.tar.gz":
				_, _ = w.Write(pkg)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Cleanup(srv.Close)
		h.extensions.markets.client = srv.Client()

		code, mk := call(t, h.routes(), "POST", "/api/v1/extensions/-/markets", phone,
			fmt.Sprintf(`{"spec":%q}`, srv.URL+"/plugins/index.json"))
		if code != 200 {
			t.Fatalf("add private market = %d %+v", code, mk)
		}
		mid := fmt.Sprint(mk["id"])
		verifyGatedLifecycle(t, h, phone, func() map[string]any {
			code, pv := call(t, h.routes(), "POST", "/api/v1/extensions/-/catalog/preview", phone,
				fmt.Sprintf(`{"market":%q,"extension":"imessage"}`, mid))
			if code != 200 {
				t.Fatalf("private market preview = %d %+v", code, pv)
			}
			return pv
		})
	})

	t.Run("official market wrong shape", func(t *testing.T) {
		h, phone, _ := marketHub(t)
		// Official signed package with triage_rules in configuration: fails builtinHandoffShape so it is treated
		// as an ordinary inbox extension that needs inbox.triage.
		mid := stageOfficialIMessageMarket(t, h, phone, imessagePackageDirWithTriage(t, "2.0.0"))
		verifyGatedLifecycle(t, h, phone, func() map[string]any {
			code, pv := call(t, h.routes(), "POST", "/api/v1/extensions/-/catalog/preview", phone,
				fmt.Sprintf(`{"market":%q,"extension":"imessage"}`, mid))
			if code != 200 {
				t.Fatalf("wrong-shape official preview = %d %+v", code, pv)
			}
			return pv
		})
	})
}
