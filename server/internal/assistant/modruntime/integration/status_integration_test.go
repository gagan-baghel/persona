package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/githubwire"
	"github.com/nwverse/persona/server/internal/modapi"
	_ "github.com/nwverse/persona/server/internal/modules/all" // link the built-in manifests and providers for the catalog
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The Manager re-executes this binary for its registered built-ins.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
			if program.Subcommand == os.Args[1] {
				if program.Run(context.Background(), "1.0.0") != nil {
					os.Exit(1)
				}
				return
			}
		}
	}
	os.Exit(m.Run())
}

type statusModule struct{}

func (statusModule) Info() modapi.Info {
	return modapi.Info{ID: "status-test", API: modapi.API, Origin: modapi.OriginBuiltin,
		Feature: "module.status-test", HotReload: true}
}
func (statusModule) Register(modapi.Host) error { return nil }

func TestManagerStatusFollowsPublishedModuleSwitch(t *testing.T) {
	const manager = "status-manager"
	statuses := make(chan assistantwire.ManagerStatus, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := bus.NewConn(r.Context(), ws)
		peer := rpc.New("hub", conn)
		peer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			if method == assistantwire.MethodHello {
				return assistantwire.ManagerStatusHello{LiveManagerStatus: true}, nil
			}
			return nil, nil
		}
		peer.OnEvent = func(event string, data json.RawMessage) {
			if event == assistantwire.EventManagerStatus {
				var status assistantwire.ManagerStatus
				if json.Unmarshal(data, &status) == nil {
					statuses <- status
				}
			}
		}
		_ = peer.Serve(r.Context(), conn)
	}))
	defer server.Close()

	b := assistant.NewBusHub(assistant.BusOptions{ID: manager, Hub: server.URL, Token: "test"})
	st := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{ID: manager, Hub: b, Store: func() assistant.Store { return st },
		Modules: []modapi.Module{statusModule{}}})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = b.Serve(ctx, s)
	}()
	defer func() { cancel(); <-done }()
	read := func(want bool) assistantwire.ManagerStatus {
		t.Helper()
		select {
		case got := <-statuses:
			if got.PendingRestart || len(got.Capabilities) == 0 ||
				!slices.Contains(got.ModuleFeatures, "modules") || slices.Contains(got.ModuleFeatures, "module.status-test") != want {
				t.Fatalf("manager.status = %+v, want enabled %t", got, want)
			}
			return got
		case <-ctx.Done():
			t.Fatal("timed out waiting for manager.status")
			return assistantwire.ManagerStatus{}
		}
	}
	before := read(true)
	req := httptest.NewRequest(http.MethodPut, assistantwire.ModulesPath, strings.NewReader(`{"module":"status-test","state":"disabled"}`))
	req.Header.Set(assistantwire.ManagerHeader, manager)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT modules = %d %s", w.Code, w.Body)
	}
	after := read(false)
	if !slices.Equal(before.Capabilities, after.Capabilities) {
		t.Fatalf("module flag changed unrelated capabilities: before %v, after %v", before.Capabilities, after.Capabilities)
	}
}

func TestCapabilityCatalogFollowsPublishedModuleSwitch(t *testing.T) {
	const manager = "status-manager"
	st := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{ID: manager, Store: func() assistant.Store { return st },
		Modules: []modapi.Module{statusModule{}}})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, manager)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body)
		}
		return w
	}
	check := func(on bool, want assistantwire.CapabilityState) {
		t.Helper()
		path := assistantwire.CapabilitiesCatalogPath + "/builtin_module/status-test"
		var detail assistantwire.CapabilityDetail
		if err := json.Unmarshal(request(http.MethodGet, path, "").Body.Bytes(), &detail); err != nil {
			t.Fatal(err)
		}
		lifecycle := detail.Item.ModuleLifecycle
		if lifecycle == nil || lifecycle.ModuleID != "status-test" || !lifecycle.Compiled || !lifecycle.HotReload ||
			lifecycle.Enabled != on || lifecycle.Loaded != on || lifecycle.RestartRequired ||
			detail.Item.Availability.State != want {
			t.Fatalf("catalog availability = %s, lifecycle = %+v, want %s and enabled/loaded %t",
				detail.Item.Availability.State, lifecycle, want, on)
		}
	}
	check(true, assistantwire.CapabilityStateAvailable)
	request(http.MethodPut, assistantwire.ModulesPath, `{"module":"status-test","state":"disabled"}`)
	check(false, assistantwire.CapabilityStateModuleOff)
	request(http.MethodPut, assistantwire.ModulesPath, `{"module":"status-test","state":"enabled"}`)
	check(true, assistantwire.CapabilityStateAvailable)
}

// An empty connector credential store lets the real program distinguish a
// signed-out account from a storage failure.
type catalogStore struct{ *platformtest.MemStore }

func (s catalogStore) ConnectorSecret(ctx context.Context, id string) (string, bool, error) {
	var sealed string
	ok, err := s.Setting(ctx, "secret/"+id, &sealed)
	return sealed, ok, err
}

func (s catalogStore) PutConnectorSecret(ctx context.Context, id, sealed string) error {
	return s.PutSetting(ctx, "secret/"+id, sealed)
}

func (s catalogStore) DeleteConnectorSecret(ctx context.Context, id string) error {
	var sealed string
	_, err := s.TakeSetting(ctx, "secret/"+id, &sealed)
	return err
}

