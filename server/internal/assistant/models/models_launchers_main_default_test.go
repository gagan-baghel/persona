package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type launcherDefaultsHost struct {
	*launcherInventoryHost
	store platformtest.MemStore
}

func (h *launcherDefaultsHost) Store() platform.Store       { return &h.store }
func (*launcherDefaultsHost) HistoryTimeout() time.Duration { return time.Second }
func (*launcherDefaultsHost) AppCall(context.Context, string, string, any, any) error {
	return nil
}

func (*launcherDefaultsHost) OrcaChatStarts(context.Context, string) bool { return false }

func (*launcherDefaultsHost) SupervisionPickerLaunchers(list []assistantwire.ConfiguredLauncher, unavailable []UnavailableLauncher, _ i18n.Lang) ([]assistantwire.ConfiguredLauncher, []UnavailableLauncher) {
	return list, unavailable
}

func newLauncherDefaultsHost(t *testing.T) *launcherDefaultsHost {
	t.Helper()
	h := &launcherDefaultsHost{launcherInventoryHost: newLauncherInventoryHost()}
	h.device.ExternalInventory = false
	c := New(h)
	c.models.Zshrc = map[string][]proto.Launcher{}
	if err := c.SaveModelRecord(t.Context(), "assistant", 0, assistantwire.ModelBinding{
		Provider: "launcher.claude", Model: "sonnet", Effort: "medium",
	}); err != nil {
		t.Fatal(err)
	}
	c.MachineLauncherRoutes()
	return h
}

func (h *launcherDefaultsHost) launchersResponse(t *testing.T, purpose string) map[string]any {
	t.Helper()
	path := "/api/v1/machines/server/launchers"
	if purpose != "" {
		path += "?purpose=" + purpose
	}
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s; want status 200", path, w.Code, w.Body)
	}
	var response map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("GET %s returned invalid JSON: %v", path, err)
	}
	return response
}

func TestMachineLaunchersMainDefault(t *testing.T) {
	wantOrdinary := map[string]any{"provider": "claude", "model": "sonnet", "effort": "medium"}
	for _, tt := range []struct {
		name    string
		binding assistantwire.ModelBinding
		want    any
	}{
		{
			name:    "Configured",
			binding: assistantwire.ModelBinding{Model: "opus", Effort: "high", PermissionMode: proto.ModeDefault},
			want:    map[string]any{"provider": "claude", "model": "opus", "effort": "high", "permission_mode": "default"},
		},
		{name: "Inherited", want: wantOrdinary},
		{
			name:    "LegacyDirectAPI",
			binding: assistantwire.ModelBinding{Provider: "legacy.ai", Model: "opus"},
			want:    nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newLauncherDefaultsHost(t)
			if tt.binding != (assistantwire.ModelBinding{}) {
				// Write the record directly so the fixture can represent a legacy direct API binding.
				if err := h.store.PutSetting(t.Context(), ModelRecordKey(PurposeMain), ModelRecord{Revision: 1, Binding: tt.binding}); err != nil {
					t.Fatal(err)
				}
			}
			response := h.launchersResponse(t, "assistant")
			if got := response["default"]; !reflect.DeepEqual(got, wantOrdinary) {
				t.Fatalf("assistant default = %#v; want %#v", got, wantOrdinary)
			}
			got, exists := response["main_default"]
			if !exists || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("assistant main_default = %#v (present: %t); want %#v", got, exists, tt.want)
			}
			legacy, exists := h.launchersResponse(t, PurposeMain)["default"]
			if !exists || !reflect.DeepEqual(got, legacy) {
				t.Fatalf("assistant main_default = %#v; assistant.main default = %#v (present: %t)", got, legacy, exists)
			}
		})
	}
}

func TestMachineLaunchersMainDefaultOnlyForAssistant(t *testing.T) {
	h := newLauncherDefaultsHost(t)
	for _, tt := range []struct{ name, purpose string }{
		{name: "agent.new", purpose: "agent.new"},
		{name: "NoPurpose"},
		{name: PurposeSupervise, purpose: PurposeSupervise},
		{name: PurposeMain, purpose: PurposeMain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if value, exists := h.launchersResponse(t, tt.purpose)["main_default"]; exists {
				t.Fatalf("purpose %q returned unexpected main_default: %#v", tt.purpose, value)
			}
		})
	}
}

