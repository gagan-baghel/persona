//go:build !persona_without_briefing && !persona_core_only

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
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBriefingLegacySwitchThroughAssistant(test *testing.T) {
	const id = "briefing"
	ctx := test.Context()
	service, hub, store, _ := startBuiltinSettings(test, db.ModuleSwitch{Disabled: []string{id}}, settings.BuiltinModuleAliases())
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
		waits := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "get", "key": settings.BriefingWaitsKey})
		if waits.IsError == enabled {
			test.Fatalf("wait setting: enabled=%t got %+v", enabled, waits)
		}
		var stored db.ModuleSwitch
		if _, err := store.Setting(ctx, db.ModulesSettingKey, &stored); err != nil || !slices.Contains(stored.Disabled, id) || slices.Contains(stored.Enabled, id) {
			test.Fatalf("old producer not fenced: %+v, %v", stored, err)
		}
	}
	check("GET", "", false)
	check("PUT", `{"module":"briefing","state":"enabled"}`, true)
	const custom = `{"stalled_minutes":25,"silent_minutes":150,"orphan_minutes":12,"card_minutes":4,"max_rows":7}`
	set := func(raw string) {
		test.Helper()
		done := make(chan proto.ToolResult, 1)
		go func() {
			done <- callSettingsTool(ctx, service, "conversation", map[string]any{"action": "set", "key": settings.BriefingWaitsKey, "value": json.RawMessage(raw)})
		}()
		card := awaitBatchCard(test, hub)
		answerCard(test, ctx, service, card.ID, true)
		if result := <-done; result.IsError {
			test.Fatalf("update waits: %+v", result)
		}
	}
	set(custom)
	check("PUT", `{"module":"briefing","state":"disabled"}`, false)
	check("PUT", `{"module":"briefing","state":"enabled"}`, true)
	get := func() string {
		result := callSettingsTool(ctx, service, "conversation", map[string]string{"action": "get", "key": settings.BriefingWaitsKey})
		if result.IsError || len(result.Content) != 1 {
			test.Fatalf("get waits: %+v", result)
		}
		return result.Content[0].Text
	}
	if got := get(); got != custom {
		test.Fatalf("waits lost across switch: %s", got)
	}
	set("null")
	if got := get(); !strings.Contains(got, `"stalled_minutes":20`) {
		test.Fatalf("waits reset: %s", got)
	}
}