func TestGitHubCapabilityLifecycleFollowsTheManagerSwitch(t *testing.T) {
	if _, ok := builtinext.LookupProgram(githubwire.ID); !ok {
		t.Skip("GitHub not linked in this build")
	}
	id := githubwire.ID
	checkHostedCapabilityLifecycle(t, id, "connector", assistant.ModuleSwitch{},
		assistant.ModuleSwitch{}, true, assistantwire.CapabilityStateNeedsSetup)
}

func checkHostedCapabilityLifecycle(t *testing.T, id, kind string, firstSaved, secondSaved assistant.ModuleSwitch, secondOn bool, onState assistantwire.CapabilityState) {
	t.Helper()
	start := func(manager string, saved assistant.ModuleSwitch) *assistant.Service {
		t.Helper()
		st := &platformtest.MemStore{}
		if err := st.PutSetting(t.Context(), "modules", saved); err != nil {
			t.Fatal(err)
		}
		off := assistant.ReadModuleSwitch(t.Context(), st, t.Logf)
		ext := extmgr.New(extmgr.Options{ManagerID: manager, Store: catalogStore{st}, Dir: t.TempDir(), Modules: moduleswitch.Off(off...)})
		svc := assistant.New(assistant.Options{ID: manager, Store: func() assistant.Store { return st }, ModulesOff: off})
		svc.SetExtensions(ext)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- ext.Run(ctx) }()
		t.Cleanup(func() {
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
		select {
		case <-ext.Started():
		case <-time.After(15 * time.Second):
			t.Fatal("extension host did not start")
		}
		return svc
	}
	const first, second = "first-manager", "second-manager"
	a := start(first, firstSaved)
	b := start(second, secondSaved)

	request := func(svc *assistant.Service, manager, method, path, body string, out any) {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, manager)
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, r)
		if err := json.Unmarshal(w.Body.Bytes(), out); w.Code != http.StatusOK || err != nil {
			t.Fatalf("%s %s on %s = %d %s (%v)", method, path, manager, w.Code, w.Body, err)
		}
	}
	assertLifecycle := func(svc *assistant.Service, manager string, on bool, state assistantwire.CapabilityState) {
		t.Helper()
		var mods assistantwire.ModuleSwitchView
		request(svc, manager, http.MethodGet, assistantwire.ModulesPath, "", &mods)
		var detail assistantwire.CapabilityDetail
		// Registration precedes the program's first status update.
		deadline := time.NewTimer(10 * time.Second)
		defer deadline.Stop()
		tick := time.NewTicker(20 * time.Millisecond)
		defer tick.Stop()
		for {
			detail = assistantwire.CapabilityDetail{}
			request(svc, manager, http.MethodGet, assistantwire.CapabilitiesCatalogPath+"/"+kind+"/"+id, "", &detail)
			if !on || detail.Item.Availability.State == state {
				break
			}
			select {
			case <-tick.C:
			case <-deadline.C:
				t.Fatalf("%s never reached %s: %+v", manager, state, detail.Item.Availability)
			}
		}
		got := detail.Item.ModuleLifecycle
		if got == nil || got.ModuleID.String() != id || !got.Compiled || got.Enabled != on || got.Loaded != on ||
			got.Loaded != slices.Contains(mods.Loaded, id) || !got.HotReload || got.HotReload != slices.Contains(mods.HotReload, id) ||
			got.RestartRequired || got.RestartRequired != mods.RestartRequired || detail.Item.Availability.State != state {
			t.Fatalf("%s module view = %+v, capability = %+v (%s), want loaded %t and state %s", manager, mods, got, detail.Item.Availability.State, on, state)
		}
		var catalog assistantwire.CapabilityCatalog
		request(svc, manager, http.MethodGet, assistantwire.CapabilitiesCatalogPath, "", &catalog)
		var matches []assistantwire.CapabilityCatalogItem
		for _, item := range catalog.Items {
			// A duplicate extension card has the same resource ID but no lifecycle.
			if item.Ref.ID.String() == id || item.ModuleLifecycle != nil && item.ModuleLifecycle.ModuleID == got.ModuleID {
				matches = append(matches, item)
			}
		}
		if len(matches) != 1 {
			t.Fatalf("catalog contains %d entries for %s on %s: %+v", len(matches), id, manager, matches)
		}
		item := matches[0]
		if string(item.Ref.Kind) != kind || item.Ref != detail.Item.Ref || item.ModuleLifecycle == nil ||
			*item.ModuleLifecycle != *got || item.Availability.State != state {
			t.Fatalf("catalog and detail disagree on %s: %+v, %+v", manager, item, detail.Item)
		}
	}
	assertLifecycle(a, first, true, onState)
	secondState := assistantwire.CapabilityStateModuleOff
	if secondOn {
		secondState = onState
	}
	assertLifecycle(b, second, secondOn, secondState)
	for _, on := range []bool{false, true} {
		state, expected := "disabled", assistantwire.CapabilityStateModuleOff
		if on {
			state, expected = "enabled", onState
		}
		var receipt assistantwire.ModuleSwitchView
		request(a, first, http.MethodPut, assistantwire.ModulesPath, `{"module":"`+id+`","state":"`+state+`"}`, &receipt)
		if receipt.RestartRequired || slices.Contains(receipt.Loaded, id) != on || !slices.Contains(receipt.HotReload, id) {
			t.Fatalf("%s receipt = %+v", state, receipt)
		}
		assertLifecycle(a, first, on, expected)
		assertLifecycle(b, second, secondOn, secondState)
	}
}
