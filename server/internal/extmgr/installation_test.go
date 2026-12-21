package extmgr

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/integrationcatalog"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func testHTTPInstallation(test *testing.T, handler http.HandlerFunc) (Installation, *hubExtension) {
	test.Helper()
	manager := newTestManager(test)
	manager.opts.BuiltinModuleAliases = []string{standardID}
	programs := newExtensionsWith(manager.cfg.dir, nil, manager.logf, manager)
	manager.extensions = programs
	if err := manager.addStandardBuiltin(programs.reg, standardFixture()); err != nil {
		test.Fatal(err)
	}
	row := &programs.reg.GetExact(standardID).Record
	row.InstalledAt, row.UpdatedAt = time.Now(), time.Now()
	slot, err := manager.BuiltinInstallation(test.Context(), standardID)
	if err != nil {
		test.Fatal(err)
	}
	runtime := testInstallationRuntime(test, slot, handler)
	programs.reg.OnChange = func(change extension.Change) { programs.applyRuntime(test.Context(), change.ID, nil) }
	return slot, runtime
}

func testInstallationRuntime(test *testing.T, slot Installation, handler http.HandlerFunc) *hubExtension {
	test.Helper()
	row := slot.provider.Record
	socket := filepath.Join(slot.host.cfg.dir, "fixture.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		test.Fatal(err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(listener) }()
	test.Cleanup(func() { _ = server.Close() })
	runtime := &hubExtension{id: row.ID, socket: socket, recallNotBefore: row.InstalledAt, recordUpdatedAt: row.UpdatedAt, settingsEpoch: &slot.epoch}
	runtime.setProxy(row.ID)
	runtime.proc = host.Start(test.Context(), host.Spec{ID: row.ID, HTTP: true, Socket: socket, Attached: true, Startup: true})
	test.Cleanup(runtime.stop)
	slot.host.extensions.byID[row.ID] = runtime
	return runtime
}

func TestInstallationDispatchAllowsConcurrentReadAndRevocation(test *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	slot, runtime := testHTTPInstallation(test, func(out http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/slow" {
			close(entered)
			<-release
		}
		out.WriteHeader(http.StatusOK)
	})
	ctx, cancel := context.WithTimeout(withPrincipal(test.Context(), principal{Role: roleFull}), 10*time.Second)
	defer cancel()
	dispatch := func(path string) error {
		out := httptest.NewRecorder()
		if err := slot.Dispatch(out, httptest.NewRequestWithContext(ctx, "GET", path, nil), path); err != nil {
			return err
		}
		if out.Code != http.StatusOK {
			return fmt.Errorf("%s: %d", path, out.Code)
		}
		return nil
	}
	slow := make(chan error, 1)
	go func() { slow <- dispatch("/slow") }()
	select {
	case <-entered:
	case err := <-slow:
		test.Fatalf("proxy did not start: %v", err)
	case <-ctx.Done():
		test.Fatal(ctx.Err())
	}
	for _, operation := range []func() error{func() error { return dispatch("/fast") }, func() error { return slot.SetEnabled(ctx, false, "test") }} {
		done := make(chan error, 1)
		go func() { done <- operation() }()
		select {
		case err := <-done:
			if err != nil {
				test.Fatal(err)
			}
		case <-ctx.Done():
			test.Fatal("a slow response blocked dispatch or retirement")
		}
	}
	if runtime.proc.Idle() || slot.host.extensions.runtimeAt(standardID) == runtime || !errors.Is(dispatch("/stale"), storage.ErrStale) {
		test.Fatal("retired generation still admits HTTP")
	}
	finish()
	if err := <-slow; err != nil {
		test.Fatal(err)
	}
	if !runtime.proc.Idle() {
		test.Fatal("retired request did not release its HTTP reference")
	}
}

