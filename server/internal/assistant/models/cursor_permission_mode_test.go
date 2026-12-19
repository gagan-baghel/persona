package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

type cursorPermModeHost struct {
	*launcherDefaultsHost
}

func (*cursorPermModeHost) DeviceLayer() DeviceLayer         { return nil }
func (*cursorPermModeHost) PhysicalDeviceLayer() DeviceLayer { return nil }
func (*cursorPermModeHost) Canonical(machine string) string  { return machine }
func (*cursorPermModeHost) MachinePending(context.Context, string) bool {
	return false
}
func (*cursorPermModeHost) AgyNodeConfigureCall(context.Context, string) (devicewire.NodeCall, bool) {
	return devicewire.NodeCall{}, false
}
func (*cursorPermModeHost) BotmuxOwnerNodeCall(context.Context, string) (devicewire.NodeCall, bool) {
	return devicewire.NodeCall{}, false
}
func (*cursorPermModeHost) Logf(string, ...any) {}

func TestCursorDefaultPermissionMode(t *testing.T) {
	h := &cursorPermModeHost{
		launcherDefaultsHost: &launcherDefaultsHost{launcherInventoryHost: newLauncherInventoryHost()},
	}
	h.device.ExternalInventory = false
	if err := h.Store().PutSetting(t.Context(), discoveredOptInKey, defaultDiscoveredOptInStore()); err != nil {
		t.Fatal(err)
	}
	c := New(h)
	c.models.Zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "cursor", Agent: "cursor", Source: "zshrc", DisplayName: "Cursor"},
		},
	}
	c.LauncherRoutes()
	c.MachineLauncherRoutes()

	// Default before any setting is saved: bypassPermissions.
	if got := c.CursorDefaultPermissionMode(t.Context()); got != proto.ModeBypass {
		t.Fatalf("default CursorDefaultPermissionMode = %q, want %q", got, proto.ModeBypass)
	}

	shown := []LauncherWithHealth{
		{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "cursor", Agent: "cursor", Source: "zshrc"}, AgentType: "cursor"}},
	}
	c.populateDefaultPermissionModes(t.Context(), "server", true, shown, nil)
	if shown[0].DefaultPermissionMode != proto.ModeBypass {
		t.Fatalf("populateDefaultPermissionModes(cursor) = %q, want %q", shown[0].DefaultPermissionMode, proto.ModeBypass)
	}

	// NodeConnectCalls includes node.configure {"cursor_default_permission_mode": "bypassPermissions"}.
	calls := c.NodeConnectCalls(t.Context(), "server")
	var foundMode string
	for _, call := range calls {
		if call.Method != "node.configure" {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(call.Params, &payload) == nil {
			if m, ok := payload[cursorDefaultPermissionModeField].(string); ok {
				foundMode = m
			}
		}
	}
	if foundMode != proto.ModeBypass {
		t.Fatalf("NodeConnectCalls cursor_default_permission_mode = %q, want %q", foundMode, proto.ModeBypass)
	}

	// PUT /api/v1/launchers/cursor updates the default mode and persists it.
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/launchers/cursor", strings.NewReader(`{"default_permission_mode":"acceptEdits"}`))
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/launchers/cursor = %d %s, want 200", w.Code, w.Body.String())
	}
	var putResp struct {
		Launcher LauncherView `json:"launcher"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if putResp.Launcher.DefaultPermissionMode != "acceptEdits" {
		t.Fatalf("PUT response default_permission_mode = %q, want acceptEdits", putResp.Launcher.DefaultPermissionMode)
	}
	if got := c.CursorDefaultPermissionMode(t.Context()); got != "acceptEdits" {
		t.Fatalf("CursorDefaultPermissionMode after PUT = %q, want acceptEdits", got)
	}

	// populateDefaultPermissionModes reflects the updated setting.
	shown[0].DefaultPermissionMode = ""
	c.populateDefaultPermissionModes(t.Context(), "server", true, shown, nil)
	if shown[0].DefaultPermissionMode != "acceptEdits" {
		t.Fatalf("populateDefaultPermissionModes after PUT = %q, want acceptEdits", shown[0].DefaultPermissionMode)
	}

	// Unsupported mode (e.g. "auto") is rejected with 400.
	badReq := httptest.NewRequestWithContext(t.Context(), http.MethodPut, "/api/v1/launchers/cursor", strings.NewReader(`{"default_permission_mode":"auto"}`))
	badW := httptest.NewRecorder()
	h.mux.ServeHTTP(badW, badReq)
	if badW.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid mode = %d %s, want 400", badW.Code, badW.Body.String())
	}
}
