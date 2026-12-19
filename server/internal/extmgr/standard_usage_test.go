//go:build !persona_without_cache_monitor && !persona_core_only

package extmgr

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	usagemeterlocal "github.com/nwverse/persona/server/internal/usagemeter/local"
)

const monitorID = "cache-monitor"

func monitorManifest(test *testing.T) []byte {
	test.Helper()
	for _, program := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if program.Module == monitorID {
			return program.Manifest
		}
	}
	test.Fatal("missing standard cache monitor")
	return nil
}

func monitorManager(test *testing.T, saved db.ModuleSwitch) *Manager {
	test.Helper()
	store := isolatedExtensionStore(test)
	lease, err := store.AcquireManagerWriterLease(test.Context(), "usage-test", 5*time.Minute)
	if err != nil || lease == nil {
		test.Fatalf("writer lease: %v", err)
	}
	store.SetWriterLease(lease)
	if err := store.PutSetting(test.Context(), db.ModulesSettingKey, saved); err != nil {
		test.Fatal(err)
	}
	manager := newTestManager(test)
	manager.store, manager.opts.Store = store, store
	manager.opts.BuiltinBootstraps = map[string]extension.BuiltinBootstrap{monitorID: db.BootstrapOptInBuiltin}
	manager.opts.BuiltinModuleAliases = []string{monitorID}
	manager.localUsage.prepare = usagemeterlocal.PrepareLocalUsage
	machine := &Machine{cfg: MachineConfig{ID: "here", Kind: "local"}}
	manager.machines = append(manager.machines, machine)
	manager.byID["here"] = machine
	return manager
}

func TestCacheMonitorSwitchPostgres(test *testing.T) {
	for _, scenario := range []struct {
		name                                       string
		module, disabled, installed, enabled, want bool
	}{
		{name: "new installation"},
		{name: "opted in", module: true, want: true},
		{name: "explicit disable wins", module: true, disabled: true},
		{name: "extension disabled", module: true, installed: true},
		{name: "module off", installed: true, enabled: true},
		{name: "both enabled", module: true, installed: true, enabled: true, want: true},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			var saved db.ModuleSwitch
			if scenario.module {
				saved.Enabled = []string{monitorID}
			}
			if scenario.disabled {
				saved.Disabled = []string{monitorID}
			}
			manager := monitorManager(test, saved)
			ctx := test.Context()
			at := time.Now().UTC().Truncate(time.Microsecond)
			if scenario.installed {
				manifest := json.RawMessage(`{"manifest_version":1,"id":"cache-monitor","name":"Cache monitor","version":"7.2.1","engines":{"extension_protocol":1},"contributes":{"ui":[{"id":"cache","title":"Cache monitor","placement":"nav_page"},{"id":"summary","title":"Summary","placement":"overview_card","opens":"cache"}]}}`)
				row := extension.Record{ID: monitorID, Source: extension.SourceBuiltin, Version: "7.2.1", Manifest: manifest,
					Enabled: scenario.enabled, InstalledAt: at, UpdatedAt: at, DisabledContributions: []string{"ui/summary"}}
				if err := manager.store.(*db.DB).PutExtension(ctx, row); err != nil {
					test.Fatal(err)
				}
			}
			startTestExtensions(test, manager)
			registry := manager.extensions.reg
			current := registry.SnapshotExact(monitorID)
			if current == nil || current.Problem != "" || current.Record.Enabled != scenario.want || !current.Record.TrustedBuiltin() || !sameValue(current.Record.Config, []byte(`{}`)) {
				test.Fatalf("legacy choice or machine scope changed: %+v", current)
			}
			if scenario.installed && (!current.Record.InstalledAt.Equal(at) || len(current.Record.Granted.Hub) != 0 || current.PendingBuiltin == nil || !slices.Equal(current.Manifest.Items("ui"), []string{"cache"})) {
				test.Fatal("legacy installation, consent or contribution preference was replaced")
			}
			if !scenario.want {
				assertMonitorStopped(test, manager)
			} else if scenario.installed {
				result, err := manager.uiCall(ctx, monitorID, "cache", uiRequest{lang: "en"})
				if err != nil || result.View == nil || !strings.Contains(result.View.Sections[0].Items[0].Text, "permission") {
					test.Fatalf("legacy host version or missing permission blocked recovery: %+v, %v", result, err)
				}
				if err := registry.ApproveBuiltinUpgrade(ctx, monitorID, extension.Digest(current.PendingBuiltin), "owner"); err != nil {
					test.Fatal(err)
				}
				approved := registry.SnapshotExact(monitorID)
				if !sameValue(approved.Record.Config, []byte(`{}`)) || !slices.Equal(approved.Manifest.Items("ui"), []string{"cache"}) {
					test.Fatal("approval selected a machine or restored the hidden card")
				}
			}
		})
	}
}

