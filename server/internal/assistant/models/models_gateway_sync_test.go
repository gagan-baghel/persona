package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

type gatewaySyncTestHost struct {
	*launcherInventoryHost
	store       platform.Store
	agent       string
	agentModels []proto.AgentModel
	presets     []LauncherPreset
}

func newGatewaySyncTest(t *testing.T, store platform.Store) (*Component, *gatewaySyncTestHost) {
	t.Helper()
	if store == nil {
		store = &platformtest.MemStore{}
	}
	h := &gatewaySyncTestHost{launcherInventoryHost: newLauncherInventoryHost(), store: store}
	c := New(h)
	c.SetModelsSecret(secretkey.New(filepath.Join(t.TempDir(), "key")))
	c.LauncherRoutes()
	return c, h
}

func (h *gatewaySyncTestHost) Store() platform.Store                           { return h.store }
func (*gatewaySyncTestHost) DeviceList(context.Context) []assistantwire.Device { return nil }
func (*gatewaySyncTestHost) SecretRefs() LauncherSecrets                       { return nil }
func (*gatewaySyncTestHost) Logf(string, ...any)                               {}
func (*gatewaySyncTestHost) HistoryTimeout() time.Duration                     { return time.Second }

func (h *gatewaySyncTestHost) Call(ctx context.Context, device, method string, params, out any) error {
	if method == assistantwire.DeviceLaunchersModels {
		agent := h.agent
		if agent == "" {
			agent = "claude"
		}
		*out.(*proto.LauncherModels) = proto.LauncherModels{Agent: agent, Models: slices.Clone(h.agentModels)}
		return nil
	}
	return h.launcherInventoryHost.Call(ctx, device, method, params, out)
}

func (h *gatewaySyncTestHost) AppCall(_ context.Context, _, method string, _, out any) error {
	if method == assistantwire.PluginsPresets {
		raw, err := json.Marshal(map[string][]LauncherPreset{"presets": h.presets})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return nil
}

func gatewayTestRequest(c *Component, method, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c.host.(*gatewaySyncTestHost).mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	return w
}

func putGatewayTestLauncher(t *testing.T, c *Component, l StoredLauncher) {
	t.Helper()
	if err := c.PutSetting(t.Context(), LaunchersManagedKey, []StoredLauncher{l}); err != nil {
		t.Fatal(err)
	}
}

const gatewayTestPath = "/api/v1/launchers/example-gateway"

func gatewayTestLauncher(base string) StoredLauncher {
	return StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "example-gateway", Kind: "launcher", API: "messages", Auth: "bearer", BaseURL: base,
		Model: "former-default", SmallModel: "former-small", SubagentModel: "former-subagent", SonnetModel: "former-tier",
		Models: []proto.ProviderModel{{ID: "former-pick"}, {ID: "former-default"}, {ID: "typed-model", Manual: true}, {ID: "live-stable", Name: "My stable model"}},
	}}
}

func gatewayView(t *testing.T, s *Component, method, path string) LauncherView {
	t.Helper()
	return decodeGatewayView(t, gatewayTestRequest(s, method, path, ""))
}

func decodeGatewayView(t *testing.T, r *httptest.ResponseRecorder) LauncherView {
	t.Helper()
	var data struct{ Launcher LauncherView }
	if err := json.Unmarshal(r.Body.Bytes(), &data); err != nil || r.Code != http.StatusOK {
		t.Fatalf("launcher response = %d %s (%v)", r.Code, r.Body, err)
	}
	return data.Launcher
}

func modelIDs(models []proto.ProviderModel) []string {
	ids := make([]string, 0, len(models))
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	return ids
}

// Stop a recursive catalog read at its second scan so a regression fails the test before the stack overflows.
type gatewayBindingReadStore struct {
	platformtest.MemStore
	modelScans int
}

