//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/execpoolhost"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// needsPoolsModule skips a test of the pools themselves in a build without the execution-pools module
// (persona_without_execution_pools, persona_core_only), where every pool surface is off.
func needsPoolsModule(t testing.TB) {
	t.Helper()
	if !execpoolhost.InBuild(moduleswitch.Set{}) {
		t.Skip("the execution-pools module is not in this build")
	}
}

// The execution pools module is opt-in: a new hub runs without it, the enabled list turns it on, and a disabled
// list never turns an opt-in module on (#18707).
func TestExecutionPoolsModuleIsOptIn(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	want := withOptIn()
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("new hub switched off %v, want %v", got, want)
	}
	if got := ReadModuleSwitch(ctx, nil, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("no store switched off %v, want %v", got, want)
	}
	if err := st.PutSetting(ctx, modulesKey, ModuleSwitch{Disabled: []string{"glasses"}, Enabled: []string{execpoolhost.ModuleID}}); err != nil {
		t.Fatal(err)
	}
	want = slices.DeleteFunc(withOptIn("glasses"), func(id string) bool { return id == execpoolhost.ModuleID })
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("enabled pools switched off %v, want %v", got, want)
	}

	s := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return st }, Logf: testLogf(t), Modules: []modapi.Module{}})
	for raw, want := range map[string]string{
		`{"disabled":[],"enabled":["briefing"]}`:                                   "is not opt-in",
		`{"disabled":["execution-pools"],"enabled":["execution-pools"]}`:           "both disabled and enabled",
		`{"disabled":[],"enabled":["execution-pools","execution-pools"]}`:          "enabled twice",
		`{"disabled":[],"enabled":["execution-pools"]}`:                            "",
		`{"disabled":["glasses"],"enabled":["execution-pools"],"other":"ignored"}`: "",
	} {
		_, err := s.setModuleSwitch(ctx, json.RawMessage(raw))
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", raw, err)
		case want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: err = %v, want %q", raw, err, want)
		}
	}
}

