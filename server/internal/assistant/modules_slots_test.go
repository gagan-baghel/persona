package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/larkhost"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type testSlotModule struct {
	info     modapi.Info
	register func(modapi.Host) error
}

func (m testSlotModule) Info() modapi.Info { return m.info }
func (m testSlotModule) Register(h modapi.Host) error {
	if m.register == nil {
		return nil
	}
	return m.register(h)
}

func moduleTestInfo(id string) modapi.Info {
	return modapi.Info{ID: id, API: modapi.API, Origin: modapi.OriginBuiltin}
}

func TestModuleFeaturesInManagerHello(t *testing.T) {
	m := testSlotModule{info: moduleTestInfo("feature-test")}
	m.info.Feature = "module.feature-test"
	s := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{m}})
	base := NewBusHub(BusOptions{ID: "feature-manager", Hub: "http://127.0.0.1:1", Token: "t"})
	base.svc = New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{}})
	b := NewBusHub(BusOptions{ID: "feature-manager", Hub: "http://127.0.0.1:1", Token: "t"})
	b.svc = s
	baseParams, _ := base.client.HelloParams().(map[string]any)
	params, _ := b.client.HelloParams().(map[string]any)
	features, _ := params["features"].([]string)
	if !slices.Contains(features, "modules") || !slices.Contains(features, "module.feature-test") {
		t.Fatalf("manager hello features = %v", features)
	}
	before, _ := baseParams["capabilities"].([]string)
	after, _ := params["capabilities"].([]string)
	if !slices.Equal(after, before) {
		t.Fatalf("module features changed manager capabilities: before %v, after %v", before, after)
	}
}

func TestHotModuleRouteKeepsTodoScopeAndLarkContext(t *testing.T) {
	const pattern = "GET /api/v1/todos/{id}/module-slot-test"
	const path = "/api/v1/todos/a%2Fb/module-slot-test"
	var s *Service
	m := testSlotModule{info: moduleTestInfo("route-test"), register: func(h modapi.Host) error {
		return h.AddHubRoute(pattern, func(w http.ResponseWriter, r *http.Request) {
			if larkhost.LayerFrom(r.Context()) != s.larkModule() {
				t.Error("module route lost the manager's Lark layer")
			}
			_, _ = w.Write([]byte(r.PathValue("id")))
		})
	}}
	m.info.HotReload, m.info.HubRoutes = true, []string{pattern}
	st := newFailTodoLoadStore()
	s = New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return st }, Logf: testLogf(t),
		Modules: []modapi.Module{m}, ModulesOff: []string{m.info.ID}})
	get := func(role string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set(RoleHeader, role)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := get(roleFull); w.Code != http.StatusNotFound || slices.Contains(s.Routes(), pattern) {
		t.Fatalf("disabled route = %d, %v", w.Code, s.Routes())
	}
	_, err := s.moduleChanges.Patch(t.Context(), st, assistantwire.ModuleSwitchUpdate{Module: m.info.ID,
		State: assistantwire.ModuleSwitchStateEnabled}, false)
	mustDo(t, err)
	if w := get(roleFull); w.Code != http.StatusOK || w.Body.String() != "a/b" || !slices.Contains(s.Routes(), pattern) {
		t.Fatalf("hot route = %d %q", w.Code, w.Body)
	}
	if w := get(roleExtension); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("extension bypassed the to-do scope check: %d %s", w.Code, w.Body)
	}
}

func TestModuleToolFollowsModulePresence(t *testing.T) {
	const name = "module_echo"
	m := testSlotModule{info: moduleTestInfo("tool-test"), register: func(h modapi.Host) error {
		return h.AddMCPTool(modapi.MCPTool{Name: name, Description: "Echo the input", InputSchema: modapi.ToolSchema(`{"type":"object"}`),
			Run: func(_ context.Context, call modapi.ToolCall) (modapi.ToolResult, error) {
				return modapi.ToolText("echo:" + string(call.Args)), nil
			}})
	}}
	m.info.MCPTools = []string{name}
	f := newFakeHub().withMachine()
	newService := func(off ...string) *Service {
		return New(Options{Hub: f, Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{m}, ModulesOff: off})
	}
	ctx := context.Background()
	s := newService()
	if !slices.ContainsFunc(s.Tools(ctx), func(tool proto.Tool) bool { return tool.Name == name }) {
		t.Fatal("loaded module tool is not listed")
	}
	got, err := s.runTool(ctx, "server", "main", name, json.RawMessage(`{"x":1}`))
	if err != nil || got != `echo:{"x":1}` {
		t.Fatalf("loaded module tool = %q, %v", got, err)
	}
	off := newService("tool-test")
	if slices.ContainsFunc(off.Tools(ctx), func(tool proto.Tool) bool { return tool.Name == name }) {
		t.Fatal("disabled module tool is still listed")
	}
	if _, err := off.runTool(ctx, "server", "main", name, json.RawMessage(`{}`)); err == nil {
		t.Fatal("disabled module tool still runs")
	}
}

