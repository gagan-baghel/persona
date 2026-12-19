package modruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/update"
)

func TestDomainRules(t *testing.T) { domainrules.Check(t) }

type testModule struct {
	info     modapi.Info
	register func(modapi.Host) error
}

func (m testModule) Info() modapi.Info            { return m.info }
func (m testModule) Register(h modapi.Host) error { return m.register(h) }

func testInfo(id string) modapi.Info {
	return modapi.Info{ID: id, API: modapi.API, Origin: modapi.OriginBuiltin, Feature: "module." + id}
}

func identity(_ string, h http.HandlerFunc) http.HandlerFunc { return h }

func TestRouteAdmissionRollsBackPartialModule(t *testing.T) {
	const core = "GET /api/v1/core"
	const feature = "GET /api/v1/item/{id}"
	const equivalent = "GET /api/v1/item/{key}"
	const tool = "refused_tool"
	var r Runtime
	r.Bind(core, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }, true)
	module := func(id string, patterns ...string) testModule {
		info := testInfo(id)
		info.HubRoutes = patterns
		if id == "refused" {
			info.MCPTools = []string{tool}
		}
		return testModule{info, func(h modapi.Host) error {
			for _, pattern := range patterns {
				if err := h.AddHubRoute(pattern, func(w http.ResponseWriter, req *http.Request) {
					_, _ = w.Write([]byte(id + ":" + req.PathValue("id")))
				}); err != nil {
					return err
				}
			}
			if id == "refused" {
				return h.AddMCPTool(modapi.Tool(tool, "", nil, func(context.Context, modapi.ToolCall, struct{}) (modapi.ToolResult, error) {
					return modapi.ToolResult{}, nil
				}))
			}
			return nil
		}}
	}
	r.Load([]modapi.Module{module("refused", feature, core), module("admitted", feature), module("later", equivalent)},
		nil, modapi.Ports{}, nil, identity, t.Logf)
	snapshot := r.Current()
	k := snapshot.Kernel()
	if !k.Loaded("admitted") || !strings.Contains(k.Skipped("refused"), core) || !strings.Contains(k.Skipped("later"), equivalent) {
		t.Fatalf("loaded %v, refused %q, later %q", k.Modules(), k.Skipped("refused"), k.Skipped("later"))
	}
	if _, ok := k.MCPTool(tool); ok {
		t.Fatal("refused module left a tool behind")
	}
	if !slices.Equal(snapshot.Routes(), []string{core, feature}) {
		t.Fatalf("Routes() = %v", snapshot.Routes())
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/item/a%2Fb", nil))
	if w.Code != http.StatusOK || w.Body.String() != "admitted:a/b" {
		t.Fatalf("GET = %d %q", w.Code, w.Body)
	}
}

