//go:build !persona_without_second_opinion && !persona_core_only

package integration_test

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestSecondOpinionLegacySettings(test *testing.T) {
	const id = "second-opinion"
	const policy = assistantwire.SecondOpinionPath + "/policy"
	ctx := test.Context()
	service, _, store, _ := startBuiltinSettings(test, db.ModuleSwitch{Disabled: []string{id}}, []string{id})
	request := func(method, path, role, body string, status int) []byte {
		test.Helper()
		req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		req.Header.Set(assistantwire.RoleHeader, role)
		req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		out := httptest.NewRecorder()
		service.ServeHTTP(out, req)
		if out.Code != status {
			test.Fatalf("%s %s: %d want %d: %s", method, path, out.Code, status, out.Body)
		}
		return out.Body.Bytes()
	}
	check := func(method, body string, enabled bool) {
		test.Helper()
		var view assistantwire.ModuleSwitchView
		raw := request(method, assistantwire.ModulesPath, "full", body, 200)
		if json.Unmarshal(raw, &view) != nil || !slices.Contains(view.HotReload, id) || slices.Contains(view.OptIn, id) || slices.Contains(view.Disabled, id) == enabled || slices.Contains(view.Loaded, id) != enabled {
			test.Fatalf("module view: %s", raw)
		}
		var stored db.ModuleSwitch
		if _, err := store.Setting(ctx, db.ModulesSettingKey, &stored); err != nil || !slices.Contains(stored.Disabled, id) || slices.Contains(stored.Enabled, id) {
			test.Fatalf("old producer not fenced: %+v, %v", stored, err)
		}
	}
	check("GET", "", false)
	request("GET", policy, "full", "", 404)
	check("PUT", `{"module":"second-opinion","state":"enabled"}`, true)
	request("GET", assistantwire.SecondOpinionPath+"/status", "answer", "", 200)
	request("PUT", policy, "answer", `{"daily_limit":7}`, 403)
	request("POST", assistantwire.SecondOpinionPath+"/review", "answer", `{}`, 403)
	request("PUT", policy, "full", `{"daily_limit":7,"provider_repo_allowlist":{"example":["*"]}}`, 400)
	request("PUT", policy, "full", `{"daily_limit":7,"provider_repo_allowlist":{"example":["example.com/team/project"]}}`, 200)
	check("PUT", `{"module":"second-opinion","state":"disabled"}`, false)
	request("GET", policy, "full", "", 404)
	check("PUT", `{"module":"second-opinion","state":"enabled"}`, true)
	var saved assistantwire.SecondOpinionPolicy
	if json.Unmarshal(request("GET", policy, "full", "", 200), &saved) != nil || saved.DailyLimit != 7 || !slices.Equal(saved.ProviderRepoAllowlist["example"], []string{"example.com/team/project"}) {
		test.Fatalf("policy lost: %+v", saved)
	}
}