func TestInstallationAliasTracksReadiness(test *testing.T) {
	checking, release := make(chan struct{}), make(chan struct{})
	finish := sync.OnceFunc(func() { close(release) })
	defer finish()
	started := sync.OnceFunc(func() { close(checking) })
	slot, runtime := testHTTPInstallation(test, func(out http.ResponseWriter, req *http.Request) {
		started()
		<-release
		out.WriteHeader(http.StatusOK)
	})
	ctx, cancel := context.WithTimeout(test.Context(), 10*time.Second)
	defer cancel()
	select {
	case <-checking:
	case <-ctx.Done():
		test.Fatal(ctx.Err())
	}
	check := func(enabled, loaded bool) {
		test.Helper()
		view := assistantwire.ModuleSwitchView{Disabled: []string{standardID}, Loaded: []string{standardID}}
		if err := slot.host.ProjectModuleAliases(ctx, &view); err != nil || !slices.Contains(view.HotReload, standardID) ||
			slices.Contains(view.Disabled, standardID) == enabled || slices.Contains(view.Loaded, standardID) != loaded {
			test.Fatalf("module switch: %+v, %v", view, err)
		}
		rows, err := slot.host.CapabilityExtensions(ctx)
		if err != nil || len(rows) != 1 || !rows[0].Provider.Official || !rows[0].Provider.HotAlias || rows[0].Provider.Loaded != loaded ||
			(rows[0].Availability.State == assistantwire.IntegrationStateDisabled) == enabled ||
			(rows[0].Availability.State == assistantwire.IntegrationStateAvailable) != loaded {
			test.Fatalf("enabled=%t loaded=%t: %+v, %v", enabled, loaded, rows, err)
		}
		input := integrationcatalog.NewInput(integrationcatalog.Read(rows, err), integrationcatalog.Source[channel.View]{},
			integrationcatalog.Source[assistantwire.IntegrationConnectorRead]{}, integrationcatalog.Source[assistantwire.IntegrationSubscriptionRead]{}, nil)
		item := integrationcatalog.NewCapabilities("assistant", input, nil, nil, i18n.En).Catalog().Items[0]
		state := item.ModuleLifecycle
		if state == nil || !state.HotReload || state.Enabled != enabled || state.Loaded != loaded || item.Effective.Usable != loaded ||
			(item.Effective.State == assistantwire.CapabilityEffectiveStatusDisabled) == enabled {
			test.Fatalf("catalog: %+v, %+v", state, item.Effective)
		}
	}
	check(true, false)
	finish()
	if err := runtime.proc.Wait(ctx); err != nil {
		test.Fatal(err)
	}
	check(true, true)
	if err := slot.SetEnabled(ctx, false, "test"); err != nil {
		test.Fatal(err)
	}
	check(false, false)
}

func TestModuleAliasDuringSettingsWrite(t *testing.T) {
	ctx := t.Context()
	h := newTestManager(t)
	h.opts.BuiltinModuleAliases = []string{standardID}
	h.extensions = newExtensionsWith(h.cfg.dir, nil, h.logf, h)
	store := &auditHookStore{extensionStore: newExtensionStore()}
	reg := extension.NewRegistry(h.extensions.root, store, nil, 0)
	h.extensions.reg = reg
	if err := h.addStandardBuiltin(reg, standardFixture()); err != nil {
		t.Fatal(err)
	}
	reg.GetExact(standardID).Record.InstalledAt = time.Now()
	slot, err := h.BuiltinInstallation(ctx, standardID)
	if err != nil {
		t.Fatal(err)
	}
	// The registry audits a switch after publishing the row but before closing the write epoch.
	checked := false
	store.onAudit = func(_, _ string) {
		checked = true
		if _, err := h.BuiltinInstallation(ctx, standardID); !errors.Is(err, ErrNoProvider) {
			t.Fatalf("installation during switch: %v", err)
		}
		view := assistantwire.ModuleSwitchView{}
		if err := h.ProjectModuleAliases(ctx, &view); err != nil || view.Unavailable[standardID] != assistantwire.CapabilityReasonCodeReadFailed {
			t.Fatalf("switch during write: %+v, %v", view, err)
		}
		if p := capabilityExtensionAt(t, h, standardID).Provider; p.HotAlias || p.Official || p.Loaded {
			t.Fatalf("catalog during switch: %+v", p)
		}
	}
	if err := slot.SetEnabled(ctx, false, "test"); err != nil || !checked {
		t.Fatalf("switch did not reach the audit hook: %v", err)
	}
	if p := capabilityExtensionAt(t, h, standardID).Provider; !p.HotAlias || !p.Official || p.Loaded {
		t.Fatalf("disabled alias after switch: %+v", p)
	}
}

