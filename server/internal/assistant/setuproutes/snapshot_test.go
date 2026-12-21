package setuproutes

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/capabilitymatrix"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
)

type testProfile struct {
	MachineID     string `json:"machine_id,omitempty"`
	MainMachineID string `json:"main_machine_id,omitempty"`
	Launcher      string `json:"launcher,omitempty"`
}

type testChannelList struct {
	Channels []channel.View `json:"channels"`
}

func handleReadOnlyApps(t *testing.T, base *platformtest.FakeBase, pushReady bool, pushErr error, channels []channel.View, appCalls *int) {
	t.Helper()
	base.HandleCalls(func(context.Context, string, string, any) (any, error) {
		t.Fatal("snapshot made a device call")
		return nil, nil
	})
	base.HandleAppCalls(func(_ context.Context, app, method string, _ any) (any, error) {
		if appCalls != nil {
			*appCalls++
		}
		switch {
		case app == assistantwire.AppNotify && method == assistantwire.NotifyPushReady:
			if pushErr != nil {
				return nil, pushErr
			}
			return assistantwire.NotifyPushReadyResult{Enabled: pushReady}, nil
		case app == assistantwire.AppChannels && method == assistantwire.ChannelsList:
			return testChannelList{Channels: channels}, nil
		default:
			t.Fatalf("unexpected app call %s %s", app, method)
			return nil, nil
		}
	})
}