type launcherDefaultPermHost struct {
	*launcherDefaultsHost
	claudeDefaultMode string
}

func (h *launcherDefaultPermHost) Call(ctx context.Context, device string, method string, params, out any) error {
	if method == assistantwire.DeviceClaudeSettings {
		raw, _ := json.Marshal(map[string]any{
			"settings": []map[string]any{
				{"key": proto.ClaudeDefaultModeSetting, "value": h.claudeDefaultMode},
			},
		})
		return json.Unmarshal(raw, out)
	}
	return h.launcherDefaultsHost.Call(ctx, device, method, params, out)
}

func TestMachineLaunchersDefaultPermissionMode(t *testing.T) {
	t.Run("gateway defaults to ask-each-time and direct follows machine settings", func(t *testing.T) {
		h := &launcherDefaultPermHost{
			launcherDefaultsHost: &launcherDefaultsHost{launcherInventoryHost: newLauncherInventoryHost()},
			claudeDefaultMode:    "auto",
		}
		h.device.ExternalInventory = false
		c := New(h)
		c.models.Zshrc = map[string][]proto.Launcher{
			"server": {
				{Name: "gw-managed", Source: "persona", Agent: "claude", BaseURL: "https://gateway.example.com"},
				{Name: "gw-shell", Source: "zshrc", Agent: "claude", BaseURL: "https://gateway.example.com"},
				{Name: "direct-claude", Source: "builtin", Agent: "claude"},
			},
		}
		stored := []StoredLauncher{
			{ManagedLauncher: proto.ManagedLauncher{Name: "gw-managed", BaseURL: "https://gateway.example.com"}},
		}
		shown := []LauncherWithHealth{
			{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "gw-managed", Source: "persona"}, AgentType: "claude"}},
			{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "gw-shell", Source: "zshrc", BaseURL: "https://gateway.example.com"}, AgentType: "claude"}},
			{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "direct-claude", Source: "builtin"}, AgentType: "claude"}},
		}
		c.populateDefaultPermissionModes(t.Context(), "server", true, shown, stored)
		if shown[0].DefaultPermissionMode != proto.ModeDefault {
			t.Fatalf("gw-managed default_permission_mode = %q, want %q", shown[0].DefaultPermissionMode, proto.ModeDefault)
		}
		if shown[1].DefaultPermissionMode != proto.ModeDefault {
			t.Fatalf("gw-shell default_permission_mode = %q, want %q", shown[1].DefaultPermissionMode, proto.ModeDefault)
		}
		if shown[2].DefaultPermissionMode != "auto" {
			t.Fatalf("direct-claude default_permission_mode = %q, want auto", shown[2].DefaultPermissionMode)
		}
	})

	t.Run("gateway honors non-auto machine settings and explicit launcher flags", func(t *testing.T) {
		h := &launcherDefaultPermHost{
			launcherDefaultsHost: &launcherDefaultsHost{launcherInventoryHost: newLauncherInventoryHost()},
			claudeDefaultMode:    "acceptEdits",
		}
		c := New(h)
		stored := []StoredLauncher{
			{ManagedLauncher: proto.ManagedLauncher{Name: "gw-managed", BaseURL: "https://gateway.example.com"}},
			{ManagedLauncher: proto.ManagedLauncher{Name: "gw-plan", BaseURL: "https://gateway.example.com", Args: []string{"--permission-mode", proto.ModePlan}}},
		}
		shown := []LauncherWithHealth{
			{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "gw-managed", Source: "persona"}, AgentType: "claude"}},
			{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "gw-plan", Source: "persona"}, AgentType: "claude"}},
		}
		c.populateDefaultPermissionModes(t.Context(), "server", true, shown, stored)
		if shown[0].DefaultPermissionMode != "acceptEdits" {
			t.Fatalf("gw-managed default_permission_mode = %q, want acceptEdits", shown[0].DefaultPermissionMode)
		}
		if shown[1].DefaultPermissionMode != proto.ModePlan {
			t.Fatalf("gw-plan default_permission_mode = %q, want %q", shown[1].DefaultPermissionMode, proto.ModePlan)
		}
	})
}