func TestModuleToolConflictWithCoreDropsWholeModule(t *testing.T) {
	const unique = "module_conflict_echo"
	m := testSlotModule{info: moduleTestInfo("tool-conflict")}
	m.info.MCPTools = []string{unique, "notify_user"}
	m.register = func(h modapi.Host) error {
		run := func(context.Context, modapi.ToolCall) (modapi.ToolResult, error) {
			return modapi.ToolText("module shadow"), nil
		}
		schema := modapi.ToolSchema(`{"type":"object"}`)
		if err := h.AddMCPTool(modapi.MCPTool{Name: unique, Description: "Unique module tool", InputSchema: schema, Run: run}); err != nil {
			return err
		}
		return h.AddMCPTool(modapi.MCPTool{Name: "notify_user", Description: "Conflicting module tool", InputSchema: schema, Run: run})
	}
	f := newFakeHub().withMachine()
	s := New(Options{Hub: f, Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{m}})
	if s.moduleRuntime.Current().Kernel().Loaded("tool-conflict") || !strings.Contains(s.moduleRuntime.Current().Kernel().Skipped("tool-conflict"), "core") {
		t.Fatalf("core-conflicting module loaded %v, skipped %q", s.moduleRuntime.Current().Kernel().Loaded("tool-conflict"), s.moduleRuntime.Current().Kernel().Skipped("tool-conflict"))
	}
	if slices.ContainsFunc(s.Tools(context.Background()), func(tool proto.Tool) bool { return tool.Name == unique }) {
		t.Fatal("a failed module's unique tool remains listed")
	}
	_, err := s.runTool(context.Background(), "server", "main", "notify_user", json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "title and body") {
		t.Fatalf("core notify_user was replaced: %v", err)
	}
}

func TestModuleRouteFallbackConflictDropsModuleWithoutPanic(t *testing.T) {
	const id = "route-fallback-conflict"
	const pattern = "/api/v1/recordings/{id}/photos"
	m := testSlotModule{info: moduleTestInfo(id)}
	m.info.HubRoutes = []string{pattern}
	m.register = func(h modapi.Host) error {
		return h.AddHubRoute(pattern, func(http.ResponseWriter, *http.Request) {})
	}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("fallback route conflict panicked Service construction: %v", r)
		}
	}()
	s := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{m}})
	if s.moduleRuntime.Current().Kernel().Loaded(id) || !strings.Contains(s.moduleRuntime.Current().Kernel().Skipped(id), "conflicts with a core or loaded module route") {
		t.Fatalf("fallback-conflicting module loaded %v, skipped %q", s.moduleRuntime.Current().Kernel().Loaded(id), s.moduleRuntime.Current().Kernel().Skipped(id))
	}
}

func TestModuleSwitchSettingIsListedAndReadable(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	m := testSlotModule{info: moduleTestInfo("switch-test")}
	f := newFakeHub().withMachine()
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Modules: []modapi.Module{m}}))
	r := s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: json.RawMessage(`{"action":"list","category":"modules"}`)})
	if r.IsError || !strings.Contains(r.Content[0].Text, "- modules [modules] (") {
		t.Fatalf("modules switch is not listed: %q", r.Content[0].Text)
	}
	if err := st.PutSetting(ctx, modulesKey, ModuleSwitch{Disabled: []string{"switch-test"}}); err != nil {
		t.Fatal(err)
	}
	r = s.Tool(ctx, ToolCall{Name: "persona_settings", Arguments: json.RawMessage(`{"action":"get","key":"modules"}`)})
	var got ModuleSwitch
	if r.IsError || json.Unmarshal([]byte(r.Content[0].Text), &got) != nil || !slices.Equal(got.Disabled, []string{"switch-test"}) {
		t.Fatalf("stored modules switch = %q (error: %v, disabled: %v)", r.Content[0].Text, r.IsError, got.Disabled)
	}
}

