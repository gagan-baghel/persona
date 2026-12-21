package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A directory read during a hub outage must not stop a later read from seeing the still-connected runtime.
func TestModelRunViewAfterHubReconnect(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := t.Context()
	f.devices = []assistantwire.Device{}
	_ = s.ZshrcLaunchers(ctx, true)

	f.devices = []assistantwire.Device{{ID: "server", Online: true}}
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, ModelRun: true}},
	}
	binding := assistantwire.ModelBinding{Provider: "launcher.agy"}
	if cfg, err := s.ApiConfig(ctx, binding); err != nil || cfg.RunLauncher != "agy" || cfg.ViaMachine != "server" {
		t.Fatalf("resolved after reconnect: %+v, %v", cfg, err)
	}
	var saved map[string][]proto.Launcher
	if found, err := s.host.Store().Setting(ctx, LaunchersZshrcKey, &saved); err != nil || !found || len(saved["server"]) != 1 ||
		!saved["server"][0].ModelRun || !saved["server"][0].BuiltinCompanion {
		t.Fatalf("saved launcher snapshot = %+v, %v", saved, err)
	}
}

func TestModelRunViewRefreshesWarmSnapshotAfterReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, _ := modelServiceL3(t)
		ctx := t.Context()
		f.zshrc = map[string][]proto.Launcher{"server": {}}
		_ = s.ZshrcLaunchers(ctx, true)
		f.zshrc["server"] = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true}}

		s.RefreshLaunchersAfterReconnect(ctx)
		synctest.Wait()
		if cfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.agy"}); err != nil || cfg.RunLauncher != "agy" {
			t.Fatalf("resolved after refreshing the warm snapshot: %+v, %v", cfg, err)
		}
	})
}

func TestModelRunViewLeavesColdSnapshotForFirstReadAfterReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, _ := modelServiceL3(t)
		ctx := t.Context()
		f.zshrc = map[string][]proto.Launcher{"server": {}}

		s.RefreshLaunchersAfterReconnect(ctx)
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, ""); got != 0 {
			t.Fatalf("launcher list calls on cold reconnect = %d, want 0", got)
		}
		f.zshrc["server"] = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true}}
		if cfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.agy"}); err != nil || cfg.RunLauncher != "agy" {
			t.Fatalf("resolved on the first read after reconnect: %+v, %v", cfg, err)
		}
		if got := countLauncherListRPCsL2(f, "server"); got != 1 {
			t.Fatalf("launcher list calls after the first read = %d, want 1", got)
		}
	})
}

func TestModelRunKnownLauncherMissingFromInventory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, _ := modelServiceL3(t)
		ctx := t.Context()
		devices := f.DeviceList(ctx)
		f.zshrc = map[string][]proto.Launcher{
			"server": {{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, ModelRun: true}},
		}
		_ = s.ZshrcLaunchers(ctx, true)
		synctest.Wait()
		before := countLauncherListRPCsL2(f, "")
		now := time.Now()
		s.models.launcherRecoveryNow = func() time.Time { return now }

		f.devices = []assistantwire.Device{}
		binding := assistantwire.ModelBinding{Provider: "launcher.agy"}
		_, err := s.ApiConfig(ctx, binding)
		var msg *i18n.Message
		if !errors.As(err, &msg) || msg.Key != "assistant-models.err_run_unavailable" || msg.Args["launcher"] != "agy" {
			t.Fatalf("missing machine: got %v, want err_run_unavailable naming agy", err)
		}
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, "") - before; got != 0 {
			t.Fatalf("launcher list refreshes with an empty inventory = %d, want 0", got)
		}

		// Restoring the machine exposes the warm snapshot again, so probe the recovery path directly.
		f.devices = devices
		now = now.Add(29 * time.Minute)
		s.refreshModelRunLauncher(ctx, "server", "agy", false)
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, "server") - before; got != 0 {
			t.Fatalf("launcher list refreshes during cooldown = %d, want 0", got)
		}
		now = now.Add(2 * time.Minute)
		s.refreshModelRunLauncher(ctx, "server", "agy", false)
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, "server") - before; got != 1 {
			t.Fatalf("launcher list refreshes after cooldown = %d, want 1", got)
		}
		if cfg, err := s.ApiConfig(ctx, binding); err != nil || cfg.RunLauncher != "agy" || cfg.ViaMachine != "server" {
			t.Fatalf("resolved after the machine returned: %+v, %v", cfg, err)
		}
	})
}

