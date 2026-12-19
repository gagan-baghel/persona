package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

// stopIMessageProviderOnCleanup stops a bridge a test filled through applyIMessage so its status loop does not leak
// past the test (the production Run shutdown is covered separately by TestIMessageProviderStopsOnManagerShutdown).
func stopIMessageProviderOnCleanup(t *testing.T, h *Manager) {
	t.Helper()
	t.Cleanup(func() {
		if err := h.imessageSettingsMu.lock(context.Background()); err == nil {
			h.replaceIMessageProviderLocked(nil)
			h.imessageSettingsMu.unlock()
		}
	})
}

// imessageRoutesWantNotConfigured drives the status and chats routes and asserts the 404 not_configured answer every
// no-surface state must produce.
func imessageRoutesWantNotConfigured(t *testing.T, h *Manager) {
	t.Helper()
	mux := h.routes()
	for _, path := range []string{
		"/api/v1/imessage",
		"/api/v1/imessage/chats",
		"/api/v1/imessage/chats/imessage-0123456789ab/messages",
	} {
		code, out := call(t, mux, http.MethodGet, path, h.cfg.Token, "")
		if code != http.StatusNotFound || out["code"] != "not_configured" {
			t.Errorf("%s: code=%d out=%v, want 404 not_configured", path, code, out)
		}
	}
}

type imessageSwitchStore struct {
	*extensionStore
	beforeDisable func()
}

func (s *imessageSwitchStore) PutExtension(ctx context.Context, row extension.Record) error {
	if row.ID == imessagewire.ID && !row.Enabled && s.beforeDisable != nil {
		s.beforeDisable()
	}
	return s.extensionStore.PutExtension(ctx, row)
}

func TestIMessageSurfaceDuringSettingsWrite(t *testing.T) {
	needsIMessageModule(t)
	h := newTestManager(t)
	store := &imessageSwitchStore{extensionStore: newExtensionStore()}
	h.store = store
	imessageNode(t, h, imessageConnectorAnswer)
	h.cfg.IMessage = &imessagewire.Config{Machine: "mac"}
	startTestExtensions(t, h)
	stopIMessageProviderOnCleanup(t, h)
	c := requireOneIMessage(t, h)
	if imessageMacOf(h) != "mac" || !h.imessageSharingAllowed(c) {
		t.Fatal("expected the selected Mac to serve owner and shared reads")
	}

	// The old row still matches the running program until the write returns.
	checked := false
	store.beforeDisable = func() {
		checked = true
		h.applyIMessageHold(t.Context())
		if h.imessageSurface() != nil || h.imessageSharingAllowed(c) || h.connectors.Enabled(imessagewire.ID) {
			t.Error("the previous reader remained available during disable")
		}
	}
	reg := h.extensions.reg
	if err := reg.SetEnabled(t.Context(), imessagewire.ID, false, "test"); err != nil || !checked {
		t.Fatalf("disable reached store = %t, err = %v", checked, err)
	}
	if err := reg.SetEnabled(t.Context(), imessagewire.ID, true, "test"); err != nil {
		t.Fatal(err)
	}
	if imessageMacOf(h) != "mac" || !h.imessageSharingAllowed(requireOneIMessage(t, h)) || h.imessageSharingAllowed(c) {
		t.Fatal("only the new revision should serve reads on the same Mac")
	}
}

// A staged row whose replacement failed owns no connector. The previous
// program may still occupy the slot but can no longer serve owner requests.
func TestIMessageSurfaceArbitrationRejectedRegistration(t *testing.T) {
	needsIMessageModule(t)
	h := builtinIMessageConnectorHub(t, "")
	before := requireOneIMessage(t, h)
	stageOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	stopIMessageProviderOnCleanup(t, h)
	h.applyIMessage() // the row-change tail: installed row -> applyIMessageProvider fills the bridge

	if p := h.imessageProvider.Load(); p == nil {
		t.Fatal("precondition: the approved row filled the provider bridge")
	}
	if requireOneIMessage(t, h) != before || !imessageOneConnectorIs(h, false) {
		t.Fatal("unregistered package replaced the built-in")
	}
	if s := h.imessageSurface(); s != nil {
		t.Fatalf("surface after a rejected package registration = %T, want nil", s)
	}
	imessageRoutesWantNotConfigured(t, h)
}

// TestIMessageSurfaceArbitrationMissingConnector is the missing-connector half, run on every build tag (including
// persona_core_only where no built-in connector exists): the approved row and its picked Mac fill h.imessageProvider, but
// no imessage connector is registered at all (the package program/connector never came up). The bridge pointer alone
// must not expose direct provider reads.
func TestIMessageSurfaceArbitrationMissingConnector(t *testing.T) {
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, imessageStatusAnswer("ok"))
	stageOfficialIMessageRow(t, h, `{"machines":["mac"]}`)
	stopIMessageProviderOnCleanup(t, h)

	if c := h.connectors.Get(imessagewire.ID); c != nil {
		t.Fatalf("precondition: no imessage connector before reconciliation, got %T", c)
	}
	h.applyIMessage() // fills the bridge for the approved row; the installed branch never registers a connector itself

	if p := h.imessageProvider.Load(); p == nil {
		t.Fatal("precondition: applyIMessage filled the provider bridge")
	}
	if c := h.connectors.Get(imessagewire.ID); c != nil {
		t.Fatalf("applyIMessage must not register the package connector itself, got %T", c)
	}
	if s := h.imessageSurface(); s != nil {
		t.Fatalf("surface with a missing package connector = %T, want nil", s)
	}
	imessageRoutesWantNotConfigured(t, h)
}