func TestSnapshotReadsKnownStateWithoutWritesOrDeviceCalls(t *testing.T) {
	base := platformtest.NewBase(t)
	store := base.MemStore()
	if err := store.PutSetting(t.Context(), settings.ProfileKey, testProfile{MachineID: "m1", Launcher: "claude"}); err != nil {
		t.Fatal(err)
	}
	base.SetDevices(assistantwire.Device{ID: "m1", ClaudeVersion: "1.2.3", Reachable: true})
	var appCalls int
	handleReadOnlyApps(t, base, true, nil, []channel.View{{State: channel.StateConnected}}, &appCalls)
	got := snapshot(t.Context(), base)
	want := assistantwire.CapabilityMatrixSnapshot{
		ModelConfigured: true, LauncherInstalled: true, HubOnline: true, PushEnabled: true, ChannelConnected: true,
	}
	if got != want {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
	if appCalls != 2 {
		t.Fatalf("app calls = %d, want 2", appCalls)
	}
	if puts := store.Puts(); puts != 1 {
		t.Fatalf("snapshot changed the store: puts = %d, want only the fixture write", puts)
	}
}

func TestSnapshotUsesExplicitMainModelOverride(t *testing.T) {
	base := platformtest.NewBase(t)
	store := base.MemStore()
	if err := store.PutSetting(t.Context(), settings.ProfileKey, testProfile{MachineID: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(t.Context(), models.ModelRecordKey(models.PurposeMain), models.ModelRecord{
		Binding: assistantwire.ModelBinding{Provider: "launcher.custom"},
	}); err != nil {
		t.Fatal(err)
	}
	base.SetHello(assistantwire.Hello{Models: assistantwire.HubModels{Launchers: map[string][]assistantwire.ConfiguredLauncher{
		"m1": {{Launcher: proto.Launcher{Name: "custom"}}},
	}}})
	base.SetDevices(assistantwire.Device{ID: "m1"})
	handleReadOnlyApps(t, base, false, nil, nil, nil)
	got := snapshot(t.Context(), base)
	if !got.ModelConfigured || !got.LauncherInstalled || got.PushEnabled || got.ChannelConnected {
		t.Fatalf("override snapshot = %+v", got)
	}
}

func TestSnapshotInheritsParentAssistantModelRecord(t *testing.T) {
	parentKey := models.ModelRecordKey(models.ModelCategoryID(models.PurposeMain))
	mainKey := models.ModelRecordKey(models.PurposeMain)

	cases := []struct {
		name              string
		profile           testProfile
		parent            *models.ModelRecord
		main              *models.ModelRecord
		claudeVersion     string
		discovered        map[string][]proto.Launcher
		wantConfigured    bool
		wantLauncherReady bool
	}{
		{
			name:              "inherits provider from parent assistant record",
			profile:           testProfile{MachineID: "m1"},
			parent:            &models.ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.codex"}},
			discovered:        map[string][]proto.Launcher{"m1": {{Name: "codex", Agent: "codex", Source: "zshrc"}}},
			wantConfigured:    true,
			wantLauncherReady: true,
		},
		{
			name:              "sparse assistant.main override keeps inherited parent provider",
			profile:           testProfile{MachineID: "m1"},
			parent:            &models.ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.codex", Model: "gpt-5"}},
			main:              &models.ModelRecord{Binding: assistantwire.ModelBinding{Effort: "high"}},
			discovered:        map[string][]proto.Launcher{"m1": {{Name: "codex", Agent: "codex", Source: "zshrc"}}},
			wantConfigured:    true,
			wantLauncherReady: true,
		},
		{
			name:              "parent assistant provider overrides profile launcher",
			profile:           testProfile{MachineID: "m1", Launcher: "claude"},
			parent:            &models.ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.codex"}},
			claudeVersion:     "1.2.3",
			wantConfigured:    true,
			wantLauncherReady: false,
		},
		{
			name:              "parent assistant model without explicit provider uses default claude",
			profile:           testProfile{MachineID: "m1"},
			parent:            &models.ModelRecord{Binding: assistantwire.ModelBinding{Model: "claude-opus-4"}},
			claudeVersion:     "1.2.3",
			wantConfigured:    true,
			wantLauncherReady: true,
		},
		{
			name:              "empty reset records stay unconfigured",
			profile:           testProfile{MachineID: "m1"},
			parent:            &models.ModelRecord{Revision: 2},
			main:              &models.ModelRecord{Revision: 3},
			claudeVersion:     "1.2.3",
			wantConfigured:    false,
			wantLauncherReady: true,
		},
		{
			name:              "inherited claude-desktop falls back to headless claude",
			profile:           testProfile{MachineID: "m1"},
			parent:            &models.ModelRecord{Binding: assistantwire.ModelBinding{Provider: "launcher.claude-desktop"}},
			claudeVersion:     "1.2.3",
			wantConfigured:    true,
			wantLauncherReady: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := platformtest.NewBase(t)
			store := base.MemStore()
			if err := store.PutSetting(t.Context(), settings.ProfileKey, tc.profile); err != nil {
				t.Fatal(err)
			}
			if tc.parent != nil {
				if err := store.PutSetting(t.Context(), parentKey, *tc.parent); err != nil {
					t.Fatal(err)
				}
			}
			if tc.main != nil {
				if err := store.PutSetting(t.Context(), mainKey, *tc.main); err != nil {
					t.Fatal(err)
				}
			}
			if tc.discovered != nil {
				if err := store.PutSetting(t.Context(), models.LaunchersZshrcKey, tc.discovered); err != nil {
					t.Fatal(err)
				}
			}
			base.SetDevices(assistantwire.Device{ID: "m1", ClaudeVersion: tc.claudeVersion})
			handleReadOnlyApps(t, base, false, nil, nil, nil)

			got := snapshot(t.Context(), base)
			if got.ModelConfigured != tc.wantConfigured || got.LauncherInstalled != tc.wantLauncherReady {
				t.Fatalf("snapshot = %+v, want model_configured=%v launcher_installed=%v", got, tc.wantConfigured, tc.wantLauncherReady)
			}
		})
	}
}

func TestSnapshotChecksNonClaudeLauncherInventory(t *testing.T) {
	mainKey := models.ModelRecordKey(models.PurposeMain)

	cases := []struct {
		name       string
		provider   string
		discovered map[string][]proto.Launcher
		managed    []models.StoredLauncher
		want       bool
	}{
		{
			name:       "node discovered codex on target machine",
			provider:   "launcher.codex",
			discovered: map[string][]proto.Launcher{"m1": {{Name: "codex", Agent: "codex", Source: "zshrc"}}},
			want:       true,
		},
		{
			name:       "node discovered codex only on another machine",
			provider:   "launcher.codex",
			discovered: map[string][]proto.Launcher{"m2": {{Name: "codex", Agent: "codex", Source: "zshrc"}}},
			want:       false,
		},
		{
			name:     "managed provider with default all scope",
			provider: "launcher.gw",
			managed:  []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "gw"}}},
			want:     true,
		},
		{
			name:     "managed provider scoped to target machine",
			provider: "launcher.gw",
			managed:  []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "gw"}, Share: models.ShareSelected, ScopeMachines: []string{"m1"}}},
			want:     true,
		},
		{
			name:     "managed provider scoped to another machine",
			provider: "launcher.gw",
			managed:  []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "gw"}, Share: models.ShareSelected, ScopeMachines: []string{"m2"}}},
			want:     false,
		},
		{
			name:       "managed provider with share none blocks same-name discovered launcher",
			provider:   "launcher.gw",
			managed:    []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "gw"}, Share: models.ShareNone}},
			discovered: map[string][]proto.Launcher{"m1": {{Name: "gw", Source: "zshrc"}}},
			want:       false,
		},
		{
			name:     "managed api-only provider is not a launcher",
			provider: "launcher.api-only",
			managed:  []models.StoredLauncher{{ManagedLauncher: proto.ManagedLauncher{Name: "api-only", Kind: "api"}}},
			want:     false,
		},
		{
			name:       "desktop app discovered launcher is rejected for headless main",
			provider:   "launcher.codex-app",
			discovered: map[string][]proto.Launcher{"m1": {{Name: "codex-app", Agent: "codex", Source: proto.SourceCodexApp}}},
			want:       false,
		},
		{
			name:       "external adapter discovered launcher is rejected",
			provider:   "launcher.ext-custom",
			discovered: map[string][]proto.Launcher{"m1": {{Name: "ext-custom", Source: proto.ExternalLauncherSource}}},
			want:       false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := platformtest.NewBase(t)
			store := base.MemStore()
			if err := store.PutSetting(t.Context(), settings.ProfileKey, testProfile{MachineID: "m1"}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutSetting(t.Context(), mainKey, models.ModelRecord{
				Binding: assistantwire.ModelBinding{Provider: tc.provider},
			}); err != nil {
				t.Fatal(err)
			}
			if tc.discovered != nil {
				if err := store.PutSetting(t.Context(), models.LaunchersZshrcKey, tc.discovered); err != nil {
					t.Fatal(err)
				}
			}
			if tc.managed != nil {
				if err := store.PutSetting(t.Context(), models.LaunchersManagedKey, tc.managed); err != nil {
					t.Fatal(err)
				}
			}
			base.SetDevices(assistantwire.Device{ID: "m1"})
			handleReadOnlyApps(t, base, false, nil, nil, nil)

			got := snapshot(t.Context(), base)
			if !got.ModelConfigured || got.LauncherInstalled != tc.want {
				t.Fatalf("snapshot = %+v, want model_configured=true launcher_installed=%v", got, tc.want)
			}
		})
	}
}