func TestModelRunLauncherKnownOnlyOnAnotherMachine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, st := modelServiceL3(t)
		ctx := t.Context()
		discovered := map[string][]proto.Launcher{
			"away": {{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true}},
			"server": {
				{Name: "other-account", Agent: "agy", Source: "agy"},
				{Name: "remote-pane", Agent: "agy", Source: "agy", ModelRun: true, RemoteAgent: true},
				{Name: "other-runtime", Agent: "agy", Source: "paseo", ModelRun: true},
				{Name: "unsupported-cli", Agent: "cursor", Source: "path"},
				{Name: "deleted", Agent: "agy", Source: "agy", BuiltinCompanion: true},
			},
		}
		if err := st.PutSetting(ctx, LaunchersZshrcKey, discovered); err != nil {
			t.Fatal(err)
		}
		f.zshrc = map[string][]proto.Launcher{"server": discovered["server"][:4]}
		_ = s.ZshrcLaunchers(ctx, true)
		assertNotCallable := func(names ...string) {
			t.Helper()
			for _, name := range names {
				_, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: LauncherProvider(name)})
				var msg *i18n.Message
				if !errors.As(err, &msg) || msg.Key != "assistant-models.err_not_callable" {
					t.Errorf("%s: got %v, want err_not_callable", name, err)
				}
			}
		}
		synctest.Wait()
		before := countLauncherListRPCsL2(f, "server")
		assertNotCallable("other-account", "remote-pane", "other-runtime", "unsupported-cli")
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, "server") - before; got != 0 {
			t.Errorf("launcher list refreshes after definitive refusal = %d, want 0", got)
		}
		f.zshrc["server"] = append(slices.Clone(f.zshrc["server"]), discovered["away"][0])
		assertNotCallable("agy")
		synctest.Wait()
		if got := countLauncherListRPCsL2(f, "server") - before; got != 1 {
			t.Fatalf("launcher list refreshes for a launcher known only on another machine = %d, want 1", got)
		}
		binding := assistantwire.ModelBinding{Provider: "launcher.agy"}
		if cfg, err := s.ApiConfig(ctx, binding); err != nil || cfg.RunLauncher != "agy" {
			t.Fatalf("resolved after background refresh: %+v, %v", cfg, err)
		}
		assertNotCallable("deleted", "never-listed")
		synctest.Wait()
	})
}

func TestModelRunUnlistedLauncherRefreshIsRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, _ := modelServiceL3(t)
		ctx := t.Context()
		f.zshrc = map[string][]proto.Launcher{"server": {}}
		_ = s.ZshrcLaunchers(ctx, true)
		synctest.Wait()
		before := countLauncherListRPCsL2(f, "server")
		now := time.Now()
		s.models.launcherRecoveryNow = func() time.Time { return now }
		binding := assistantwire.ModelBinding{Provider: "launcher.agy"}
		checkUnlisted := func(wantRefreshes int) {
			t.Helper()
			_, err := s.ApiConfig(ctx, binding)
			var msg *i18n.Message
			if !errors.As(err, &msg) || msg.Key != "assistant-models.err_not_callable" {
				t.Fatalf("unlisted launcher: got %v, want err_not_callable", err)
			}
			synctest.Wait()
			if got := countLauncherListRPCsL2(f, "server") - before; got != wantRefreshes {
				t.Fatalf("launcher list refreshes = %d, want %d", got, wantRefreshes)
			}
		}

		checkUnlisted(1)
		f.zshrc["server"] = []proto.Launcher{{Name: "agy", Agent: "agy", Source: "agy", BuiltinCompanion: true, ModelRun: true}}
		now = now.Add(29 * time.Minute)
		checkUnlisted(1)
		now = now.Add(time.Minute)
		checkUnlisted(2)
		if cfg, err := s.ApiConfig(ctx, binding); err != nil || cfg.RunLauncher != "agy" || cfg.ViaMachine != "server" {
			t.Fatalf("resolved after launcher returned: %+v, %v", cfg, err)
		}
	})
}

func TestModelRunUnknownModelRefreshIsRateLimited(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, f, _ := modelServiceL3(t)
		now := time.Now()
		s.models.launcherRecoveryNow = func() time.Time { return now }
		f.sessions["another"] = nil
		cfg := ai.Config{ViaMachine: "server", RunLauncher: "agy"}
		cause := &rpc.Error{Message: "model.run: Unknown model ID: retired-model"}
		fail := func(cfg ai.Config) {
			err := s.ModelRunErr(t.Context(), cfg, cause)
			want := i18n.T(f.Lang(t.Context()), "assistant-models.err_run_unavailable", i18n.Args{"launcher": cfg.RunLauncher})
			if !errors.Is(err, cause) || !strings.Contains(err.Error(), cause.Error()) || !strings.Contains(err.Error(), want) {
				t.Errorf("unknown model: got %v, want %q and the original cause", err, want)
			}
		}
		count := func(want int) {
			t.Helper()
			synctest.Wait()
			var n int
			for _, call := range f.calls {
				if call.Method == assistantwire.DeviceLaunchersModels {
					n++
					if !strings.Contains(string(call.Params), `"refresh":true`) {
						t.Errorf("model refresh did not bypass the catalog cache: %s", call.Params)
					}
				}
			}
			if n != want {
				t.Fatalf("model catalog calls = %d, want %d", n, want)
			}
		}
		for range 5 {
			go fail(cfg)
		}
		count(1)
		now = now.Add(29 * time.Minute)
		fail(cfg)
		count(1)
		other := cfg
		other.ViaMachine = "another"
		fail(other)
		count(2)
		now = now.Add(time.Minute)
		fail(cfg)
		count(3)
	})
}

// modelRunErrHub counts the machine-list reads made with an expired context. The root's wrapper counted the hub's
// devices.list calls, which every root reader of the machine list ends in; on the host those readers are Device,
// Devices, MachineByName and a devices.list Call, so each counts.
type modelRunErrHub struct {
	*serviceHost
	expiredDeviceCalls atomic.Int32
}