func TestModuleAliasIsolatesBrokenBootstrap(test *testing.T) {
	manager := newTestManager(test)
	manager.opts.BuiltinModuleAliases = []string{standardID}
	manager.extensions = newExtensionsWith(manager.cfg.dir, nil, manager.logf, manager)
	registry := manager.extensions.reg
	if err := manager.addStandardBuiltin(registry, standardFixture()); err != nil {
		test.Fatal(err)
	}
	provider := registry.GetExact(standardID)
	check := func(reason assistantwire.CapabilityReasonCode) {
		test.Helper()
		view := assistantwire.ModuleSwitchView{
			Enabled: []string{standardID}, Disabled: []string{"other", standardID}, OptIn: []string{standardID},
			HotReload: []string{standardID}, Loaded: []string{standardID},
		}
		if err := manager.ProjectModuleAliases(test.Context(), &view); err != nil ||
			view.Unavailable[standardID] != reason || len(view.Loaded)+len(view.Enabled)+len(view.OptIn)+len(view.HotReload) != 0 ||
			!slices.Equal(view.Disabled, []string{"other"}) {
			test.Fatalf("invalid installation projected a switch: %+v, %v", view, err)
		}
	}
	check(assistantwire.CapabilityReasonCodeOwnerUnverified)
	provider.Problem = "bootstrap failed"
	check(assistantwire.CapabilityReasonCodeModuleLoadFailed)
	rows, err := manager.CapabilityExtensions(test.Context())
	if err != nil || len(rows) != 1 || rows[0].Provider.Loaded || rows[0].Availability.State == assistantwire.IntegrationStateAvailable {
		test.Fatalf("failed bootstrap was available: %+v, %v", rows, err)
	}
}