func TestHotSwitchWithdrawsBeforeJoiningAndSerializesReenable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const pattern = "POST /api/v1/later/{id}/handled"
		const path = "/api/v1/later/a/handled"
		st := &platformtest.MemStore{}
		started, stopping, release := make(chan struct{}, 2), make(chan error, 1), make(chan struct{})
		var r Runtime
		r.Bind("/api/v1/later/{id}/handled", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) }, false)
		hot := testInfo("hot")
		hot.HotReload, hot.HubRoutes, hot.BackgroundJobs = true, []string{pattern}, []string{"loop"}
		module := testModule{hot, func(h modapi.Host) error {
			if err := h.AddHubRoute(pattern, func(w http.ResponseWriter, req *http.Request) {
				_, _ = w.Write([]byte(req.PathValue("id")))
			}); err != nil {
				return err
			}
			return h.AddBackgroundJob("loop", func(ctx context.Context) error {
				started <- struct{}{}
				<-ctx.Done()
				if r.Current().Kernel().Loaded("hot") {
					return ctx.Err() // manager shutdown
				}
				var saved settings.ModuleSwitch
				_, err := st.Setting(context.WithoutCancel(ctx), db.ModulesSettingKey, &saved)
				if err == nil && !slices.Contains(saved.Disabled, "hot") {
					err = errors.New("job cleanup read an out-of-order settings write")
				}
				stopping <- err
				<-release
				return ctx.Err()
			})
		}}
		cold := testModule{testInfo("cold"), func(modapi.Host) error { return nil }}
		r.Load([]modapi.Module{module, cold}, nil, modapi.Ports{}, nil, identity, t.Logf)
		before := r.Current()
		changes := settings.NewModuleChanges(func(_ context.Context, sw settings.ModuleSwitch) error {
			return r.Publish(sw, func(bool) {})
		})
		if err := st.PutSetting(t.Context(), db.ModulesSettingKey, settings.ModuleSwitch{Disabled: []string{"cold"}}); err != nil {
			t.Fatal(err)
		}
		recovered := make(chan struct{})
		close(recovered)
		defer r.StartJobs(t.Context(), recovered, func(ctx context.Context) { <-ctx.Done() })()
		<-started
		patch := func(state assistantwire.ModuleSwitchState) <-chan error {
			done := make(chan error, 1)
			starting := make(chan struct{})
			go func() {
				close(starting)
				_, err := changes.Patch(t.Context(), st, assistantwire.ModuleSwitchUpdate{Module: "hot", State: state}, false)
				done <- err
			}()
			<-starting
			return done
		}
		off := patch(assistantwire.ModuleSwitchStateDisabled)
		if err := <-stopping; err != nil {
			t.Error(err)
		}
		synctest.Wait()
		if len(off) != 0 {
			t.Error("the switch completed before the stopped job exited")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		during := r.Current()
		if w.Code != http.StatusNotFound || len(during.Routes()) != 0 || !slices.Equal(before.Routes(), []string{pattern}) {
			t.Errorf("route withdrawn = %d, routes before and during = %v, %v", w.Code, before.Routes(), during.Routes())
		}
		on := patch(assistantwire.ModuleSwitchStateEnabled)
		close(release)
		for _, done := range []<-chan error{off, on} {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		<-started
		after := r.Current()
		if !after.Kernel().Loaded("cold") || !after.RestartRequired(settings.ModuleSwitch{Disabled: []string{"cold"}}) {
			t.Fatal("hot switches lost a pending cold change")
		}
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if w.Code != http.StatusOK || w.Body.String() != "a" {
			t.Fatalf("re-enabled route = %d %q", w.Code, w.Body)
		}
	})
}

func TestCoreReminderStartsOnceAfterRecoveryAndSurvivesHotSwitches(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		info := testInfo("checklist")
		info.HotReload = true
		var r Runtime
		r.Load([]modapi.Module{testModule{info, func(modapi.Host) error { return nil }}}, nil, modapi.Ports{}, nil, identity, t.Logf)
		recovered := make(chan struct{})
		starts := 0
		exits := 0
		stop := r.StartJobs(t.Context(), recovered, func(ctx context.Context) {
			starts++
			<-ctx.Done()
			exits++
		})
		defer stop()
		set := func(off []string) {
			t.Helper()
			if err := r.Publish(settings.ModuleSwitch{Disabled: off}, func(bool) {}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		set([]string{info.ID})
		if starts != 0 {
			t.Fatal("reminders started during recovery")
		}
		close(recovered)
		set(nil)
		set([]string{info.ID})
		set(nil)
		if starts != 1 || exits != 0 {
			t.Fatalf("before shutdown: %d reminder starts and %d exits", starts, exits)
		}
		stop()
		if exits != 1 {
			t.Fatalf("after shutdown: %d reminder exits, want 1", exits)
		}
	})
}