func approveModuleSwitch(t *testing.T, service *Service, value string) (string, string) {
	t.Helper()
	ctx := t.Context()
	done := make(chan string, 1)
	go func() {
		result := service.Tool(ctx, ToolCall{Name: "persona_settings", MachineID: "server", SessionID: "main",
			Arguments: json.RawMessage(`{"action":"set","key":"modules","value":` + value + `}`)})
		done <- result.Content[0].Text
	}()
	card, ok := awaitCard(service)
	if !ok {
		t.Fatalf("%s: no approval card; tool returned %q", value, resultOf(t, done, 5*time.Second))
	}
	yes := true
	_, err := service.Action(ctx, Action{Op: "answer", InteractionID: card.ID, Answer: json.RawMessage(mustMarshal(proto.Resolution{Allow: &yes}))})
	mustDo(t, err)
	return card.Summary, resultOf(t, done, 5*time.Second)
}

func TestModuleSwitchSettingChangeAfterApproval(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	m := testSlotModule{info: moduleTestInfo("switch-test")}
	newService := func(off ...string) *Service {
		f := newFakeHub().withMachine()
		f.hello.Locale = "en"
		return withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Modules: []modapi.Module{m}, ModulesOff: off}))
	}
	s := newService()
	set := func(s *Service, value string, restartRequired bool) {
		t.Helper()
		summary, out := approveModuleSwitch(t, s, value)
		if !strings.Contains(summary, "next manager start") {
			t.Errorf("%s: approval card does not state when the change applies: %q", value, summary)
		}
		if strings.Contains(out, "next manager start") != restartRequired {
			t.Errorf("%s: applied result does not state when the change applies: %q", value, out)
		}
	}

	set(s, `{"disabled":["switch-test"]}`, true)
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, withOptIn("switch-test")) {
		t.Fatalf("approved disabled list = %v", got)
	}
	if !s.moduleRuntime.Current().Kernel().Loaded("switch-test") {
		t.Fatal("the running manager hot-unloaded the module")
	}
	off := newService(ReadModuleSwitch(ctx, st, t.Logf)...)
	if off.moduleRuntime.Current().Kernel().Loaded("switch-test") {
		t.Fatal("the next manager start did not apply the disabled list")
	}

	// A module that is off is still a valid id when the next change restores it.
	set(off, `null`, true)
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, withOptIn()) {
		t.Fatalf("null did not restore the default: %v", got)
	}
	set(s, `{"disabled":["switch-test"]}`, true)
	set(s, `{"disabled":[]}`, false)
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, withOptIn()) {
		t.Fatalf("an empty list did not restore the default: %v", got)
	}
}

func TestModuleBackgroundJobFollowsModulePresence(t *testing.T) {
	started := make(chan struct{}, 2)
	m := testSlotModule{info: moduleTestInfo("job-test"), register: func(h modapi.Host) error {
		return h.AddBackgroundJob("module-job", func(ctx context.Context) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		})
	}}
	m.info.BackgroundJobs = []string{"module-job"}
	f := newFakeHub().withMachine()
	newService := func(off ...string) *Service {
		return New(Options{Hub: f, Store: func() Store { return &memStore{} }, Logf: testLogf(t), Modules: []modapi.Module{m}, ModulesOff: off})
	}
	ctx, cancel := context.WithCancel(context.Background())
	go newService().Run(ctx)
	select {
	case <-started:
	case <-time.After(200 * time.Millisecond):
		cancel()
		t.Fatal("loaded module job did not start")
	}
	cancel()
	offCtx, offCancel := context.WithCancel(context.Background())
	go newService("job-test").Run(offCtx)
	select {
	case <-started:
		offCancel()
		t.Fatal("disabled module job started")
	case <-time.After(75 * time.Millisecond):
	}
	offCancel()
}

// persona_settings accepts a client-only id in the modules switch: the change reaches the approval card and, approved,
// the stored row; the next start then leaves the flag out.
func TestModuleSwitchSettingAcceptsClientOnlyIDs(t *testing.T) {
	ids := modapi.ClientModules()
	if len(ids) == 0 {
		t.Skip("no client-only module is listed")
	}
	ctx := context.Background()
	st := &memStore{}
	f := newFakeHub().withMachine()
	s := withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Modules: []modapi.Module{}}))
	approveModuleSwitch(t, s, `{"disabled":["`+ids[0]+`"]}`)
	off := ReadModuleSwitch(ctx, st, t.Logf)
	if !slices.Equal(off, withOptIn(ids[0])) {
		t.Fatalf("approved disabled list = %v", off)
	}
	next := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return st }, Logf: testLogf(t), Modules: []modapi.Module{}, ModulesOff: off})
	if got := next.moduleFeatures(); slices.Contains(got, "module."+ids[0]) {
		t.Errorf("after the next start %s is still announced: %v", ids[0], got)
	}
}