func (s *gatewayBindingReadStore) SettingsPrefix(ctx context.Context, prefix string) (map[string]json.RawMessage, error) {
	if prefix == ModelKeyPrefix {
		s.modelScans++
		if s.modelScans > 1 {
			return nil, fmt.Errorf("gateway model bindings read recursively")
		}
	}
	return s.MemStore.SettingsPrefix(ctx, prefix)
}

func TestGatewayCatalogWithInheritedCLIBinding(t *testing.T) {
	store := &gatewayBindingReadStore{}
	c, _ := newGatewaySyncTest(t, store)
	l := gatewayTestLauncher("https://gateway.example.com")
	l.Agent, l.API = "codex", "responses" // This launcher's background model calls run through its CLI.
	l.GatewayCatalog = &gatewayModelCatalog{SyncedAt: time.Now(), Models: []proto.ProviderModel{{ID: "listed"}}}
	putGatewayTestLauncher(t, c, l)
	for purpose, binding := range map[string]assistantwire.ModelBinding{
		"inbox.triage":   {Provider: LauncherProvider(l.Name)},
		"agent.delegate": {Model: "delegate-model"},
	} {
		if err := c.PutSetting(t.Context(), ModelRecordKey(purpose), ModelRecord{Binding: binding}); err != nil {
			t.Fatal(err)
		}
	}
	v := gatewayView(t, c, http.MethodGet, gatewayTestPath)
	if store.modelScans != 1 || v.ModelSync == nil || !slices.Contains(v.ModelSync.Unlisted, "delegate-model") {
		t.Fatalf("gateway binding scans = %d, catalog sync = %+v", store.modelScans, v.ModelSync)
	}
}