func TestInstallationDispatchDoesNotLockDuringStartup(test *testing.T) {
	blocked := make(chan struct{})
	defer close(blocked)
	slot, runtime := testHTTPInstallation(test, func(out http.ResponseWriter, req *http.Request) {
		select {
		case <-blocked:
		case <-req.Context().Done():
		}
	})
	ctx, cancel := context.WithTimeout(withPrincipal(test.Context(), principal{Role: roleFull}), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- slot.Dispatch(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, "GET", "/", nil), "/")
	}()
	for runtime.proc.Idle() {
		select {
		case err := <-done:
			test.Fatalf("dispatch returned before admission: %v", err)
		case <-ctx.Done():
			test.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	if err := slot.SetEnabled(ctx, false, "test"); err != nil {
		test.Fatal(err)
	}
	if err := <-done; err == nil || ctx.Err() != nil || !runtime.proc.Idle() {
		test.Fatalf("startup wait not interrupted by revocation: %v, %v", err, ctx.Err())
	}
}

func TestInstallationWaitsForHTTPListener(test *testing.T) {
	socket := filepath.Join(shortTempDir(test), "http.sock")
	synctest.Test(test, func(test *testing.T) {
		runtime := &hubExtension{socket: socket}
		runtime.setProxy("example")
		ctx := withPrincipal(test.Context(), principal{Role: roleFull})
		request, err := (&Manager{}).installationRequest(httptest.NewRequestWithContext(ctx, "POST", "/", nil), "/action")
		if err != nil {
			test.Fatal(err)
		}
		connected := make(chan error, 1)
		go func() {
			conn, err := runtime.proxyTransport.DialContext(request.Context(), "", "")
			if err == nil {
				conn.Close()
			}
			connected <- err
		}()
		synctest.Wait()
		listener, err := net.Listen("unix", socket)
		if err != nil {
			test.Fatal(err)
		}
		defer listener.Close()
		if err := <-connected; err != nil {
			test.Fatal(err)
		}
	})
}

func TestInstallationCallerBoundary(test *testing.T) {
	manager := &Manager{}
	request := httptest.NewRequest("GET", "/untrusted?token=ignored", nil)
	request.Header.Set("Authorization", "ignored")
	request.Header.Set("Cookie", "ignored")
	request.Header.Set("X-Persona-Owner", "1")
	request.Header.Set("Connection", extwire.HeaderRole)
	request.Header.Set(assistantwire.RoleHeader, roleFull)
	request.Header.Set(assistantwire.ExtensionHeader, "caller")
	request.Header.Set(assistantwire.DeviceIDHeader, "device")
	request.Header.Set("Accept-Language", "ja")
	request.Trailer = http.Header{"X-Persona-Role": {roleFull}}
	check := func(request *http.Request, role, id, language string) {
		test.Helper()
		forward, err := manager.installationRequest(request, "/fixed")
		if err != nil {
			test.Fatal(err)
		}
		manager.setCallerHeaders(forward)
		if forward.URL.String() != "/fixed" || forward.RequestURI != "/fixed" || forward.Trailer != nil || len(forward.Header) != 5 ||
			forward.Header.Get(extwire.HeaderRole) != role || forward.Header.Get(extwire.HeaderDevice) != id ||
			forward.Header.Get(extwire.HeaderLang) != language || forward.Header.Get("Accept-Language") != language || forward.Header.Get("Content-Type") != "application/json" {
			test.Fatalf("unexpected forwarded request: %s %v", forward.URL, forward.Header)
		}
	}
	check(request, roleExtension, "device", "ja")
	check(request.WithContext(withPrincipal(request.Context(), principal{ID: "watch", Role: roleAnswer, Lang: i18n.En})), roleAnswer, "watch", "en")
	request.Header.Add(assistantwire.RoleHeader, roleAnswer)
	if _, err := manager.installationRequest(request, "/fixed"); err == nil {
		test.Fatal("ambiguous role allowed")
	}
}

func TestInstallationDispatchIdentity(t *testing.T) {
	slot, _ := testHTTPInstallation(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity" {
			fmt.Fprintf(w, "%q", r.Header.Get(extwire.HeaderRole))
		}
	})
	for _, tc := range []struct {
		method string
		header http.Header
		want   string
	}{
		{"GET", nil, ""},
		{"POST", nil, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {""}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full", "guest"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full", "full"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full, guest"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"guest"}}, ""},
		{"POST", http.Header{assistantwire.RoleHeader: {"answer"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {""}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"guest"}, assistantwire.ExtensionHeader: {"caller"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"caller", "other"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"caller"}}, roleExtension},
		{"POST", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.ExtensionHeader: {"caller"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone", "extension:caller"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"phone, extension:caller"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"full"}, assistantwire.DeviceIDHeader: {"extension:caller"}}, ""},
		{"GET", http.Header{assistantwire.RoleHeader: {"answer"}}, roleAnswer},
		{"POST", http.Header{assistantwire.RoleHeader: {"full"}}, roleFull},
	} {
		req := httptest.NewRequestWithContext(t.Context(), tc.method, "/identity", nil)
		req.Header = tc.header
		reply := httptest.NewRecorder()
		err := slot.Dispatch(reply, req, "/identity")
		if tc.want == "" {
			if !errors.Is(err, extension.ErrIdentity) || reply.Body.Len() != 0 {
				t.Errorf("%s with %v: want identity refusal, got %q, %v", tc.method, tc.header, reply.Body, err)
			}
		} else if err != nil || reply.Code != 200 || reply.Body.String() != fmt.Sprintf("%q", tc.want) {
			t.Errorf("%s with %v: got %d %q, %v", tc.method, tc.header, reply.Code, reply.Body, err)
		}
	}
	var role string
	if _, err := slot.CallJSON(t.Context(), "POST", "/identity", nil, "", &role); err != nil || role != roleFull {
		t.Fatalf("internal call: %q, %v", role, err)
	}
	watch := withPrincipal(t.Context(), principal{Role: roleAnswer})
	if _, err := slot.CallJSON(watch, "GET", "/identity", nil, "", &role); err != nil || role != roleAnswer {
		t.Fatalf("watch read: %q, %v", role, err)
	}
	if _, err := slot.CallJSON(watch, "POST", "/identity", nil, "", &role); !errors.Is(err, extension.ErrIdentity) {
		t.Fatalf("watch write: %v", err)
	}
}