// expired counts a read made with an expired context.
func (h *modelRunErrHub) expired(ctx context.Context) bool {
	if ctx.Err() == nil {
		return false
	}
	h.expiredDeviceCalls.Add(1)
	return true
}

func (h *modelRunErrHub) Device(ctx context.Context, id string) (assistantwire.Device, bool) {
	if h.expired(ctx) {
		return assistantwire.Device{}, false
	}
	return h.serviceHost.Device(ctx, id)
}

func (h *modelRunErrHub) DeviceList(ctx context.Context) []assistantwire.Device {
	if h.expired(ctx) {
		return nil
	}
	return h.serviceHost.DeviceList(ctx)
}

func (h *modelRunErrHub) MachineByName(ctx context.Context, id string) (assistantwire.Device, bool) {
	if h.expired(ctx) {
		return assistantwire.Device{}, false
	}
	return h.serviceHost.MachineByName(ctx, id)
}

func (h *modelRunErrHub) Call(ctx context.Context, device, method string, params, out any) error {
	if device == assistantwire.DeviceAll && method == assistantwire.DeviceDevicesList && h.expired(ctx) {
		return ctx.Err()
	}
	return h.serviceHost.Call(ctx, device, method, params, out)
}

// Formatting a model run failure must not make another RPC with the context whose expiry caused that failure.
func TestModelRunErrorDoesNotReuseExpiredContextForDeviceName(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	f.devices = []assistantwire.Device{{ID: "server", Name: "Build machine"}}
	hub := &modelRunErrHub{serviceHost: f}
	s.host = hub
	config := ai.Config{ViaMachine: "server", RunLauncher: "claude"}

	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	err := s.ModelRunErr(ctx, config, context.DeadlineExceeded)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout identity was lost: %v", err)
	}
	want := i18n.T(s.host.Lang(context.Background()), "assistant-models.err_run_timeout", i18n.Args{"name": "server", "launcher": "claude"})
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("timeout %q does not contain %q", err, want)
	}
	if got := hub.expiredDeviceCalls.Load(); got != 0 {
		t.Errorf("expired context made %d devices.list calls", got)
	}

	err = s.ModelRunErr(context.Background(), config, context.DeadlineExceeded)
	want = i18n.T(s.host.Lang(context.Background()), "assistant-models.err_run_timeout", i18n.Args{"name": "Build machine", "launcher": "claude"})
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("live context did not use the display name: %q does not contain %q", err, want)
	}
}

// An unconfigured API purpose uses the neutral no-model explanation (listing Claude Code, Codex, and Antigravity
// launchers as explicit choices alongside keyed API connections) in each language, even when Codex is installed.
func TestCodexOnlyAPIPurposeStatusExplainsTheLimitation(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex", Agent: "codex", API: "responses"}})
	for _, lang := range []i18n.Lang{i18n.Default, i18n.En, i18n.Lang("ja")} {
		ctx := i18n.With(context.Background(), lang)
		p, err := s.ModelPurpose(ctx, "inbox.judge", s.ModelProviders(ctx))
		if err != nil {
			t.Fatal(err)
		}
		want := Mc(lang, ModelNoAPIStatus)
		if p.Status != want || !strings.Contains(p.Status, "Codex") || !strings.Contains(p.Status, "Claude Code") || !strings.Contains(p.Status, "Antigravity") {
			t.Errorf("%s: status %q, want %q naming Claude Code, Codex, and Antigravity", lang, p.Status, want)
		}
	}
}

// noAPIStatus does not trigger an online node refresh.
func TestNoAPIStatusUsesStoredNodeLauncherSnapshot(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	if err := s.host.Store().PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"server": {{Name: "cx", Source: "zshrc", Agent: "codex"}},
	}); err != nil {
		t.Fatal(err)
	}
	before := len(f.calls)
	if got := s.NoAPIStatus(ctx); got != ModelNoAPIStatus {
		t.Fatalf("status key %q, want %q", got, ModelNoAPIStatus)
	}
	for _, call := range f.calls[before:] {
		if call.Method == assistantwire.DeviceLaunchersList {
			t.Fatalf("status selection refreshed launchers on %s", call.Device)
		}
	}
}

// An install without Codex gets the same no-model explanation naming all supported launcher choices.
func TestNoAPIStatusDoesNotBlameCodexWithoutIt(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	for _, lang := range []i18n.Lang{i18n.Default, i18n.En, i18n.Lang("ja")} {
		ctx := i18n.With(context.Background(), lang)
		p, err := s.ModelPurpose(ctx, "inbox.judge", s.ModelProviders(ctx))
		if err != nil {
			t.Fatal(err)
		}
		if want := Mc(lang, ModelNoAPIStatus); p.Status != want {
			t.Errorf("%s: status %q, want %q", lang, p.Status, want)
		}
	}
}