// A hub that saved pools before the module became opt-in keeps it on, and writes that down once, so deleting its last
// pool later does not turn the module off; the owner's disabled list still wins.
func TestSavedPoolsKeepExecutionPoolsOn(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	otherOptIn := slices.DeleteFunc(withOptIn(), func(id string) bool { return id == execpoolhost.ModuleID })
	want := append([]string{"glasses"}, otherOptIn...)
	if err := st.PutSetting(ctx, modulesKey, ModuleSwitch{Disabled: []string{"glasses"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, execpoolhost.PoolsSettingKey, []map[string]any{{"id": "dev"}}); err != nil {
		t.Fatal(err)
	}
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("hub with saved pools switched off %v, want %v", got, want)
	}
	var sw ModuleSwitch
	if _, err := st.Setting(ctx, modulesKey, &sw); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sw.Enabled, []string{execpoolhost.ModuleID}) || !slices.Equal(sw.Disabled, []string{"glasses"}) {
		t.Fatalf("stored switch = %+v", sw)
	}
	if err := st.PutSetting(ctx, execpoolhost.PoolsSettingKey, []map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if got := ReadModuleSwitch(ctx, st, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("after deleting every pool switched off %v, want %v", got, want)
	}

	// A pools row that cannot be read may hold pools: the module stays on for this start, and nothing is written.
	unread := &memStore{}
	unread.FailKey(execpoolhost.PoolsSettingKey, errors.New("database hiccup"))
	if got := ReadModuleSwitch(ctx, unread, t.Logf); !slices.Equal(got, otherOptIn) {
		t.Fatalf("unreadable pools row switched off %v, want %v", got, otherOptIn)
	}
	if found, err := unread.Setting(ctx, modulesKey, &ModuleSwitch{}); err != nil || found {
		t.Fatalf("unreadable pools row wrote the switch (found %v, %v)", found, err)
	}

	off := &memStore{}
	if err := off.PutSetting(ctx, modulesKey, ModuleSwitch{Disabled: []string{execpoolhost.ModuleID}}); err != nil {
		t.Fatal(err)
	}
	if err := off.PutSetting(ctx, execpoolhost.PoolsSettingKey, []map[string]any{{"id": "dev"}}); err != nil {
		t.Fatal(err)
	}
	want = append([]string{execpoolhost.ModuleID}, otherOptIn...)
	if got := ReadModuleSwitch(ctx, off, t.Logf); !slices.Equal(got, want) {
		t.Fatalf("owner-disabled pools switched off %v, want %v", got, want)
	}
}

// Without the module the pools are gone from every surface, and the saved pools, state and ledger stay stored.
func TestExecutionPoolsOffWithoutTheModule(t *testing.T) {
	ctx := context.Background()
	st := &memStore{}
	saved := []map[string]any{{"id": "dev"}}
	savedState := map[string]any{"revision": 3}
	savedLedger := []map[string]any{{"id": "dev", "point": 2}}
	if err := st.PutSetting(ctx, execpoolhost.PoolsSettingKey, saved); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "execution.pools.state", savedState); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "execution.pools.ledger", savedLedger); err != nil {
		t.Fatal(err)
	}
	s := New(Options{Hub: newFakeHub().withMachine(), Store: func() Store { return st }, Logf: testLogf(t), ModulesOff: []string{execpoolhost.ModuleID}})
	if s.poolsOn() {
		t.Fatal("pools on without the module")
	}
	if !slices.Contains(s.Routes(), "GET /api/v1/entities/resources") {
		t.Fatal("core entity links route disappeared when execution-pools was off")
	}
	for _, route := range []struct{ method, path, pattern string }{
		{"GET", "/api/v1/execution/pools", "GET /api/v1/execution/pools"},
		{"GET", "/api/v1/execution/pools/dev", "GET /api/v1/execution/pools/{id}"},
		{"PUT", "/api/v1/execution/pools/dev", "PUT /api/v1/execution/pools/{id}"},
		{"DELETE", "/api/v1/execution/pools/dev", "DELETE /api/v1/execution/pools/{id}"},
		{"POST", "/api/v1/execution/pools/rollback", "POST /api/v1/execution/pools/rollback"},
		{"POST", "/api/v1/execution/pools/resolve", "POST /api/v1/execution/pools/resolve"},
		{"GET", "/api/v1/execution/topology", "GET /api/v1/execution/topology"},
		{"PUT", "/api/v1/execution/topology", "PUT /api/v1/execution/topology"},
	} {
		if slices.Contains(s.Routes(), route.pattern) {
			t.Errorf("module route %s stayed listed while off", route.pattern)
		}
		if code, raw := launcherCall(t, s, route.method, route.path, `{}`); code != 404 {
			t.Errorf("%s %s = %d %s, want 404", route.method, route.path, code, raw)
		}
	}
	if err := s.applyTaskPool(ctx, &PlanTask{Pool: "dev"}); err != errPoolsOff {
		t.Errorf("task pool = %v, want errPoolsOff", err)
	}
	if err := s.applyTaskPool(ctx, &PlanTask{}); err != nil {
		t.Errorf("task without a pool = %v", err)
	}
	for _, method := range []string{assistantwire.MethodExecutionPoolResolve, assistantwire.MethodExecutionPoolReserve} {
		if _, err := s.handleExecPoolBus(ctx, method, func(any) error { return nil }); err == nil || !strings.Contains(err.Error(), "execution-pools module") {
			t.Errorf("bus %s = %v, want errPoolsOff", method, err)
		}
	}
	if res, err := s.handleExecPoolBus(ctx, assistantwire.MethodExecutionPoolRelease, func(v any) error {
		return json.Unmarshal([]byte(`{"reservation_id":"res-1"}`), v)
	}); err != nil || res == nil {
		t.Errorf("bus release while off = (%v, %v)", res, err)
	}
	if lim := s.withPoolLimit(ctx, admissionLimits{DirectionCap: 4}, "dev", "claude"); len(lim.Groups) != 0 {
		t.Errorf("withPoolLimit grouped while off: %+v", lim)
	}
	caps := []string{assistantwire.CapabilityExecutionPools, assistantwire.CapabilityEntityLinks, assistantwire.CapabilityExecutionPoolReserve}
	if got := withPools(slices.Clone(caps), s); !slices.Equal(got, []string{assistantwire.CapabilityEntityLinks}) {
		t.Errorf("hello capabilities without pools = %v", got)
	}
	if got := withPools(slices.Clone(caps), nil); !slices.Equal(got, []string{assistantwire.CapabilityEntityLinks}) {
		t.Errorf("hello capabilities before the service = %v", got)
	}
	var kept []map[string]any
	if _, err := st.Setting(ctx, execpoolhost.PoolsSettingKey, &kept); err != nil || len(kept) != 1 {
		t.Errorf("saved pools = %v (%v), want kept", kept, err)
	}
	var keptState map[string]any
	if _, err := st.Setting(ctx, "execution.pools.state", &keptState); err != nil || keptState["revision"] != float64(3) {
		t.Errorf("saved state = %v (%v), want kept", keptState, err)
	}
	var keptLedger []map[string]any
	if _, err := st.Setting(ctx, "execution.pools.ledger", &keptLedger); err != nil || len(keptLedger) != 1 {
		t.Errorf("saved ledger = %v (%v), want kept", keptLedger, err)
	}

	needsPoolsModule(t)
	on, _ := launcherTestService(t)
	if !on.poolsOn() {
		t.Fatal("pools off with every module loaded")
	}
	if got := withPools(slices.Clone(caps), on); !slices.Equal(got, caps) {
		t.Errorf("hello capabilities with pools = %v", got)
	}
}