func TestSameSavedSwitchRetriesFailedRegistration(t *testing.T) {
	const id = "hot"
	info := testInfo(id)
	info.HotReload = true
	info.Default = modapi.DefaultOff
	attempts := 0
	m := testModule{info, func(modapi.Host) error {
		attempts++
		if attempts == 1 {
			return errors.New("registration failed")
		}
		return nil
	}}
	var r Runtime
	r.Load([]modapi.Module{m}, []string{id}, modapi.Ports{}, nil, identity, t.Logf)
	st := &platformtest.MemStore{}
	changes := settings.NewModuleChanges(func(_ context.Context, sw settings.ModuleSwitch) error {
		return r.Publish(sw, func(bool) {})
	})
	patch := assistantwire.ModuleSwitchUpdate{Module: id, State: assistantwire.ModuleSwitchStateEnabled}
	if _, err := changes.Patch(t.Context(), st, patch, true); err == nil || r.Current().Kernel().Loaded(id) {
		t.Fatalf("first enable: %v", err)
	}
	var saved json.RawMessage
	if _, err := st.Setting(t.Context(), db.ModulesSettingKey, &saved); err != nil || len(saved) == 0 {
		t.Fatalf("setting was not committed before publication: %s, %v", saved, err)
	}
	if _, err := changes.Patch(t.Context(), st, patch, true); err != nil || !r.Current().Kernel().Loaded(id) {
		t.Fatalf("retry enable: %v", err)
	}
}

func TestModuleFeatureFlagsIncludeProtocolMarker(t *testing.T) {
	m := testModule{info: testInfo("feature-test"), register: func(modapi.Host) error { return nil }}
	flags := func(mods []modapi.Module, off ...string) []string {
		var r Runtime
		r.Load(mods, off, modapi.Ports{}, nil, identity, t.Logf)
		return r.Current().Features()
	}
	for _, tc := range []struct {
		name    string
		mods    []modapi.Module
		off     []string
		feature bool
	}{
		{"loaded", []modapi.Module{m}, nil, true},
		{"off", []modapi.Module{m}, []string{"feature-test"}, false},
		{"core only", []modapi.Module{}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := flags(tc.mods, tc.off...)
			if !slices.Contains(got, "modules") {
				t.Errorf("module protocol marker is missing: %v", got)
			}
			if slices.Contains(got, "module.feature-test") != tc.feature {
				t.Errorf("module feature presence is wrong: %v", got)
			}
		})
	}
}

// The client-only modules (modapi.ClientModules) have no manifest on the server, so the manager announces their flags
// itself: on by default beside the marker, off when the modules setting names them, and never from the list when this
// build has a module of that id (its load state decides).
func TestClientOnlyModuleFlagsFollowTheSwitch(t *testing.T) {
	ids := modapi.ClientModules()
	if len(ids) == 0 {
		t.Skip("no client-only module is listed")
	}
	flags := func(mods []modapi.Module, off ...string) []string {
		var r Runtime
		r.Load(mods, off, modapi.Ports{}, nil, identity, t.Logf)
		return r.Current().Features()
	}
	got := flags([]modapi.Module{})
	for _, id := range ids {
		// Persona Core alone leaves out the few whose flag it never announced (modapi.FullEditionClientModules).
		want := update.ThisEdition != nodeproto.EditionCore || !slices.Contains(modapi.FullEditionClientModules(), id)
		if slices.Contains(got, "module."+id) != want {
			t.Errorf("a manager without built-in modules announces client-only module %s: %v, want %v (%s edition): %v",
				id, !want, want, update.ThisEdition, got)
		}
	}
	off := ids[0]
	got = flags([]modapi.Module{}, off)
	if slices.Contains(got, "module."+off) || !slices.Contains(got, "modules") {
		t.Errorf("switched off, %s is still announced or the marker is gone: %v", off, got)
	}
	// A built-in module of the same id, switched off or without a feature, is not announced from the list.
	same := testModule{info: testInfo(off), register: func(modapi.Host) error { return nil }}
	same.info.Feature = ""
	if got = flags([]modapi.Module{same}); slices.Contains(got, "module."+off) {
		t.Errorf("a built-in module %s without a feature was announced from the client-only list: %v", off, got)
	}
}