// Codex-only efforts (#12043 P2): saving and running minimal and ultra on an API purpose is allowed for Codex
// launchers (managed and shell), while remaining rejected for Claude, Antigravity, and direct HTTP API providers.
func TestAPIPurposeCodexEffortsValidationAndRun(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	ctx := context.Background()
	devs := &runDevsL3{}
	s.host.(*serviceHost).devs = devs

	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx", Agent: "codex", API: "responses"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx-msg-unkeyed", Agent: "codex"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx-msg-explicit", Agent: "codex", API: "messages"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx-msg-keyed", Agent: "codex", API: "messages", BaseURL: "https://api.example.com", Model: "m-1"}, KeySealed: "sealed"},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti", Agent: "agy", API: "responses"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "direct", Kind: "api", API: "responses", BaseURL: "https://api.example.com", Model: "m-1"}, KeySealed: "sealed"},
	)
	if err := s.host.Store().PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"server": {
			{Name: "codex", Source: "zshrc", Agent: "codex"},
			{Name: "agy", Source: "zshrc", Agent: "agy"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Both managed and shell Codex launchers accept and forward minimal and ultra.
	for _, launcher := range []string{"cx", "codex"} {
		for _, effort := range []string{"minimal", "ultra"} {
			cur := purposeOf(t, s, "kb")
			body := fmt.Sprintf(`{"revision":%d,"provider":"launcher.%s","model":"gpt-6.1-terra","effort":%q}`, cur.Revision, launcher, effort)
			if r := modelRequest(s, http.MethodPatch, "kb", body); r.Code != http.StatusOK {
				t.Fatalf("PATCH %s effort=%s: %d %s", launcher, effort, r.Code, r.Body.String())
			}
			before := len(devs.saw)
			text, err := s.PurposeModel("kb").Complete(ctx, "sys", "hello-"+effort, 64)
			if err != nil || text != "answer to hello-"+effort || len(devs.saw) != before+1 {
				t.Fatalf("Complete %s effort=%s: %q %v", launcher, effort, text, err)
			}
			got := devs.saw[len(devs.saw)-1]
			if got.Launcher != launcher || got.Effort != effort {
				t.Fatalf("model.run params for %s effort=%s: %+v", launcher, effort, got)
			}
		}
	}

	// Managed Messages-backed Codex launchers (both unkeyed and keyed), Claude, Antigravity (managed and shell), and
	// direct HTTP API providers reject minimal and ultra.
	for _, provider := range []string{"launcher.cx-msg-unkeyed", "launcher.cx-msg-explicit", "launcher.cx-msg-keyed", "launcher.claude", "launcher.anti", "launcher.agy", "launcher.direct"} {
		for _, effort := range []string{"minimal", "ultra"} {
			cur := purposeOf(t, s, "kb")
			body := fmt.Sprintf(`{"revision":%d,"provider":%q,"effort":%q}`, cur.Revision, provider, effort)
			if r := modelRequest(s, http.MethodPatch, "kb", body); r.Code != http.StatusBadRequest {
				t.Fatalf("PATCH %s effort=%s unexpectedly succeeded: %d %s", provider, effort, r.Code, r.Body.String())
			}
		}
	}

	// Regression test (#12043 review 5996865114 P1): an existing stored Claude or Antigravity configuration carrying
	// Codex-only effort (minimal or ultra) must NOT forward that effort to model.run; it omits Effort so the launcher
	// uses its own default rather than failing with "unknown effort level" on the node.
	for _, tc := range []struct {
		launcher string
		effort   string
	}{
		{"claude", "ultra"},
		{"claude", "minimal"},
		{"anti", "ultra"},
		{"agy", "minimal"},
	} {
		before := len(devs.saw)
		cfg := ai.Config{RunLauncher: tc.launcher, ViaMachine: "server", ReasoningEffort: tc.effort}
		if _, err := s.RunClient(cfg).Complete(ctx, "sys", "legacy-"+tc.launcher+"-"+tc.effort, 64); err != nil {
			t.Fatalf("runClient(%s, %s): %v", tc.launcher, tc.effort, err)
		}
		if len(devs.saw) != before+1 {
			t.Fatalf("expected 1 model.run call for %s, got %d", tc.launcher, len(devs.saw)-before)
		}
		if got := devs.saw[len(devs.saw)-1]; got.Effort != "" {
			t.Fatalf("model.run forwarded Codex-only effort %q to non-Codex launcher %q: %+v", tc.effort, tc.launcher, got)
		}
	}

	// ModelProvider exposes Source so Web/clients can distinguish Persona-managed empty-API Messages launchers from
	// shell/PATH launchers without inferring from HasKey (#12120 P2).
	providers := s.ModelProviders(ctx)
	checkSource := func(id, want string) {
		t.Helper()
		i := slices.IndexFunc(providers, func(p ModelProvider) bool { return p.ID == id })
		if i < 0 || providers[i].Source != want {
			t.Fatalf("provider %s source = %q (idx=%d), want %q", id, func() string {
				if i < 0 {
					return ""
				}
				return providers[i].Source
			}(), i, want)
		}
	}
	checkSource("launcher.cx-msg-unkeyed", "persona")
	checkSource("launcher.codex", "zshrc")

	// Machine-specific agent resolution (#12120 P2 comment 4647228894): when equally named shell launchers back
	// different agents on different machines, effort validation must follow the actual run machine (main chat machine),
	// not the cross-machine first-merged ModelProvider.Agent.
	t.Run("multi-machine same launcher name different agents", func(t *testing.T) {
		ms, mf, _ := modelServiceL3(t)
		mDevs := &runDevsL3{}
		ms.host.(*serviceHost).devs = mDevs
		byMachine := map[string][]proto.Launcher{
			"a-box": {
				{Name: "dual", Source: "zshrc", Agent: "claude"},
				{Name: "dual-rev", Source: "zshrc", Agent: "codex"},
			},
			"server": {
				{Name: "dual", Source: "zshrc", Agent: "codex"},
				{Name: "dual-rev", Source: "zshrc", Agent: "claude"},
			},
		}
		mf.devices = []assistantwire.Device{{ID: "a-box", Name: "a-box", Online: true}, {ID: "server", Name: "server", Online: true}}
		mf.sessions["a-box"] = nil
		mf.hello.Assistant.Machines = []string{"a-box", "server"}
		mf.hello.Assistant.MachineID = "server"
		mf.answerNode(assistantwire.DeviceLaunchersList, func(device string, _ json.RawMessage) (any, error) {
			return map[string]any{"launchers": byMachine[device]}, nil
		})

		// "dual" is Claude on earlier machine a-box, but Codex on main chat machine server -> minimal & ultra accepted.
		for _, effort := range []string{"minimal", "ultra"} {
			cur := purposeOf(t, ms, "kb")
			body := fmt.Sprintf(`{"revision":%d,"provider":"launcher.dual","effort":%q}`, cur.Revision, effort)
			if r := modelRequest(ms, http.MethodPatch, "kb", body); r.Code != http.StatusOK {
				t.Fatalf("PATCH dual (Codex on main machine server) effort=%s: %d %s", effort, r.Code, r.Body.String())
			}
		}
		// "dual-rev" is Codex on earlier machine a-box, but Claude on main chat machine server -> minimal & ultra rejected.
		for _, effort := range []string{"minimal", "ultra"} {
			cur := purposeOf(t, ms, "kb")
			body := fmt.Sprintf(`{"revision":%d,"provider":"launcher.dual-rev","effort":%q}`, cur.Revision, effort)
			if r := modelRequest(ms, http.MethodPatch, "kb", body); r.Code != http.StatusBadRequest {
				t.Fatalf("PATCH dual-rev (Claude on main machine server) effort=%s unexpectedly succeeded: %d %s", effort, r.Code, r.Body.String())
			}
		}
	})
}

func TestModelRunDisableThinkingAndOffEffortForAgy(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	devs := &runDevsL3{}
	s.host.(*serviceHost).devs = devs

	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "anti", Agent: "agy", API: "responses",
			Models: []proto.ProviderModel{
				{ID: "gemini-2.5-flash-lite", NoEffort: true},
				{ID: "gemini-pro-no-low", Efforts: []string{"medium", "high"}},
				{ID: "gemini-4-hydrogen", Efforts: []string{"low", "medium", "high"}},
			},
		}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti-high", Agent: "agy", API: "responses", Model: "gemini-4-hydrogen-high"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti-low", Agent: "agy", API: "responses", Model: "gemini-4-hydrogen-low"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti-orch", Agent: "agy", API: "responses", Model: "gemini-pro-orchestrator"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "anti-override", Agent: "agy", API: "responses", Model: "gemini-4-hydrogen"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx", Agent: "codex", API: "responses"}},
	)
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {
			{Launcher: proto.Launcher{Name: "cfg-agy-high", Agent: "agy", Model: "gemini-4-hydrogen-high"}, AgentType: "agy"},
			{Launcher: proto.Launcher{Name: "cfg-agy-orch", Agent: "agy", Model: "gemini-pro-orchestrator-neon"}, AgentType: "agy"},
			{Launcher: proto.Launcher{Name: "anti-override", Agent: "agy", Model: "gemini-4-hydrogen-high"}, AgentType: "agy"},
		},
	}
	s.CacheLauncherModelRows(ctx, "server", "agy", []proto.AgentModel{
		{ID: "gemini-catalog-no-low", Efforts: []string{"medium", "high"}},
		{ID: "gemini-catalog-orch", Orchestrator: &proto.OrchestratorSpec{DefaultPlanner: "gemini-4-neon-high"}},
		{ID: "gemini-catalog-ok", Efforts: []string{"low", "medium", "high"}},
	})
	f.answerNode(assistantwire.DeviceLaunchersList, func(device string, _ json.RawMessage) (any, error) {
		if device != "server" {
			return map[string]any{"launchers": []proto.Launcher{}}, nil
		}
		return map[string]any{"launchers": []proto.Launcher{
			{Name: "agy", Source: "agy", Agent: "agy", Model: "gemini-4-hydrogen-high", BuiltinCompanion: true},
			{Name: "custom-agy", Source: "zshrc", Agent: "agy"},
			{Name: "zshrc-agy-high", Source: "zshrc", Agent: "agy", Model: "gemini-4-hydrogen-high"},
			{Name: "zshrc-agy-orch", Source: "zshrc", Agent: "agy", Model: "gemini-pro-orchestrator"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
		}}, nil
	})
	if err := s.host.Store().PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"server": {
			{Name: "agy", Source: "agy", Agent: "agy", Model: "gemini-4-hydrogen-high", BuiltinCompanion: true},
			{Name: "custom-agy", Source: "zshrc", Agent: "agy"},
			{Name: "zshrc-agy-high", Source: "zshrc", Agent: "agy", Model: "gemini-4-hydrogen-high"},
			{Name: "zshrc-agy-orch", Source: "zshrc", Agent: "agy", Model: "gemini-pro-orchestrator"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name            string
		cfg             ai.Config
		disableThinking bool
		wantEffort      string
		wantOptional    bool
	}{
		{
			name:            "builtin agy DisableThinking with empty effort maps to optional low (ignores runtime settings.json default)",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "builtin agy DisableThinking overrides inherited high effort",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", ReasoningEffort: "high"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "managed agy DisableThinking overrides inherited high effort",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti", Model: "gemini-4-hydrogen", ReasoningEffort: "high"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "custom zshrc agy DisableThinking maps to optional low",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "custom-agy"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:         "builtin agy effort off maps to optional low",
			cfg:          ai.Config{ViaMachine: "server", RunLauncher: "agy", ReasoningEffort: "off"},
			wantEffort:   "low",
			wantOptional: true,
		},
		{
			name:         "builtin agy effort OFF case-insensitive maps to optional low",
			cfg:          ai.Config{ViaMachine: "server", RunLauncher: "agy", ReasoningEffort: " OFF "},
			wantEffort:   "low",
			wantOptional: true,
		},
		{
			name:         "builtin agy effort none maps to optional low",
			cfg:          ai.Config{ViaMachine: "server", RunLauncher: "agy", ReasoningEffort: "none"},
			wantEffort:   "low",
			wantOptional: true,
		},
		{
			name:         "managed agy effort None case-insensitive maps to optional low",
			cfg:          ai.Config{ViaMachine: "server", RunLauncher: "anti", ReasoningEffort: "None"},
			wantEffort:   "low",
			wantOptional: true,
		},
		{
			name:       "builtin agy preserves explicit high effort (non-optional) when DisableThinking is false",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen", ReasoningEffort: "high"},
			wantEffort: "high",
		},
		{
			name:       "builtin agy preserves explicit low effort (non-optional) when DisableThinking is false",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen", ReasoningEffort: "low"},
			wantEffort: "low",
		},
		{
			name:       "builtin agy keeps empty effort when DisableThinking is false and effort is empty",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "agy"},
			wantEffort: "",
		},
		{
			name:            "agy model with conflicting -high suffix omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-high", ReasoningEffort: "high"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "agy model with conflicting -medium suffix omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-medium"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "agy model with conflicting -xhigh suffix omits effort on off",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-xhigh", ReasoningEffort: "off"},
			wantEffort: "",
		},
		{
			name:       "agy model with conflicting -max[1m] suffix omits effort on none",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-max[1m]", ReasoningEffort: "none"},
			wantEffort: "",
		},
		{
			name:            "agy model with matching -low suffix maps to optional low without conflict",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-low"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:         "agy model with matching -low[1m] suffix maps to optional low on off",
			cfg:          ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-4-hydrogen-low[1m]", ReasoningEffort: "off"},
			wantEffort:   "low",
			wantOptional: true,
		},
		{
			name:            "managed agy catalog NoEffort model omits low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti", Model: "gemini-2.5-flash-lite"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "managed agy catalog Efforts without low omits low on off",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "anti", Model: "gemini-pro-no-low", ReasoningEffort: "off"},
			wantEffort: "",
		},
		{
			name:            "cached launcher catalog Efforts without low omits low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-catalog-no-low"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "cached launcher catalog Orchestrator spec omits low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-catalog-orch"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "cached launcher catalog with low allows optional low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-catalog-ok"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "managed agy with conflicting default model suffix omits effort when c.Model is empty",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti-high"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "managed agy with conflicting default model suffix omits effort on off",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "anti-high", ReasoningEffort: "off"},
			wantEffort: "",
		},
		{
			name:            "managed agy explicit unsuffixed model override allows optional low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti-high", Model: "gemini-4-hydrogen"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "managed agy with matching -low default model maps to optional low on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti-low"},
			disableThinking: true,
			wantEffort:      "low",
			wantOptional:    true,
		},
		{
			name:            "configuredLauncher default -high model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "cfg-agy-high"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "configuredLauncher default Orchestrator model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "cfg-agy-orch"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "configuredLauncher default model takes precedence over storedLauncher",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti-override"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "zshrc shell agy default -high model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "zshrc-agy-high"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "zshrc shell agy default Orchestrator model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "zshrc-agy-orch"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "agy orchestrator model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", Model: "gemini-pro-orchestrator"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "managed agy orchestrator default model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "anti-orch"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:            "agy orchestrator planner/executor with empty model omits effort on DisableThinking",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "agy", OrchestratorPlanner: "gemini-4-neon-xhigh"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "claude off stays empty",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "claude", ReasoningEffort: "off"},
			wantEffort: "",
		},
		{
			name:            "claude DisableThinking with empty effort stays empty",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "claude"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "claude explicit high stays high",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "claude", ReasoningEffort: "high"},
			wantEffort: "high",
		},
		{
			name:       "codex off stays empty",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "codex", ReasoningEffort: "off"},
			wantEffort: "",
		},
		{
			name:            "codex DisableThinking with empty effort stays empty",
			cfg:             ai.Config{ViaMachine: "server", RunLauncher: "codex"},
			disableThinking: true,
			wantEffort:      "",
		},
		{
			name:       "codex minimal stays minimal",
			cfg:        ai.Config{ViaMachine: "server", RunLauncher: "cx", ReasoningEffort: "minimal"},
			wantEffort: "minimal",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(devs.saw)
			_, err := s.RunClient(tc.cfg).Chat(ctx, ai.Request{
				Messages:        []ai.Message{{Role: ai.RoleUser, Content: "ping"}},
				DisableThinking: tc.disableThinking,
			})
			if err != nil {
				t.Fatalf("Chat failed: %v", err)
			}
			if len(devs.saw) != before+1 {
				t.Fatalf("expected 1 model.run call, got %d", len(devs.saw)-before)
			}
			got := devs.saw[len(devs.saw)-1]
			if got.Effort != tc.wantEffort || got.EffortOptional != tc.wantOptional {
				t.Fatalf("model.run Effort=%q Optional=%v, want Effort=%q Optional=%v (params=%+v)",
					got.Effort, got.EffortOptional, tc.wantEffort, tc.wantOptional, got)
			}
		})
	}

	// End-to-end purpose resolution: kb set to launcher.agy with effort=high;
	// kb.compress keeps "high" (non-optional), assistant.title (DisableThinking: true) overrides to optional "low",
	// and inbox.triage (default effort="off") maps to optional "low".
	t.Run("end-to-end purposes on launcher.agy", func(t *testing.T) {
		curKB := purposeOf(t, s, "kb")
		if r := modelRequest(s, http.MethodPatch, "kb", fmt.Sprintf(`{"revision":%d,"provider":"launcher.agy","effort":"high"}`, curKB.Revision)); r.Code != http.StatusOK {
			t.Fatalf("PATCH kb: %d %s", r.Code, r.Body.String())
		}
		before := len(devs.saw)
		if _, err := s.PurposeModel("kb.compress").Complete(ctx, "sys", "compress", 64); err != nil {
			t.Fatalf("kb.compress: %v", err)
		}
		if got := devs.saw[before]; got.Effort != "high" || got.EffortOptional {
			t.Fatalf("kb.compress Effort=%q Optional=%v, want high/false", got.Effort, got.EffortOptional)
		}

		before = len(devs.saw)
		if _, err := s.PurposeModel("assistant.title").Chat(ctx, ai.Request{
			Messages:        []ai.Message{{Role: ai.RoleUser, Content: "name this chat"}},
			DisableThinking: true,
		}); err != nil {
			t.Fatalf("assistant.title: %v", err)
		}
		if got := devs.saw[before]; got.Effort != "low" || !got.EffortOptional {
			t.Fatalf("assistant.title Effort=%q Optional=%v, want low/true", got.Effort, got.EffortOptional)
		}

		curTriage := purposeOf(t, s, "inbox.triage")
		if r := modelRequest(s, http.MethodPatch, "inbox.triage", fmt.Sprintf(`{"revision":%d,"provider":"launcher.agy"}`, curTriage.Revision)); r.Code != http.StatusOK {
			t.Fatalf("PATCH inbox.triage: %d %s", r.Code, r.Body.String())
		}
		before = len(devs.saw)
		if _, err := s.PurposeModel("inbox.judge").Complete(ctx, "", "judge", 32); err != nil {
			t.Fatalf("inbox.judge: %v", err)
		}
		if got := devs.saw[before]; got.Effort != "low" || !got.EffortOptional {
			t.Fatalf("inbox.judge Effort=%q Optional=%v, want low/true", got.Effort, got.EffortOptional)
		}
	})
}

