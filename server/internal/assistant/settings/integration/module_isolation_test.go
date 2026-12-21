//go:build !persona_core_only && !persona_without_cache_monitor && !persona_without_second_opinion

package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestModuleDamagedInstallationPostgres(t *testing.T) {
	ctx := t.Context()
	const broken = "second-opinion"
	const healthy = "cache-monitor"
	aliases := []string{broken, healthy}
	service, _, store, stop := startBuiltinSettings(t, db.ModuleSwitch{}, aliases)
	stop()

	// Corrupt only the manifest identity. The enabled installation and the
	// disabled marker for its retired producer deliberately disagree.
	setManifestID := func(id string) {
		t.Helper()
		err := store.Transaction(ctx, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE plugins SET manifest=jsonb_set(manifest,'{id}',to_jsonb($2::text)) WHERE id=$1`, broken, id)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	installation := func() string {
		t.Helper()
		var row string
		if err := store.QueryRow(ctx, `SELECT to_jsonb(p)::text FROM plugins p WHERE id=$1 AND enabled`, broken).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	setManifestID("other")
	damaged := installation()
	service, _, _, stop = runBuiltinSettings(t, store, aliases)

	request := func(method, body string, want int) assistantwire.ModuleSwitchView {
		t.Helper()
		req := httptest.NewRequestWithContext(ctx, method, assistantwire.ModulesPath, strings.NewReader(body))
		req.Header.Set(assistantwire.RoleHeader, "full")
		req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		out := httptest.NewRecorder()
		service.ServeHTTP(out, req)
		var view assistantwire.ModuleSwitchView
		if out.Code != want || want == http.StatusOK && json.Unmarshal(out.Body.Bytes(), &view) != nil {
			t.Fatalf("%s %s: %d want %d: %s", method, body, out.Code, want, out.Body)
		}
		return view
	}
	check := func(view assistantwire.ModuleSwitchView, ordinaryOff, monitorOn bool) {
		t.Helper()
		if len(view.Unavailable) != 1 || view.Unavailable[broken] != assistantwire.CapabilityReasonCodeModuleLoadFailed ||
			slices.Contains(view.Disabled, broken) || slices.Contains(view.Enabled, broken) ||
			slices.Contains(view.Loaded, broken) || slices.Contains(view.HotReload, broken) ||
			slices.Contains(view.Disabled, "glasses") != ordinaryOff || !slices.Contains(view.HotReload, healthy) ||
			slices.Contains(view.Enabled, healthy) != monitorOn || slices.Contains(view.Disabled, healthy) == monitorOn {
			t.Errorf("wrong switch projection: %+v", view)
		}
	}
	check(request("GET", "", 200), false, false)
	check(request("PUT", `{"module":"glasses","state":"disabled"}`, 200), true, false)
	enabled := request("PUT", `{"module":"cache-monitor","state":"enabled"}`, 200)
	check(enabled, true, true)
	if !slices.Contains(enabled.Loaded, healthy) {
		t.Fatalf("healthy installation missing from the live switch receipt: %+v", enabled)
	}
	for _, state := range []string{"enabled", "disabled"} {
		request("PUT", `{"module":"second-opinion","state":"`+state+`"}`, http.StatusServiceUnavailable)
	}
	result := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "get", "key": "assistant.modules"})
	var tool assistantwire.ModuleSwitchView
	if result.IsError || len(result.Content) != 1 || json.Unmarshal([]byte(result.Content[0].Text), &tool) != nil ||
		tool.Unavailable[broken] != assistantwire.CapabilityReasonCodeModuleLoadFailed ||
		!slices.Equal(tool.Disabled, []string{"glasses"}) || !slices.Equal(tool.Enabled, []string{healthy}) {
		t.Errorf("settings tool: %+v", result)
	}
	stop()
	service, _, _, stop = runBuiltinSettings(t, store, aliases)
	check(request("GET", "", 200), true, true)
	stop()

	var saved db.ModuleSwitch
	if _, err := store.Setting(ctx, db.ModulesSettingKey, &saved); err != nil || !slices.Equal(saved.Disabled, []string{"glasses", broken}) ||
		len(saved.Enabled) != 0 || installation() != damaged {
		t.Fatalf("changed installation or retirement marker: %+v, %v", saved, err)
	}
	setManifestID(broken)
	service, _, _, _ = runBuiltinSettings(t, store, aliases)
	if view := request("GET", "", 200); len(view.Unavailable) != 0 || !slices.Contains(view.HotReload, broken) || slices.Contains(view.Disabled, broken) ||
		!slices.Contains(view.Enabled, healthy) || !slices.Contains(view.Disabled, "glasses") {
		t.Fatalf("repaired installation: %+v", view)
	}
}
