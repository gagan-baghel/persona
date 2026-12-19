//go:build !persona_without_web_publishing && !persona_core_only

package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestWebPublishingLegacySwitchThroughAssistant(test *testing.T) {
	const id = "web-publishing"
	ctx := test.Context()
	service, _, store, _ := startBuiltinSettings(test, db.ModuleSwitch{Disabled: []string{id}}, settings.BuiltinModuleAliases())
	check := func(method, body string, enabled bool) {
		test.Helper()
		req := httptest.NewRequestWithContext(ctx, method, assistantwire.ModulesPath, strings.NewReader(body))
		req.Header.Set(assistant.RoleHeader, "full")
		req.Header.Set(assistantwire.ManagerHeader, assistantwire.AssistantID)
		response := httptest.NewRecorder()
		service.ServeHTTP(response, req)
		var view assistantwire.ModuleSwitchView
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || !slices.Contains(view.HotReload, id) || slices.Contains(view.OptIn, id) ||
			slices.Contains(view.Disabled, id) == enabled || slices.Contains(view.Loaded, id) != enabled {
			test.Fatalf("legacy switch: %d %s", response.Code, response.Body)
		}
		for _, key := range []string{"modules", "assistant.modules"} {
			result := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "get", "key": key})
			var projected db.ModuleSwitch
			if result.IsError || len(result.Content) != 1 || json.Unmarshal([]byte(result.Content[0].Text), &projected) != nil ||
				!slices.Equal(projected.Disabled, view.Disabled) || !slices.Equal(projected.Enabled, view.Enabled) {
				test.Fatalf("%s disagrees with HTTP %+v: %+v", key, view, result)
			}
		}
		var stored db.ModuleSwitch
		if _, err := store.Setting(ctx, db.ModulesSettingKey, &stored); err != nil || !slices.Contains(stored.Disabled, id) || slices.Contains(stored.Enabled, id) {
			test.Fatalf("old producer not fenced: %+v, %v", stored, err)
		}
	}
	check("GET", "", false)
	check("PUT", `{"module":"web-publishing","state":"enabled"}`, true)
	check("PUT", `{"module":"web-publishing","state":"disabled"}`, false)
	check("PUT", `{"module":"web-publishing","state":"enabled"}`, true)
}
