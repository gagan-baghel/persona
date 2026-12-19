package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestInboxAgentModelValidationAndProviderUse(t *testing.T) {
	s, _, _ := modelService(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "twin-fast"}})
	for _, body := range []string{
		`{"provider":"launcher.twin-fast"}`,
		`{"revision":0,"provider":"launcher.missing"}`,
		`{"revision":0,"effort":"unsupported"}`,
		`{"revision":0,"model":"not a model id"}`,
	} {
		if w := modelRequest(s, http.MethodPut, PurposeAgent, body); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// The twin is an Agents run: Codex accepts the same explicit purpose effort.
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "twin-fast"}}, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex-custom"}})
	if w := modelRequest(s, http.MethodPut, PurposeAgent, `{"revision":0,"provider":"launcher.codex-custom","model":"selected","effort":"high"}`); w.Code != http.StatusOK {
		t.Fatalf("Codex effort rejected: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPut, PurposeAgent, `{"revision":1,"provider":"launcher.twin-fast","model":"selected"}`); w.Code != http.StatusOK {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	uses, err := s.ProviderModelUses(context.Background(), "launcher.twin-fast")
	if err != nil || len(uses) != 1 {
		t.Fatalf("override provider not protected: %v %v", uses, err)
	}
	if w := request(s, http.MethodDelete, "/api/v1/launchers/twin-fast", ""); w.Code == http.StatusOK {
		t.Fatalf("provider in use deleted: %s", w.Body.String())
	}
	// The other uses of Agents' siblings stay read-only.
	for _, id := range []string{"inbox.judge", "translate", "schedule"} {
		p := purposeOf(t, s, id)
		w := modelRequest(s, http.MethodPut, id, fmt.Sprintf(`{"revision":%d,"model":"other"}`, p.Revision))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s became writable: %d %s", id, w.Code, w.Body.String())
		}
	}
}

func TestFinishMainChatModelInboxFailFastAndFallbackIsolation(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "omp-gw", Agent: "omp", BaseURL: "https://gw.example.invalid", Model: "m1"}})

	t.Run("offline managed omp with no fallbacks fails fast with zero RPC", func(t *testing.T) {
		f.mu.Lock()
		f.devices = []assistantwire.Device{{ID: "server", Name: "server", Online: false, Reachable: false}}
		f.hello.Models.LauncherRecovery = nil
		f.mu.Unlock()
		listCalls := 0
		f.answerNode(assistantwire.DeviceLaunchersList, func(string, json.RawMessage) (any, error) {
			listCalls++
			return nil, errors.New("offline node should not be called")
		})
		defer f.answerNode(assistantwire.DeviceLaunchersList, nil)

		inboxCtx := context.WithValue(ctx, InboxAssistantFitKey{}, true)
		_, err := s.FinishMainChatModel(inboxCtx, "server", PurposeAgent, map[string]any{"launcher": "omp-gw"}, false)
		var re *rpc.Error
		if !errors.Is(err, ErrInboxLauncherIncompatible) || !errors.As(err, &re) || re.Code != proto.CodeLauncherIncompatible {
			t.Fatalf("offline managed omp returned %v, want CodeLauncherIncompatible", err)
		}
		if listCalls != 0 {
			t.Fatalf("finishMainChatModel made %d launcher list RPCs with no fallbacks, want 0", listCalls)
		}
	})

	t.Run("offline managed omp with non-empty fallbacks preserves refusal on refresh error", func(t *testing.T) {
		f.mu.Lock()
		f.devices = []assistantwire.Device{{ID: "server", Name: "server", Online: false, Reachable: false}}
		f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{
			"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"omp-gw": {"grok"}}},
		}
		f.mu.Unlock()
		f.answerNode(assistantwire.DeviceLaunchersList, func(string, json.RawMessage) (any, error) {
			return nil, errors.New("offline")
		})
		defer f.answerNode(assistantwire.DeviceLaunchersList, nil)

		inboxCtx := context.WithValue(ctx, InboxAssistantFitKey{}, true)
		_, err := s.FinishMainChatModel(inboxCtx, "server", PurposeAgent, map[string]any{"launcher": "omp-gw"}, false)
		var re *rpc.Error
		if !errors.Is(err, ErrInboxLauncherIncompatible) || !errors.As(err, &re) || re.Code != proto.CodeLauncherIncompatible {
			t.Fatalf("offline refresh failure downgraded refusal to %v, want CodeLauncherIncompatible", err)
		}
	})

	t.Run("non-empty fallback to assistant-capable Paseo runtime is never substituted for inbox", func(t *testing.T) {
		f.mu.Lock()
		f.devices = []assistantwire.Device{{ID: "server", Name: "server", Online: true, Reachable: true, ClaudeVersion: "2.1.0"}}
		f.zshrc = map[string][]proto.Launcher{
			"server": {
				{Name: "claude", Source: "zshrc", Agent: "claude"},
				{Name: "grok", Source: "paseo", Agent: "omp", DisplayName: "Grok", Assistant: true},
			},
		}
		f.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{
			"server": {WaitSeconds: 1, Fallbacks: map[string][]string{"omp-gw": {"grok"}}},
		}
		f.mu.Unlock()
		s.InvalidateLauncherListCache("server")

		inboxCtx := context.WithValue(ctx, InboxAssistantFitKey{}, true)
		params := map[string]any{"launcher": "omp-gw"}
		_, err := s.FinishMainChatModel(inboxCtx, "server", PurposeAgent, params, false)
		var re *rpc.Error
		if !errors.Is(err, ErrInboxLauncherIncompatible) || !errors.As(err, &re) || re.Code != proto.CodeLauncherIncompatible {
			t.Fatalf("inbox fallback to Paseo returned %v (params=%+v), want CodeLauncherIncompatible", err, params)
		}
		if params["launcher"] != "omp-gw" {
			t.Fatalf("params launcher mutated to %v", params["launcher"])
		}
	})
}