// stageOfficialIMessageRowWithoutConnector stages the approved official imessage row with its connector
// contribution absent from the effective manifest (a disabled/removed connector contribution): the registry loads
// the approved row and seeds the official market spec, but the package has no imessage connector to register. It
// does not fire ps.changed; the caller drives the reconciliation.
func stageOfficialIMessageRowWithoutConnector(t *testing.T, h *Manager, config string) *extension.Registry {
	t.Helper()
	ctx := context.Background()
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	dir := imessagePackageDir(t, imessageTestVersion)
	placeIMessagePackage(t, h, dir, imessageTestVersion)
	// predecessor=true matches stageOfficialIMessageRow: the row takes the built-in imessage slot through the
	// verified hand-off, so Load keeps it enabled instead of marking an identity change invalid.
	row := officialIMessageRow(imessageTestMarket, true, config)

	var manifest extension.Manifest
	if err := json.Unmarshal(row.Manifest, &manifest); err != nil {
		t.Fatalf("parse fixture manifest: %v", err)
	}
	delete(manifest.Contributes, "connectors")
	raw, err := json.Marshal(&manifest)
	if err != nil {
		t.Fatal(err)
	}
	row.Manifest = raw
	if err := h.store.(extension.Store).PutExtension(ctx, row); err != nil {
		t.Fatalf("put approved row without the connector contribution: %v", err)
	}
	reg := h.extensions.reg
	reg.AllowBuiltinHandoff(imessagewire.ID)
	if err := reg.Load(ctx); err != nil {
		t.Fatalf("reload registry with the contribution-disabled row: %v", err)
	}
	seedIMessageOfficialMarket(h)
	return reg
}

// TestIMessageSurfaceArbitrationDisabledContribution is the disabled-contribution half, on every build tag: the
// approved enabled row stays approved with a picked Mac and applyIMessage fills the bridge, but its connector
// contribution is disabled/absent so the generic extension path registers no imessage connector. The row therefore
// owns no live imessage connector and the surface must be nil.
func TestIMessageSurfaceArbitrationDisabledContribution(t *testing.T) {
	h, _ := imessageMarketHub(t)
	imessageNode(t, h, imessageStatusAnswer("ok"))
	stageOfficialIMessageRowWithoutConnector(t, h, `{"machines":["mac"]}`)
	stopIMessageProviderOnCleanup(t, h)

	h.extensions.changed(extension.Change{ID: imessageExtensionID, Kind: "installed"})

	if c := h.connectors.Get(imessagewire.ID); c != nil {
		t.Fatalf("a disabled connector contribution must register no imessage connector, got %T", c)
	}
	h.imessageSettingsMu.lock(context.Background())
	p := h.imessageProvider.Load()
	h.imessageSettingsMu.unlock()
	if p != nil {
		t.Fatal("disabled contribution started a reader")
	}
	if s := h.imessageSurface(); s != nil {
		t.Fatalf("surface with a disabled connector contribution = %T, want nil", s)
	}
	imessageRoutesWantNotConfigured(t, h)
}

// TestIMessageProviderStopsOnManagerShutdown is the lifecycle regression for the second Round-1 finding: a
// providerReader bridge live when Manager.Run's context ends must be canceled and cleared by the Run shutdown path
// (stopIMessageProviderForShutdown), and its status loop goroutine must exit. Before the fix the loop was built from
// context.Background and Run never touched h.imessageProvider, so the loop outlived Run and kept the manager (and
// its Mac call path) alive.
func TestIMessageProviderStopsOnManagerShutdown(t *testing.T) {
	h := newRunOrderTestManager(t)
	// A fake Mac makes the bridge's initial Check exercise the real imessageCall path.
	imessageNode(t, h, imessageStatusAnswer("ok"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- h.Run(ctx) }()
	select {
	case <-h.Started():
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not reach Started within 30s")
	}

	reader := newProviderReader(h, "mac", "示例 Mac")
	t.Cleanup(reader.stop) // safety net if the assertion fails before Run's cleanup runs
	if err := h.imessageSettingsMu.lock(context.Background()); err != nil {
		t.Fatalf("lock imessage settings: %v", err)
	}
	h.replaceIMessageProviderLocked(reader)
	h.imessageSettingsMu.unlock()

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("Manager.Run returned error after cancel: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Manager.Run did not return within 30s after cancel")
	}

	h.imessageSettingsMu.lock(context.Background())
	remaining := h.imessageProvider.Load()
	h.imessageSettingsMu.unlock()
	if remaining != nil {
		t.Fatal("Manager.Run shutdown left h.imessageProvider set; the bridge was not canceled and cleared")
	}
	select {
	case <-reader.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the providerReader status loop outlived Manager.Run shutdown")
	}
}
