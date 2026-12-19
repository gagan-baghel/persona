package assistant

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func switchTestModule(t *testing.T, s *Service, id string, on bool) {
	t.Helper()
	state := assistantwire.ModuleSwitchStateDisabled
	if on {
		state = assistantwire.ModuleSwitchStateEnabled
	}
	body := fmt.Sprintf(`{"module":%q,"state":%q}`, id, state)
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPut, assistantwire.ModulesPath, strings.NewReader(body))
	r.Header.Set(assistantwire.ManagerHeader, s.managerIdentity())
	r.Header.Set(RoleHeader, roleFull)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusOK || slices.Contains(s.moduleFeatures(), "module."+id) != on {
		t.Fatalf("switch %s to %s: %d %s, features %v", id, state, w.Code, w.Body, s.moduleFeatures())
	}
}

func TestSecondOpinionBuildSurface(test *testing.T) {
	service := newTestService(test, newFakeHub())
	if service.moduleKernel(test.Context()).Loaded("second-opinion") {
		test.Fatal("legacy module still loaded")
	}
	count := 0
	for _, route := range service.Routes() {
		if strings.Contains(route, assistantwire.SecondOpinionPath+"/") {
			count++
		}
	}
	if count != 4 {
		test.Fatalf("reserved review routes=%d, want 4", count)
	}
}

func TestModuleSwitchHTTP(t *testing.T) {
	const defaultOn = "default-on-test"
	const manager = "labs-test"
	mods := []modapi.Module{
		testSlotModule{info: moduleTestInfo(defaultOn)},
		testSlotModule{info: modapi.Info{ID: taskWorkspaceID, API: modapi.API, Origin: modapi.OriginBuiltin, Default: modapi.DefaultOff}},
	}
	st := &memStore{}
	newService := func() *Service {
		return New(Options{ID: manager, Hub: newFakeHub(), Store: func() Store { return st }, Logf: testLogf(t),
			Modules: mods, ModulesOff: readModuleSwitchFor(t.Context(), st, mods, t.Logf)})
	}
	s := newService()
	request := func(method, path, selector, role, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, selector)
		r.Header.Set(RoleHeader, role)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	view := func(method, body string) assistantwire.ModuleSwitchView {
		t.Helper()
		w := request(method, assistantwire.ModulesPath, manager, roleFull, body)
		var v assistantwire.ModuleSwitchView
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &v) != nil {
			t.Fatalf("%s modules = %d %s", method, w.Code, w.Body)
		}
		return v
	}
	if v := view(http.MethodGet, ""); v.Enabled == nil || v.Disabled == nil || v.RestartRequired ||
		!slices.Contains(v.OptIn, taskWorkspaceID) || !slices.Equal(v.Loaded, []string{defaultOn}) {
		t.Fatalf("clean view = %+v", v)
	}
	const enable = `{"module":"task-workspace","state":"enabled"}`
	for _, tc := range []struct {
		method, path, selector, role, body string
		status                             int
	}{
		{http.MethodGet, assistantwire.ModulesPath, manager, roleExtension, "", http.StatusForbidden},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleExtension, enable, http.StatusForbidden},
		{http.MethodPut, assistantwire.ModulesPath, "", roleFull, enable, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, "elsewhere", roleFull, enable, http.StatusForbidden},
		{http.MethodPut, assistantwire.ModulesPath + "?manager=elsewhere", manager, roleFull, enable, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleFull, `{"module":"task-workspace"}`, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleFull, `{"module":"task-workspace","state":"unknown"}`, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleFull, `{"module":"task-workspace","state":true}`, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleFull, `{"module":"task-workspace","enabled":true}`, http.StatusBadRequest},
		{http.MethodPut, assistantwire.ModulesPath, manager, roleFull, `{"module":"unknown","state":"enabled"}`, http.StatusBadRequest},
	} {
		if w := request(tc.method, tc.path, tc.selector, tc.role, tc.body); w.Code != tc.status {
			t.Errorf("%s %s (%q, %q, %q) = %d %s, want %d",
				tc.method, tc.path, tc.selector, tc.role, tc.body, w.Code, w.Body, tc.status)
		}
	}
	if saved, err := s.moduleChanges.JSON(t.Context(), st); err != nil || saved != `{"disabled":[]}` {
		t.Fatalf("refused requests changed the settings tool's view: %s, %v", saved, err)
	}
	change, err := s.setModuleSwitch(t.Context(), json.RawMessage(`{"disabled":["default-on-test"]}`))
	mustDo(t, err)
	if v := view(http.MethodPut, enable); !slices.Equal(v.Enabled, []string{taskWorkspaceID}) || !v.RestartRequired || slices.Contains(v.Loaded, taskWorkspaceID) {
		t.Fatalf("saving the module while the Task Kernel defaults on = %+v", v)
	}
	if _, err := change.apply(t.Context()); !errors.Is(err, approvalops.ErrStale) {
		t.Fatalf("applying an earlier replacement after PUT returned %v, want stale approval", err)
	}
	s = newService()
	if v := view(http.MethodGet, ""); v.RestartRequired || !slices.Contains(v.Loaded, taskWorkspaceID) {
		t.Fatalf("loaded after restart = %+v", v)
	}
	mustDo(t, st.PutSetting(t.Context(), settingsKey, map[string]bool{"tasks_kernel": false}))
	if v := view(http.MethodGet, ""); v.RestartRequired || !slices.Contains(v.Loaded, taskWorkspaceID) {
		t.Fatalf("loaded module with a saved Tasks Kernel opt-out = %+v", v)
	}
	const disableDefault = `{"module":"default-on-test","state":"disabled"}`
	for range 2 {
		if v := view(http.MethodPut, disableDefault); !v.RestartRequired || !slices.Equal(v.Disabled, []string{defaultOn}) ||
			!slices.Equal(v.Enabled, []string{taskWorkspaceID}) {
			t.Fatalf("pending disabled default-on module = %+v", v)
		}
	}
	if v := view(http.MethodPut, `{"module":"default-on-test","state":"enabled"}`); v.RestartRequired || len(v.Disabled) != 0 ||
		!slices.Equal(v.Enabled, []string{taskWorkspaceID}) {
		t.Fatalf("re-enabled default-on module = %+v", v)
	}
	if v := view(http.MethodPut, `{"module":"task-workspace","state":"disabled"}`); !v.RestartRequired || len(v.Enabled) != 0 ||
		!slices.Equal(v.Disabled, []string{taskWorkspaceID}) {
		t.Fatalf("pending disabled opt-in module = %+v", v)
	}
	if v := view(http.MethodPut, enable); v.RestartRequired || len(v.Disabled) != 0 ||
		!slices.Equal(v.Enabled, []string{taskWorkspaceID}) {
		t.Fatalf("re-enabled opt-in module = %+v", v)
	}
}