func TestSessionLaunchersAndHeadlessGuardsPreserveBareNonClaudeNames(t *testing.T) {
	got := SessionLaunchers(
		[]assistantwire.ConfiguredLauncher{
			{Launcher: proto.Launcher{Name: "pi", Source: "zshrc"}},
			{Launcher: proto.Launcher{Name: "cursor", Source: "zshrc"}},
			{Launcher: proto.Launcher{Name: "omp", Source: "zshrc"}},
		},
		[]assistantwire.ConfiguredLauncher{
			{Launcher: proto.Launcher{Name: "codex"}},
		},
	)
	wantTypes := map[string]string{"pi": "pi", "cursor": "cursor", "omp": "omp", "codex": "codex"}
	for _, l := range got {
		if want, ok := wantTypes[l.Name]; ok && l.AgentType != want {
			t.Fatalf("sessionLaunchers %q AgentType = %q, want %q", l.Name, l.AgentType, want)
		}
	}

	s, f, _ := modelService(t)
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc"},
			{Name: "pi", Source: "zshrc"},
			{Name: "cursor", Source: "zshrc"},
			{Name: "omp", Source: "zshrc"},
		},
	}
	f.mu.Unlock()
	s.InvalidateLauncherListCache("server")
	s.ZshrcLaunchers(context.Background(), true)

	for _, purposeID := range []string{PurposeAgent, PurposeLarkAgent} {
		p := purposeOf(t, s, purposeID)
		for _, bad := range []string{"launcher.pi", "launcher.cursor", "launcher.omp"} {
			if slices.Contains(p.ProviderIDs, bad) {
				t.Fatalf("%s offered bare %s: %v", purposeID, bad, p.ProviderIDs)
			}
			w := modelRequest(s, http.MethodPatch, purposeID, fmt.Sprintf(`{"revision":0,"provider":%q}`, bad))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("save bare %s on %s = %d %s, want 400", bad, purposeID, w.Code, w.Body.String())
			}
		}
	}
}