// A module whose manifest declares "default": "off" is off until the modules setting's enabled list names it, even
// when it is not listed in modapi.OptInModules, and can be switched on and back off through persona_settings.
func TestManifestDefaultOffModuleFollowsSwitch(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	const optInModID = "opt-in-slot-test"
	const routePattern = "GET /api/v1/opt-in-slot-test"
	optInMod := testSlotModule{info: moduleTestInfo(optInModID), register: func(h modapi.Host) error {
		return h.AddHubRoute(routePattern, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("opt-in route"))
		})
	}}
	optInMod.info.Default = modapi.DefaultOff
	optInMod.info.Feature = "module." + optInModID
	optInMod.info.HubRoutes = []string{routePattern}
	defaultOnMod := testSlotModule{info: moduleTestInfo("default-on-slot-test")}
	mods := []modapi.Module{optInMod, defaultOnMod}

	newService := func(off ...string) *Service {
		f := newFakeHub().withMachine()
		f.hello.Locale = "en"
		return withSettings(t, f, New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t), Modules: mods, ModulesOff: off}))
	}

	// Unset switch: default-off module is switched off; default-on module loads.
	off := readModuleSwitchFor(ctx, st, mods, t.Logf)
	if !slices.Contains(off, optInModID) {
		t.Fatalf("empty switch did not switch off manifest default-off module: %v", off)
	}
	s := newService(off...)
	if s.moduleRuntime.Current().Kernel().Loaded(optInModID) || s.moduleRuntime.Current().Kernel().Skipped(optInModID) != "switched off" {
		t.Fatalf("default-off module state: loaded=%v skipped=%q", s.moduleRuntime.Current().Kernel().Loaded(optInModID), s.moduleRuntime.Current().Kernel().Skipped(optInModID))
	}
	if !s.moduleRuntime.Current().Kernel().Loaded("default-on-slot-test") {
		t.Fatal("default-on module did not load")
	}
	if slices.Contains(s.moduleFeatures(), "module."+optInModID) {
		t.Fatalf("off opt-in module announced its flag: %v", s.moduleFeatures())
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/opt-in-slot-test", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("off opt-in module route = %d, want 404", w.Code)
	}

	// Validation: default-on module cannot enter enabled; opt-in module cannot be both disabled and enabled.
	for raw, want := range map[string]string{
		`{"disabled":[],"enabled":["default-on-slot-test"]}`:                "is not opt-in",
		`{"disabled":["opt-in-slot-test"],"enabled":["opt-in-slot-test"]}`:  "both disabled and enabled",
		`{"disabled":[],"enabled":["opt-in-slot-test","opt-in-slot-test"]}`: "enabled twice",
	} {
		if _, err := s.setModuleSwitch(ctx, json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", raw, err, want)
		}
	}

	// Explicitly enable the manifest default-off module; it takes effect at the next start.
	approveModuleSwitch(t, s, `{"disabled":[],"enabled":["`+optInModID+`"]}`)
	if s.moduleRuntime.Current().Kernel().Loaded(optInModID) {
		t.Fatal("running manager hot-loaded the opt-in module")
	}
	off = readModuleSwitchFor(ctx, st, mods, t.Logf)
	if slices.Contains(off, optInModID) {
		t.Fatalf("enabled opt-in module is still in off list: %v", off)
	}
	on := newService(off...)
	if !on.moduleRuntime.Current().Kernel().Loaded(optInModID) {
		t.Fatalf("enabled opt-in module did not load at next start: %q", on.moduleRuntime.Current().Kernel().Skipped(optInModID))
	}
	if !slices.Contains(on.moduleFeatures(), "module."+optInModID) {
		t.Fatalf("enabled opt-in module feature missing: %v", on.moduleFeatures())
	}
	w = httptest.NewRecorder()
	on.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/opt-in-slot-test", nil))
	if w.Code != http.StatusOK || w.Body.String() != "opt-in route" {
		t.Fatalf("enabled opt-in module route = %d %q, want 200 %q", w.Code, w.Body.String(), "opt-in route")
	}

	// Restoring default turns it back off at the next start.
	approveModuleSwitch(t, on, `null`)
	off = readModuleSwitchFor(ctx, st, mods, t.Logf)
	if !slices.Contains(off, optInModID) {
		t.Fatalf("after null reset, opt-in module was not off: %v", off)
	}
	backOff := newService(off...)
	if backOff.moduleRuntime.Current().Kernel().Loaded(optInModID) {
		t.Fatal("opt-in module stayed loaded after null reset")
	}
}