func TestSnapshotReflectsRealPushAvailability(t *testing.T) {
	cases := []struct {
		name      string
		pushReady bool
		pushErr   error
		wantPush  bool
		wantState assistantwire.CapabilityMatrixState
		wantCode  assistantwire.CapabilityMatrixReason
		wantNext  assistantwire.CapabilityMatrixAction
	}{
		{
			name:      "no relay or no token reports push disabled with enable_push guidance",
			pushReady: false,
			wantPush:  false,
			wantState: assistantwire.CapabilityMatrixDegraded,
			wantCode:  assistantwire.CapabilityMatrixPushDisabled,
			wantNext:  assistantwire.CapabilityMatrixEnablePush,
		},
		{
			name:      "reachable push route reports push ok",
			pushReady: true,
			wantPush:  true,
			wantState: assistantwire.CapabilityMatrixOK,
		},
		{
			name:      "push status query failure fails closed to disabled",
			pushErr:   errors.New("unsupported method"),
			wantPush:  false,
			wantState: assistantwire.CapabilityMatrixDegraded,
			wantCode:  assistantwire.CapabilityMatrixPushDisabled,
			wantNext:  assistantwire.CapabilityMatrixEnablePush,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := platformtest.NewBase(t)
			handleReadOnlyApps(t, base, tc.pushReady, tc.pushErr, nil, nil)

			got := snapshot(t.Context(), base)
			if !got.HubOnline || got.PushEnabled != tc.wantPush {
				t.Fatalf("snapshot = %+v, want hub_online=true push_enabled=%v", got, tc.wantPush)
			}
			matrix := capabilitymatrix.Build(got)
			var pushRow assistantwire.CapabilityMatrixEntry
			for _, entry := range matrix.Capabilities {
				if entry.ID == assistantwire.CapabilityMatrixPush {
					pushRow = entry
					break
				}
			}
			if pushRow.State != tc.wantState || pushRow.Code != tc.wantCode || pushRow.Next != tc.wantNext {
				t.Fatalf("push row = %+v, want state=%q code=%q next=%q", pushRow, tc.wantState, tc.wantCode, tc.wantNext)
			}
		})
	}

	t.Run("nil store still reads push status without assuming enabled", func(t *testing.T) {
		base := platformtest.NewBase(t)
		handleReadOnlyApps(t, base, false, nil, nil, nil)
		got := snapshot(t.Context(), nilStoreHost{Host: base})
		if !got.HubOnline || got.PushEnabled || got.ModelConfigured || got.LauncherInstalled {
			t.Fatalf("nil store snapshot = %+v", got)
		}
	})
}

type nilStoreHost struct {
	Host
}

func (nilStoreHost) Store() platform.Store { return nil }