func TestCacheMonitorSavedMachinePostgres(test *testing.T) {
	for _, machine := range []string{"here", "removed"} {
		test.Run(machine, func(test *testing.T) {
			localUsageSessionFixture(test)
			manager := monitorManager(test, db.ModuleSwitch{Enabled: []string{monitorID}})
			ctx := test.Context()
			at := time.Now().UTC().Truncate(time.Microsecond)
			selection := json.RawMessage(`{"usage_machine":"` + machine + `"}`)
			row := extension.Record{ID: monitorID, Source: extension.SourceBuiltin, Enabled: true, Version: "1.0.0", InstalledAt: at, UpdatedAt: at,
				Manifest: monitorManifest(test), Config: selection, Granted: extension.Permissions{Hub: []string{extension.ScopeMachineUsageRead}}}
			if err := manager.store.(*db.DB).PutExtension(ctx, row); err != nil {
				test.Fatal(err)
			}
			startTestExtensions(test, manager)
			current := manager.extensions.reg.SnapshotExact(monitorID)
			if current == nil || current.PendingBuiltin != nil || !current.Record.InstalledAt.Equal(at) || !sameValue(current.Record.Config, selection) || !slices.Equal(current.Record.Granted.Hub, row.Granted.Hub) {
				test.Fatalf("saved scope changed at cutover: %+v", current)
			}
			result, err := manager.uiCall(ctx, monitorID, "summary", uiRequest{lang: "en"})
			body, _ := json.Marshal(result.View)
			want := "90.0%"
			if machine != "here" {
				want = "unavailable"
			}
			if err != nil || !strings.Contains(string(body), want) {
				test.Fatalf("wrong machine used: %s, %v", body, err)
			}
		})
	}
}

func assertMonitorStopped(test *testing.T, manager *Manager) {
	test.Helper()
	if program := manager.extensions.get(monitorID); program != nil && program.proc != nil {
		test.Fatal("inactive installation retained a producer")
	}
	for _, place := range manager.extensions.uiPlaces("", "", "web", "") {
		if place.Extension == monitorID {
			test.Fatalf("inactive installation left a UI place: %+v", place)
		}
	}
	for _, contribution := range []string{"cache", "summary"} {
		if _, err := manager.uiCall(test.Context(), monitorID, contribution, uiRequest{}); err != errNoExtension {
			test.Fatalf("inactive %s still reachable: %v", contribution, err)
		}
	}
}