type scriptedRunDevs struct {
	viaDevs
	answers []proto.ModelRunAnswer
	calls   int
}

func (d *scriptedRunDevs) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	if method != proto.MethodModelRun || id != "server" {
		return nil, fmt.Errorf("unexpected %s on %s", method, id)
	}
	idx := d.calls
	d.calls++
	if idx >= len(d.answers) {
		return nil, fmt.Errorf("unexpected extra model.run call #%d", idx+1)
	}
	return json.Marshal(d.answers[idx])
}

func TestModelRunPropagatesTruncatedRefusedEmptyAndCLIErrors(t *testing.T) {
	s, _, _ := modelServiceL3(t)
	ctx := context.Background()
	cfg := ai.Config{ViaMachine: "server", RunLauncher: "agy"}

	t.Run("truncated retries JSONRequest and succeeds on second attempt", func(t *testing.T) {
		devs := &scriptedRunDevs{
			answers: []proto.ModelRunAnswer{
				{Text: `{"ok":`, Model: "m-run", Truncated: true, Usage: ai.Usage{InputTokens: 10, OutputTokens: 5}},
				{Text: `{"ok":true}`, Model: "m-run", Usage: ai.Usage{InputTokens: 10, OutputTokens: 8}},
			},
		}
		s.host.(*serviceHost).devs = devs
		var out struct {
			OK bool `json:"ok"`
		}
		if err := s.RunClient(cfg).JSONRequest(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}}, &out); err != nil {
			t.Fatalf("JSONRequest failed: %v", err)
		}
		if !out.OK || devs.calls != 2 {
			t.Fatalf("got out=%+v calls=%d, want ok=true calls=2", out, devs.calls)
		}
	})

	t.Run("repeated truncation returns ai.ErrTruncated", func(t *testing.T) {
		devs := &scriptedRunDevs{
			answers: []proto.ModelRunAnswer{
				{Text: `{"half":`, Model: "m-run", Truncated: true},
				{Text: `{"still_half":`, Model: "m-run", Truncated: true},
			},
		}
		s.host.(*serviceHost).devs = devs
		var out map[string]any
		err := s.RunClient(cfg).JSONRequest(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}}, &out)
		if !errors.Is(err, ai.ErrTruncated) || devs.calls != 2 {
			t.Fatalf("got err=%v calls=%d, want ErrTruncated after 2 calls", err, devs.calls)
		}
	})

	t.Run("refused returns ai.RefusalError wrapping ai.ErrRefused without retrying", func(t *testing.T) {
		devs := &scriptedRunDevs{
			answers: []proto.ModelRunAnswer{
				{Text: "", Model: "m-run", Refused: true, Usage: ai.Usage{InputTokens: 9, OutputTokens: 1}},
			},
		}
		s.host.(*serviceHost).devs = devs
		var out map[string]any
		err := s.RunClient(cfg).JSONRequest(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}}, &out)
		var ref *ai.RefusalError
		if !errors.Is(err, ai.ErrRefused) || !errors.As(err, &ref) || ref.StopReason != "refusal" || devs.calls != 1 {
			t.Fatalf("got err=%v calls=%d, want RefusalError(refusal) after 1 call", err, devs.calls)
		}
	})

	t.Run("empty non-truncated answer fails instead of returning ok", func(t *testing.T) {
		devs := &scriptedRunDevs{
			answers: []proto.ModelRunAnswer{
				{Text: "   \n\t ", Model: "m-run"},
			},
		}
		s.host.(*serviceHost).devs = devs
		_, err := s.RunClient(cfg).Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}})
		if err == nil || !strings.Contains(err.Error(), "empty answer") {
			t.Fatalf("got err=%v, want empty answer error", err)
		}
	})

	t.Run("broadened CLI errors fail cleanly", func(t *testing.T) {
		for _, line := range []string{
			"API error: The stream was interrupted",
			"Agent execution terminated due to error",
			"⚠ INTERNAL: Service overloaded\nPlease retry",
			"⚠ RESOURCE_EXHAUSTED: Individual quota reached.\nResets in 12h.",
		} {
			devs := &scriptedRunDevs{
				answers: []proto.ModelRunAnswer{{Text: line, Model: "m-run"}},
			}
			s.host.(*serviceHost).devs = devs
			_, err := s.RunClient(cfg).Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}})
			if err == nil {
				t.Fatalf("expected error for CLI output %q, got nil", line)
			}
		}
	})
}