func TestManagedGatewayModelSyncReconcilesCatalog(t *testing.T) {
	s, f := newGatewaySyncTest(t, nil)
	start, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/prefix/v1/models" || r.Header.Get("Authorization") != "Bearer example-test-key" || r.Header.Get("x-api-key") != "" {
			t.Errorf("unexpected discovery request path or authentication method: %q", r.URL.Path)
		}
		if calls.Add(1) == 1 {
			close(start)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		fmt.Fprint(w, `{"data":[{"id":"live-stable"},{"id":"vendor/new-model","context_window":32000}]}`)
	}))
	defer gw.Close()
	l := gatewayTestLauncher(gw.URL + "/prefix")
	key, err := s.SealKey("example-test-key")
	if err != nil {
		t.Fatal(err)
	}
	l.KeySealed = key
	f.agentModels = []proto.AgentModel{
		{ID: "default", Default: true, Resolved: l.Model}, {ID: "former-pick"}, {ID: "former-alias", Resolved: "former-pick"},
	}
	f.presets = []LauncherPreset{{ID: "demo/gateway", Kind: "launcher", BaseURL: l.BaseURL, Models: []extension.ProviderModel{{ID: "former-preset"}}}}
	putGatewayTestLauncher(t, s, l)
	binding := assistantwire.ModelBinding{Provider: "launcher." + l.Name, Model: l.Model}
	beforeFingerprint := s.ModelBindingFingerprint(t.Context(), binding)
	for purpose, id := range map[string]string{"kb": "former-kb", "inbox.triage": "former-triage"} {
		if err := s.PutSetting(t.Context(), ModelRecordKey(purpose), ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher." + l.Name, Model: id}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutSetting(t.Context(), ModelProfilesKey, ModelProfiles{Profiles: []ModelProfile{{ID: "demo", Tiers: map[string]ModelTier{
		"fast": {Launcher: l.Name, Model: "former-profile-tier"},
	}}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSetting(t.Context(), ModelProfileStateKey, ModelProfileState{Active: "demo"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		r := gatewayTestRequest(s, http.MethodGet, "/api/v1/launchers", "")
		if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"id":"former-pick"`) {
			t.Fatalf("expected immediate saved list: %d %s", r.Code, r.Body)
		}
	}
	select {
	case <-start:
	case <-time.After(3 * time.Second):
		t.Fatal("opening Providers did not start lazy discovery")
	}
	close(release)
	v := gatewayView(t, s, http.MethodGet, gatewayTestPath)
	wantMissing := []string{"former-default", "former-kb", "former-profile-tier", "former-small", "former-subagent", "former-tier", "former-triage"}
	if v.ModelSync == nil || v.ModelSync.State != "ready" || v.ModelSync.SyncedAt.IsZero() || !slices.Equal(v.ModelSync.Unlisted, wantMissing) {
		t.Fatalf("sync status = %+v, want unlisted %v", v.ModelSync, wantMissing)
	}
	// The catalog is the offered universe: reconciled rows carry fresh metadata in gateway order.
	if len(v.CatalogModels) != 10 || v.CatalogModels[0].Name != "My stable model" || v.CatalogModels[1].ID != "vendor/new-model" || v.CatalogModels[1].ContextWindow != 32000 || !v.CatalogModels[2].Manual {
		t.Fatalf("catalog universe = %+v", v.CatalogModels)
	}
	// Models stays the durable checked selection (saved order), enriched but never expanded to the whole catalog.
	wantSelected := []string{"former-pick", "former-default", "typed-model", "live-stable"}
	if got := modelIDs(v.Models); !slices.Equal(got, wantSelected) {
		t.Fatalf("selected models = %v, want %v", got, wantSelected)
	}
	if v.Models[3].Name != "My stable model" {
		t.Fatalf("selected row was not enriched from catalog: %+v", v.Models[3])
	}
	picker, err := s.AskLauncherModels(t.Context(), "server", l.Name, false)
	if err != nil {
		t.Fatal(err)
	}
	// Binding candidates follow the durable selection (the settings checkboxes), not the whole catalog.
	mpRaw, err := json.Marshal(s.ModelProviders(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	mpBody := string(mpRaw)
	if !strings.Contains(mpBody, "\"id\":\"former-pick\"") || strings.Contains(mpBody, "\"id\":\"vendor/new-model\"") {
		t.Fatalf("binding candidates should be the selected set: %s", mpBody)
	}
	// The usage picker offers the checked selection plus models pinned by active bindings/slots, but not
	// catalog-only models the user never checked.
	pickerRaw, err := json.Marshal(picker)
	if err != nil {
		t.Fatal(err)
	}
	pickerBody := string(pickerRaw)
	if !strings.Contains(pickerBody, "\"id\":\"former-pick\"") || !strings.Contains(pickerBody, "\"id\":\"former-kb\"") ||
		strings.Contains(pickerBody, "\"id\":\"vendor/new-model\"") || strings.Contains(pickerBody, "\"id\":\"former-preset\"") || strings.Contains(pickerBody, "\"id\":\"former-alias\"") {
		t.Fatalf("picker should offer selection + pinned models only: %s", pickerBody)
	}
	// The full catalog remains available to the settings browser.
	if !strings.Contains(func() string { b, _ := json.Marshal(v.CatalogModels); return string(b) }(), "\"id\":\"vendor/new-model\"") {
		t.Fatalf("catalog universe missing from CatalogModels: %+v", v.CatalogModels)
	}
	if calls.Load() != 1 {
		t.Fatalf("sent %d gateway requests during the TTL", calls.Load())
	}
	stored := s.StoredLaunchers(t.Context())[0]
	if stored.GatewayCatalog == nil || !stored.GatewayCatalog.SyncedAt.Equal(v.ModelSync.SyncedAt) || len(stored.Models) != len(l.Models) {
		t.Fatalf("saved configuration/catalog = %+v", stored)
	}
	if stored.ProcRevFor(key) != l.ProcRevFor(key) || s.ModelBindingFingerprint(t.Context(), binding) != beforeFingerprint {
		t.Fatal("refresh changed the running provider's revision or its model binding fingerprint")
	}
}

func TestManagedGatewayModelSyncKeepsLastGood(t *testing.T) {
	s, f := newGatewaySyncTest(t, nil)
	var mode atomic.Int32
	var calls atomic.Int32
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch mode.Load() {
		case 0:
			fmt.Fprint(w, `{"data":[{"id":"last-good-model"}]}`)
		case 1:
			fmt.Fprint(w, `{"data":[]}`)
		case 2:
			http.Error(w, "gateway unavailable", http.StatusBadGateway)
		case 3:
			if r.URL.RawQuery == "" {
				fmt.Fprint(w, `{"data":[{"id":"partial-model"}],"has_more":true,"last_id":"partial-model"}`)
			} else {
				http.Error(w, "second page failed", http.StatusBadGateway)
			}
		case 4:
			<-r.Context().Done()
		case 5:
			fmt.Fprint(w, `{"data":[{"id":"partial-model"}],"error":{"message":"incomplete"}}`)
		}
	}))
	defer gw.Close()
	putGatewayTestLauncher(t, s, gatewayTestLauncher(gw.URL))
	good := gatewayView(t, s, http.MethodPost, gatewayTestPath+"/refresh-models")
	if good.ModelSync == nil || good.ModelSync.State != "ready" || good.CatalogModels[0].ID != "last-good-model" {
		t.Fatalf("first refresh = %+v", good)
	}
	if got := modelIDs(good.Models); len(got) != 4 || got[0] != "former-pick" {
		t.Fatalf("refresh changed the saved selection: %v", got)
	}
	for _, name := range []string{"empty", "bad status", "later page failure", "timeout", "incomplete envelope"} {
		t.Run(name, func(t *testing.T) {
			mode.Add(1)
			view := gatewayView(t, s, http.MethodPost, gatewayTestPath+"/refresh-models")
			if view.ModelSync == nil || view.ModelSync.State != "failed" || !view.ModelSync.SyncedAt.Equal(good.ModelSync.SyncedAt) ||
				view.CatalogModels[0].ID != "last-good-model" || len(view.CatalogModels) != len(good.CatalogModels) {
				t.Fatalf("refresh replaced the last good catalog: %+v", view)
			}
			if !slices.Equal(modelIDs(view.Models), modelIDs(good.Models)) {
				t.Fatalf("failed refresh changed the saved selection: %v vs %v", modelIDs(view.Models), modelIDs(good.Models))
			}
			before := calls.Load()
			view = gatewayView(t, s, http.MethodGet, gatewayTestPath)
			if view.ModelSync.State != "failed" || calls.Load() != before {
				t.Fatalf("failed requests were not throttled: %+v", view.ModelSync)
			}
		})
	}
	// Age the persisted timestamp and reopen the same store through a new manager, without any in-memory cache.
	stored := s.StoredLaunchers(t.Context())[0]
	stored.GatewayCatalog.SyncedAt = time.Now().UTC().Add(-3 * time.Minute)
	putGatewayTestLauncher(t, s, stored)
	reopened, _ := newGatewaySyncTest(t, f.store)
	view := gatewayView(t, reopened, http.MethodGet, gatewayTestPath)
	if view.ModelSync == nil || view.ModelSync.State != "failed" || !view.ModelSync.SyncedAt.Equal(stored.GatewayCatalog.SyncedAt) || view.CatalogModels[0].ID != "last-good-model" {
		t.Fatalf("restart with an expired catalog and a failing gateway: %+v", view)
	}
}

func TestManagedGatewayModelSyncDoesNotOverwriteConcurrentSave(t *testing.T) {
	s, _ := newGatewaySyncTest(t, nil)
	started, release := make(chan struct{}), make(chan struct{})
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			fmt.Fprint(w, `{"data":[{"id":"discard-late-answer"}]}`)
		case <-r.Context().Done():
		}
	}))
	defer old.Close()
	putGatewayTestLauncher(t, s, gatewayTestLauncher(old.URL))
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- gatewayTestRequest(s, http.MethodPost, gatewayTestPath+"/refresh-models", "") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("refresh did not start")
	}
	newGateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"new-gateway-list"}]}`)
	}))
	defer newGateway.Close()
	saved := gatewayTestRequest(s, http.MethodPut, gatewayTestPath, fmt.Sprintf(`{"base_url":%q,"kind":"launcher","model":"new-default","models":[{"id":"typed-model"},{"id":"new-manual","manual":true}]}`, newGateway.URL))
	close(release)
	if saved.Code != http.StatusOK {
		t.Fatalf("save = %d %s", saved.Code, saved.Body)
	}
	select {
	case r := <-response:
		if v := decodeGatewayView(t, r); v.ModelSync == nil || v.ModelSync.State != "failed" {
			t.Fatalf("an outdated refresh succeeded: %+v", v.ModelSync)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not finish")
	}
	stored := s.StoredLaunchers(t.Context())[0]
	if stored.BaseURL != newGateway.URL || stored.GatewayCatalog != nil || len(stored.Models) != 2 || !stored.Models[0].Manual || !stored.Models[1].Manual {
		t.Fatalf("save was overwritten: %+v", stored)
	}
	if v := gatewayView(t, s, http.MethodPost, gatewayTestPath+"/refresh-models"); v.ModelSync.State != "ready" || v.CatalogModels[0].ID != "new-gateway-list" {
		t.Fatalf("new gateway did not get its own refresh: %+v", v)
	} else if got := modelIDs(v.Models); !slices.Equal(got, []string{"typed-model", "new-manual"}) {
		t.Fatalf("refresh changed the saved selection after concurrent save: %v", got)
	}
}