func TestCacheMonitorHandoffPostgres(test *testing.T) {
	localUsageSessionFixture(test)
	manager := monitorManager(test, db.ModuleSwitch{Enabled: []string{monitorID}})
	ctx := test.Context()
	startTestExtensions(test, manager)
	registry := manager.extensions.reg
	compiled := registry.SnapshotExact(monitorID)
	if compiled == nil || !registry.CanHandoffBuiltin(monitorID) || !compiled.Record.UsesPublicRuntime() || !slices.Equal(compiled.Record.Granted.Hub, []string{extension.ScopeMachineUsageRead}) {
		test.Fatalf("not a standard usage reader: %+v", compiled)
	}
	mux := http.NewServeMux()
	manager.extensionUIRoutes(mux)
	request := func(method, path, body, lang string, caller principal) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(withPrincipal(ctx, caller), method, path, strings.NewReader(body))
		req.Header.Set("Accept-Language", lang)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		return response
	}
	owner := principal{Role: roleFull}
	const route = "/api/v1/extensions/cache-monitor/-/ui/"
	draw := func(page, body, want string) {
		test.Helper()
		result := request("POST", route+page, body, "en", owner)
		if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), want) {
			test.Fatalf("render %s: %d %s", page, result.Code, result.Body)
		}
	}
	draw("cache", `{"values":{"usage_machine":"here"}}`, "Choose the local computer")
	selection := []byte(`{"usage_machine":"here"}`)
	if err := registry.SetConfig(ctx, monitorID, selection, "owner"); err != nil {
		test.Fatal(err)
	}
	for _, platform := range []string{"web", "ios"} {
		list := request("GET", "/api/v1/extensions/-/ui?platform="+platform, "", "ja", owner)
		var discovery struct{ UI []UIPlace }
		if err := json.Unmarshal(list.Body.Bytes(), &discovery); err != nil {
			test.Fatal(err)
		}
		var seen []string
		for _, place := range discovery.UI {
			if place.Extension == monitorID {
				seen = append(seen, place.Placement+"/"+place.ID+"/"+place.Opens)
				if place.Title == "Cache monitor" || place.Title == "Prompt cache · 24h" {
					test.Fatal("untranslated place")
				}
			}
		}
		slices.Sort(seen)
		if !slices.Equal(seen, []string{"nav_page/cache/", "overview_card/summary/cache"}) {
			test.Fatalf("%s placements: %v", platform, seen)
		}
		for _, page := range []string{"cache", "summary"} {
			draw(page, `{"context":{"ui_version":14,"platform":"`+platform+`"}}`, "90.0%")
		}
	}
	draw("cache", `{"action":"window","values":{"window":"1h"},"context":{"ui_version":14}}`, `"state":"1h"`)
	draw("cache", `{"state":"1h:detail","context":{"ui_version":14}}`, `"state":"1h:detail"`)
	for _, caller := range []principal{{Role: roleAnswer}, {Role: roleFull, Extension: "other-extension"}} {
		if result := request("POST", route+"cache", "{}", "en", caller); result.Code < 400 {
			test.Fatal("non-owner reached cache data")
		}
	}
	switchTo := func(state assistantwire.ModuleSwitchState) {
		test.Helper()
		before := len(hubOf(manager).broadcastsOf("assistant_pages"))
		if err := manager.SwitchModuleAlias(ctx, assistantwire.ModuleSwitchUpdate{Module: monitorID, State: state}, "owner"); err != nil {
			test.Fatal(err)
		}
		if len(hubOf(manager).broadcastsOf("assistant_pages")) != before+1 {
			test.Fatalf("clients did not receive one places refresh on %s", state)
		}
		view := assistantwire.ModuleSwitchView{OptIn: []string{monitorID}}
		enabled := state == assistantwire.ModuleSwitchStateEnabled
		if err := manager.ProjectModuleAliases(ctx, &view); err != nil || slices.Contains(view.Enabled, monitorID) != enabled || slices.Contains(view.Disabled, monitorID) == enabled || !slices.Contains(view.HotReload, monitorID) {
			test.Fatalf("legacy switch view: %+v, %v", view, err)
		}
	}
	switchTo("disabled")
	assertMonitorStopped(test, manager)
	registry = restartExtensions(manager)
	manager.startExtensions(ctx)
	assertMonitorStopped(test, manager)
	switchTo("enabled")
	draw("summary", `{}`, "90.0%")
	dir := test.TempDir()
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), monitorManifest(test), 0644); err != nil {
		test.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nexec %q cache-monitor\n", selfExecutable())
	if err := os.WriteFile(filepath.Join(dir, monitorID), []byte(script), 0755); err != nil {
		test.Fatal(err)
	}
	if _, err := registry.Preview(ctx, "dir:"+dir, monitorID); err == nil {
		test.Fatal("unsigned package could take over")
	}
	marketID := stageOfficialVoice(test, manager, deviceToken("dev_phone", roleFull), dir)
	record, entry, err := manager.marketEntry(marketID, monitorID)
	if err != nil || !manager.builtinMarketUpgrade(record, entry) {
		test.Fatalf("official upgrade not offered: %v", err)
	}
	market, err := manager.market(record)
	if err != nil {
		test.Fatal(err)
	}
	preview, err := registry.PreviewMarket(ctx, market, marketID, entry, monitorID)
	if err != nil {
		test.Fatal(err)
	}
	installed, err := registry.UpgradePlan(ctx, monitorID, preview.ID, preview.Digest, nil, "owner")
	if err != nil || !installed.Record.VerifiedBuiltinPredecessor() || !installed.Record.InstalledAt.Equal(compiled.Record.InstalledAt) || !sameValue(installed.Record.Config, selection) {
		test.Fatalf("handoff lost the installation: %v", err)
	}
	draw("cache", `{}`, "90.0%")
	before := len(hubOf(manager).broadcastsOf("assistant_pages"))
	if err := registry.Uninstall(ctx, monitorID, true, "owner"); err != nil {
		test.Fatal(err)
	}
	if len(hubOf(manager).broadcastsOf("assistant_pages")) != before+1 {
		test.Fatal("uninstall did not refresh client placements")
	}
	assertMonitorStopped(test, manager)
	restartExtensions(manager)
	manager.startExtensions(ctx)
	assertMonitorStopped(test, manager)
}