// End-to-end through modelRun + modelRunErr: consecutive CodeModelRunTimeout RPC errors trip the shared ai.NewRun
// gate, expose the pause via ai.Held, and put off subsequent calls with ai.IsPaused without making another node RPC.
func TestModelRunTimeoutTripsSharedRunGate(t *testing.T) {
	ai.SetBusyPauseForTest(t, time.Hour)
	s, _, _ := modelServiceL3(t)
	cause := &rpc.Error{Code: proto.CodeModelRunTimeout, Message: "timed out waiting for the launcher"}
	devs := &runDevsL3{viaDevs: viaDevs{err: cause}}
	s.host.(*serviceHost).devs = devs

	model := fmt.Sprintf("m-gate-timeout-e2e-%d", time.Now().UnixNano())
	if r := modelRequest(s, "PATCH", "kb", fmt.Sprintf(`{"revision":0,"provider":"launcher.claude","model":%q}`, model)); r.Code != 200 {
		t.Fatalf("pick claude: %d %s", r.Code, r.Body.String())
	}
	cfg := ai.Config{ViaMachine: "server", RunLauncher: "claude", Model: model}
	ctx := context.Background()

	// First timeout preserves DeadlineExceeded and leaves the gate open.
	if _, err := s.PurposeModel("kb.compress").Complete(ctx, "", "first", 16); !errors.Is(err, context.DeadlineExceeded) || ai.IsPaused(err) || !strings.Contains(err.Error(), cause.Message) {
		t.Fatalf("first timeout = %v; want DeadlineExceeded and the node's cause without pause", err)
	}
	if p := ai.Held(cfg); p != nil {
		t.Fatalf("Held after single timeout = %+v; want nil", p)
	}

	// Second consecutive timeout trips the shared run gate.
	if _, err := s.PurposeModel("kb.topics").Complete(ctx, "", "second", 16); !ai.IsPaused(err) {
		t.Fatalf("second timeout = %v; want PausedError", err)
	}
	if p := ai.Held(cfg); p == nil || p.Reason != ai.ReasonBusy {
		t.Fatalf("Held after 2nd timeout = %+v; want ReasonBusy", p)
	}

	// Third call is put off by the gate without making another node RPC.
	if _, err := s.PurposeModel("kb.compress").Complete(ctx, "", "third", 16); !ai.IsPaused(err) {
		t.Fatalf("third call while held = %v; want PausedError", err)
	}
	if got := len(devs.saw); got != 2 {
		t.Fatalf("node RPC count = %d; want 2 (third call put off by gate)", got)
	}
}