// AskLauncherModels backfills effort_rule and effort_options on legacy Cursor node responses while leaving other
// launchers' catalog fields untouched.
func TestAskLauncherModelsCursorEffortOptionsBackfill(t *testing.T) {
	s, h := newGatewaySyncTest(t, nil)
	h.agent = "cursor"
	h.agentModels = []proto.AgentModel{
		{ID: "auto", Name: "Auto", Default: true},
		{
			ID:            "gpt-5.3-codex",
			Name:          "Codex 5.3",
			Efforts:       []string{"low", "medium", "high"},
			DefaultEffort: "high",
			EffortModels: map[string]string{
				"low":    "gpt-5.3-codex-low",
				"medium": "gpt-5.3-codex",
				"high":   "gpt-5.3-codex-high",
			},
		},
	}
	got, err := s.AskLauncherModels(t.Context(), "devbox", "cursor", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.EffortRule != proto.EffortRuleListed {
		t.Fatalf("EffortRule = %q, want %q", got.EffortRule, proto.EffortRuleListed)
	}
	if len(got.Models) != 2 || len(got.Models[0].EffortOptions) != 0 {
		t.Fatalf("unexpected auto row: %+v", got.Models)
	}
	wantOpts := []proto.ModelEffortOption{
		{ID: "low", Model: "gpt-5.3-codex-low"},
		{ID: "medium", Model: "gpt-5.3-codex"},
		{ID: "high", Model: "gpt-5.3-codex-high"},
	}
	if !slices.Equal(got.Models[1].EffortOptions, wantOpts) {
		t.Fatalf("EffortOptions = %+v, want %+v", got.Models[1].EffortOptions, wantOpts)
	}

	// Non-Cursor launchers (e.g. codex) do not get synthetic Cursor fields.
	h.agent = "codex"
	h.agentModels = []proto.AgentModel{{ID: "gpt-5", Efforts: []string{"low", "high"}}}
	codexGot, err := s.AskLauncherModels(t.Context(), "devbox", "codex", true)
	if err != nil {
		t.Fatal(err)
	}
	if codexGot.EffortRule != "" || len(codexGot.Models[0].EffortOptions) != 0 {
		t.Fatalf("non-Cursor launcher unexpectedly mutated: %+v", codexGot)
	}
}