func TestValidateModelOfflineUnlistedAndModelCheckDefenseInDepth(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	l := s.RequestCtxLang(ctx)
	f.mu.Lock()
	f.devices = []assistantwire.Device{
		{ID: "server", Name: "server", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "m2", Name: "m2", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.sessions["m2"] = nil
	f.hello.Assistant.Machines = []string{"server", "m2"}
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "grok", Source: "paseo", Agent: "paseo", DisplayName: "Grok", Assistant: true},
			{Name: "dsh", Source: "dsh", Agent: "dsh", DisplayName: "DSH", Assistant: false},
		},
		"m2": {
			{Name: "claude", Source: "zshrc", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
			{Name: "traex", Source: "zshrc", Agent: "traex"},
		},
	}
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {
			{Launcher: proto.Launcher{Name: "my-pi"}, AgentType: "pi"},
			{Launcher: proto.Launcher{Name: "codex-app", Source: proto.SourceCodexApp}, AgentType: "codex"},
			{Launcher: proto.Launcher{Name: "grok"}},
			{Launcher: proto.Launcher{Name: "my-claude"}, AgentType: "claude"},
		},
	}
	f.mu.Unlock()
	s.ZshrcLaunchers(ctx, true)

	// Defense-in-depth (m2): runtime launchers reporting agent="claude" in modelCheck stay blocked for inbox (and non-assistant DSH for lark.agent).
	if s.InboxModelCheckAgentAllowed(ctx, "server", "grok", "claude") {
		t.Fatal("Paseo runtime spoofing agent=claude must be rejected for inbox.agent")
	}
	if s.LarkAgentModelCheckAgentAllowed(ctx, "server", "dsh", "claude") {
		t.Fatal("non-assistant runtime spoofing agent=claude must be rejected for lark.agent")
	}
	if !s.LarkAgentModelCheckAgentAllowed(ctx, "server", "grok", "claude") {
		t.Fatal("assistant-capable Paseo runtime should be allowed for lark.agent")
	}

	// M2 online multi-machine check: codex on m2 only (not installed on online server) must NOT falsely report "codex can't run AI twin".
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.codex"})
	onOnlineServer := purposeOf(t, s, PurposeAgent)
	if onOnlineServer.Status != Mc(l, "status_provider_incompatible") || onOnlineServer.ProviderIncompatible {
		t.Fatalf("online server missing m2-only codex: status=%q incompatible=%v, want %q / false",
			onOnlineServer.Status, onOnlineServer.ProviderIncompatible, Mc(l, "status_provider_incompatible"))
	}

	// Now take server offline.
	f.mu.Lock()
	f.devices[0].Online = false
	f.devices[0].Reachable = false
	f.mu.Unlock()
	s.InvalidateLauncherListCache("server")

	// M2 offline checks: type-compatible Claude/Codex/TRAE CLI fall through to Machine offline (not "can't run AI twin").
	for _, provider := range []string{"launcher.codex", "launcher.traex"} {
		setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: provider})
		got := purposeOf(t, s, PurposeAgent)
		if got.Status != Mc(l, "status_machine_offline") || got.ProviderIncompatible {
			t.Fatalf("offline server inbox.agent inheriting %s: status=%q incompatible=%v, want %q / false",
				provider, got.Status, got.ProviderIncompatible, Mc(l, "status_machine_offline"))
		}
	}
	// On lark.agent (it follows the Conversation defaults), codex on offline server is Machine offline; traex is incompatible.
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.codex"})
	if got := purposeOf(t, s, PurposeLarkAgent); got.Status != Mc(l, "status_machine_offline") || got.ProviderIncompatible {
		t.Fatalf("offline server lark.agent inheriting codex: status=%q incompatible=%v", got.Status, got.ProviderIncompatible)
	}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.traex"})
	if got := purposeOf(t, s, PurposeLarkAgent); got.Status != Mc(l, "status_lark_agent_incompatible", i18n.Args{"launcher": "traex"}) || !got.ProviderIncompatible {
		t.Fatalf("offline server lark.agent inheriting traex: status=%q incompatible=%v", got.Status, got.ProviderIncompatible)
	}
	// Compatible Paseo grok on offline server for lark.agent stays Machine offline (provider_incompatible=false).
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.grok"})
	if got := purposeOf(t, s, PurposeLarkAgent); got.Status != Mc(l, "status_machine_offline") || got.ProviderIncompatible {
		t.Fatalf("offline server lark.agent inheriting grok: status=%q incompatible=%v", got.Status, got.ProviderIncompatible)
	}

	// M1 offline validateModel with provider==nil: hub.json my-pi, codex-app, and Paseo grok must be rejected, while my-claude succeeds.
	wantInboxErr := i18n.T(l, "assistant-models.err_inbox_agent_launcher")
	wantLarkErr := i18n.T(l, "assistant-models.err_lark_agent_launcher")
	for _, bad := range []string{"launcher.my-pi", "launcher.codex-app", "launcher.grok"} {
		w := modelRequest(s, http.MethodPatch, PurposeAgent, fmt.Sprintf(`{"revision":0,"provider":%q}`, bad))
		if w.Code != http.StatusBadRequest || errorOfL1(t, w.Body.Bytes()) != wantInboxErr {
			t.Fatalf("offline inbox.agent save %s = %d %s, want 400 %q", bad, w.Code, w.Body.String(), wantInboxErr)
		}
	}
	for _, bad := range []string{"launcher.my-pi", "launcher.codex-app"} {
		w := modelRequest(s, http.MethodPatch, PurposeLarkAgent, fmt.Sprintf(`{"revision":0,"provider":%q}`, bad))
		if w.Code != http.StatusBadRequest || errorOfL1(t, w.Body.Bytes()) != wantLarkErr {
			t.Fatalf("offline lark.agent save %s = %d %s, want 400 %q", bad, w.Code, w.Body.String(), wantLarkErr)
		}
	}
	if w := modelRequest(s, http.MethodPatch, PurposeLarkAgent, `{"revision":0,"provider":"launcher.grok"}`); w.Code != http.StatusOK {
		t.Fatalf("offline lark.agent save assistant-capable grok = %d %s, want 200", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, PurposeAgent, `{"revision":0,"provider":"launcher.my-claude"}`); w.Code != http.StatusOK {
		t.Fatalf("offline inbox.agent save hub.json my-claude = %d %s, want 200", w.Code, w.Body.String())
	}
}
