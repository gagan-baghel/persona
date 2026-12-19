package models

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestModelBindingPermissionModeEditInheritAndValidate(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	f.mu.Lock()
	f.hello.Models.AI.API = "messages"
	f.hello.Models.AI.BaseURL = "https://api.example.invalid"
	f.hello.Models.AI.Model = "legacy-model"
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Agent: "claude", Source: "builtin"},
			{Name: "codex", Agent: "codex", Source: "zshrc"},
			{Name: "agy", Agent: "agy", Source: "agy", Assistant: true},
			{Name: "omp", Agent: "omp", Source: "zshrc"},
			{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
		},
	}
	f.mu.Unlock()
	putLaunchers(t, s, apiProviderL3(t, s, "direct", "messages"), StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cc-alt", Model: "alt-model"}})

	// Launcher purposes (except restricted-guest meeting.room) expose permission_mode; direct API purposes do not.
	for _, id := range []string{"assistant", "agent.new", PurposeSupervise, PurposeAgent, PurposeLarkAgent} {
		p := purposeOf(t, s, id)
		if !slices.Contains(p.Fields, "permission_mode") {
			t.Fatalf("launcher purpose %s missing permission_mode in fields: %v", id, p.Fields)
		}
	}
	if room := purposeOf(t, s, kb.PurposeMeetingRoom); slices.Contains(room.Fields, "permission_mode") || room.EffectivePermission != nil {
		t.Fatalf("meeting.room unexpectedly exposes permission_mode or effective_permission: %+v", room)
	}
	if w := modelRequest(s, http.MethodPatch, kb.PurposeMeetingRoom, `{"revision":0,"permission_mode":"acceptEdits"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("meeting.room accepted non-null permission_mode: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, kb.PurposeMeetingRoom, `{"revision":0,"permission_mode":null}`); w.Code != http.StatusOK {
		t.Fatalf("meeting.room rejected null permission_mode cleanup: %d %s", w.Code, w.Body.String())
	}
	for _, id := range []string{"kb", "inbox.triage", kb.PurposeMeetingMinutes} {
		p := purposeOf(t, s, id)
		if slices.Contains(p.Fields, "permission_mode") {
			t.Fatalf("API purpose %s unexpectedly exposes permission_mode in fields: %v", id, p.Fields)
		}
		if w := modelRequest(s, http.MethodPatch, id, `{"revision":0,"permission_mode":"acceptEdits"}`); w.Code != http.StatusBadRequest {
			t.Fatalf("API purpose %s accepted permission_mode: %d %s", id, w.Code, w.Body.String())
		}
	}

	// Setting permission_mode on assistant is inherited by assistant.supervise and does not alter fingerprint.
	fpBefore, err := s.ModelFingerprint(ctx, "assistant")
	if err != nil {
		t.Fatal(err)
	}
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"permission_mode":"acceptEdits"}`); w.Code != http.StatusOK {
		t.Fatalf("save assistant permission_mode: %d %s", w.Code, w.Body.String())
	}
	fpAfter, err := s.ModelFingerprint(ctx, "assistant")
	if err != nil || fpAfter != fpBefore {
		t.Fatalf("permission_mode changed fingerprint: before=%q after=%q err=%v", fpBefore, fpAfter, err)
	}
	if p := purposeOf(t, s, PurposeSupervise); p.Effective.PermissionMode != "acceptEdits" || p.Override.PermissionMode != "" {
		t.Fatalf("supervisor did not inherit assistant permission_mode: %+v", p)
	}

	// Child override wins over parent; changing provider resets permission_mode; null restores inheritance.
	if w := modelRequest(s, http.MethodPatch, PurposeSupervise, `{"revision":0,"permission_mode":"plan"}`); w.Code != http.StatusOK {
		t.Fatalf("save supervisor permission_mode: %d %s", w.Code, w.Body.String())
	}
	if p := purposeOf(t, s, PurposeSupervise); p.Effective.PermissionMode != "plan" || p.Override.PermissionMode != "plan" {
		t.Fatalf("supervisor override: %+v", p)
	}
	if w := modelRequest(s, http.MethodPatch, PurposeSupervise, `{"revision":1,"provider":"launcher.cc-alt"}`); w.Code != http.StatusOK {
		t.Fatalf("change supervisor provider: %d %s", w.Code, w.Body.String())
	}
	if p := purposeOf(t, s, PurposeSupervise); p.Effective.PermissionMode != "" || p.Override.PermissionMode != "" {
		t.Fatalf("changing provider did not reset permission_mode: %+v", p)
	}
	if w := modelRequest(s, http.MethodPatch, PurposeSupervise, `{"revision":2,"provider":null,"permission_mode":null}`); w.Code != http.StatusOK {
		t.Fatalf("reset supervisor: %d %s", w.Code, w.Body.String())
	}
	if p := purposeOf(t, s, PurposeSupervise); p.Effective.PermissionMode != "acceptEdits" {
		t.Fatalf("reset supervisor did not re-inherit permission_mode: %+v", p)
	}

	// Capability validation across claude, codex, agy, omp, and restricted runtime provider.
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":0,"permission_mode":"yolo"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid permission_mode accepted: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, PurposeAgent, `{"revision":0,"permission_mode":"plan"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("Inbox accepted Plan, which rejects its required Persona MCP calls: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":0,"provider":"launcher.omp","permission_mode":"acceptEdits"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("omp accepted permission_mode: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":0,"provider":"launcher.grok","permission_mode":"plan"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("restricted runtime provider accepted unsupported mode: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":0,"provider":"launcher.grok","permission_mode":"bypassPermissions"}`); w.Code != http.StatusOK {
		t.Fatalf("restricted runtime provider rejected supported mode: %d %s", w.Code, w.Body.String())
	}
	rev := purposeOf(t, s, "agent.new").Revision
	for _, tc := range []struct{ provider, mode string }{
		{"launcher.codex", "acceptEdits"},
		{"launcher.agy", "auto"},
		{"launcher.claude", "plan"},
	} {
		body := `{"revision":` + string(rune('0'+rev)) + `,"provider":"` + tc.provider + `","permission_mode":"` + tc.mode + `"}`
		if w := modelRequest(s, http.MethodPatch, "agent.new", body); w.Code != http.StatusOK {
			t.Fatalf("%s/%s rejected: %d %s", tc.provider, tc.mode, w.Code, w.Body.String())
		}
		rev++
	}
}

func TestPermissionModePerMachineResolution(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["mac"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
			{Name: "custom-cli", Agent: "omp", Source: "zshrc"},
		},
		"mac": {
			{Name: "grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "plan")},
			{Name: "custom-cli", Agent: "claude", Source: "zshrc"},
		},
	}
	f.mu.Unlock()

	unionGrok := &ModelProvider{
		ID:              "launcher.grok",
		Kind:            "launcher",
		Agent:           "paseo",
		PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions", "plan"),
	}
	if modes := s.PermissionModesForLauncher(ctx, "server", "grok", unionGrok); slices.Contains(modes, "plan") || !slices.Contains(modes, "bypassPermissions") {
		t.Fatalf("server grok modes = %v, want only server's [default bypassPermissions]", modes)
	}
	if modes := s.PermissionModesForLauncher(ctx, "mac", "grok", unionGrok); slices.Contains(modes, "bypassPermissions") || !slices.Contains(modes, "plan") {
		t.Fatalf("mac grok modes = %v, want only mac's [default plan]", modes)
	}

	unionCustom := &ModelProvider{ID: "launcher.custom-cli", Kind: "launcher", Agent: "claude"}
	if modes := s.PermissionModesForLauncher(ctx, "server", "custom-cli", unionCustom); len(modes) != 0 {
		t.Fatalf("server custom-cli (omp) modes = %v, want empty", modes)
	}
	if modes := s.PermissionModesForLauncher(ctx, "mac", "custom-cli", unionCustom); !slices.Contains(modes, "acceptEdits") {
		t.Fatalf("mac custom-cli (claude) modes = %v, want standard modes", modes)
	}

	// assistant is bound to "server": saving grok with mac-only "plan" must fail with 400, while server's "bypassPermissions" succeeds.
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.grok","permission_mode":"plan"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("assistant on server accepted mac-only grok mode: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.grok","permission_mode":"bypassPermissions"}`); w.Code != http.StatusOK {
		t.Fatalf("assistant on server rejected server-supported grok mode: %d %s", w.Code, w.Body.String())
	}
}

func TestPermissionModeManagedShadowingAndHubOverride(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["mac"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			// Same-named Claude-like local definition shadowed by an in-scope managed omp provider.
			{Name: "shadow-omp", Agent: "claude", Source: "zshrc"},
			// Reverse collision: local omp definition shadowed by an in-scope managed Claude provider.
			{Name: "shadow-claude", Agent: "omp", Source: "zshrc"},
			// Scoped managed omp provider is only active on mac, so server keeps its local Claude launcher.
			{Name: "scoped-omp", Agent: "claude", Source: "zshrc"},
			// Discovered omp launcher with a partial hub.json override (AgentType/Agent unset).
			{Name: "override-zshrc-omp", Agent: "omp", Source: "zshrc"},
			// Local omp launcher shadowed by an in-scope managed Messages API provider + partial hub.json override.
			{Name: "shadow-api", Agent: "omp", Source: "zshrc"},
			// Runtime launcher whose AgentType is explicitly overridden to omp in hub.json.
			{Name: "override-to-omp", Agent: "paseo", Source: "paseo", PermissionModes: proto.PermissionModeSetOf("default", "plan")},
		},
		"mac": {
			{Name: "scoped-omp", Agent: "claude", Source: "zshrc"},
		},
	}
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {
			{Launcher: proto.Launcher{Name: "shadow-omp", BaseURL: "https://override.example"}},
			{Launcher: proto.Launcher{Name: "override-zshrc-omp", Model: "custom-model"}},
			{Launcher: proto.Launcher{Name: "shadow-api", BaseURL: "https://api-override.example"}},
			{Launcher: proto.Launcher{Name: "override-to-omp"}, AgentType: "omp"},
		},
	}
	f.mu.Unlock()

	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "shadow-omp", Agent: "omp", BaseURL: "https://omp.example"}, Share: "all"},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "shadow-claude", Agent: "claude", BaseURL: "https://claude.example"}, Share: "all"},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "scoped-omp", Agent: "omp", BaseURL: "https://scoped.example"}, Share: "selected", ScopeMachines: []string{"mac"}},
		apiProviderL3(t, s, "shadow-api", "messages"),
	)

	// In-scope managed omp provider shadows local Claude launcher AND preserves omp across partial hub.json override.
	if modes := s.PermissionModesForLauncher(ctx, "server", "shadow-omp", &ModelProvider{ID: "launcher.shadow-omp", Kind: "launcher", Agent: "omp"}); len(modes) != 0 {
		t.Fatalf("managed shadow-omp with local claude + partial hub.json override modes = %v, want empty", modes)
	}
	// Reverse collision: in-scope managed Claude provider shadows local omp launcher.
	if modes := s.PermissionModesForLauncher(ctx, "server", "shadow-claude", &ModelProvider{ID: "launcher.shadow-claude", Kind: "launcher", Agent: "claude"}); !slices.Contains(modes, "acceptEdits") {
		t.Fatalf("managed shadow-claude shadowing local omp modes = %v, want standard Claude modes", modes)
	}
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.shadow-claude","permission_mode":"acceptEdits"}`); w.Code != http.StatusOK {
		t.Fatalf("assistant rejected valid Claude mode on managed shadow-claude: %d %s", w.Code, w.Body.String())
	}
	// Out-of-scope managed omp provider does not shadow server's local Claude launcher, but does shadow mac's.
	if modes := s.PermissionModesForLauncher(ctx, "server", "scoped-omp", &ModelProvider{ID: "launcher.scoped-omp", Kind: "launcher", Agent: "omp"}); !slices.Contains(modes, "acceptEdits") {
		t.Fatalf("server out-of-scope scoped-omp modes = %v, want local Claude modes", modes)
	}
	if modes := s.PermissionModesForLauncher(ctx, "mac", "scoped-omp", &ModelProvider{ID: "launcher.scoped-omp", Kind: "launcher", Agent: "omp"}); len(modes) != 0 {
		t.Fatalf("mac in-scope scoped-omp modes = %v, want empty", modes)
	}
	// Partial hub.json override (AgentType and Agent unset) preserves discovered omp agent.
	if modes := s.PermissionModesForLauncher(ctx, "server", "override-zshrc-omp", nil); len(modes) != 0 {
		t.Fatalf("override-zshrc-omp modes = %v, want empty", modes)
	}
	// Managed Messages API provider shadows local omp launcher and survives partial hub.json override.
	if modes := s.PermissionModesForLauncher(ctx, "server", "shadow-api", nil); !slices.Contains(modes, "acceptEdits") {
		t.Fatalf("shadow-api modes = %v, want standard Claude modes", modes)
	}
	// Explicit hub.json AgentType override to omp clears inherited runtime permission modes.
	if modes := s.PermissionModesForLauncher(ctx, "server", "override-to-omp", nil); len(modes) != 0 {
		t.Fatalf("override-to-omp modes = %v, want empty", modes)
	}
}

func TestPermissionModeStaleCacheFallsBackToLiveTargetDiscovery(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["mac"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "claude", Source: "zshrc"},
		},
		"mac": {
			{Name: "newly-added", Agent: "claude", Source: "zshrc"},
			{Name: "fresh-grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "plan")},
		},
	}
	f.mu.Unlock()

	// Populate the hub's cached zshrc snapshot for both machines while "server" lacks the newly added launchers.
	_ = s.ZshrcLaunchers(ctx, false)

	// Now the live "server" node advertises both launchers with different capabilities than "mac", plus a partial
	// hub.json override on "newly-added" (AgentType/Agent unset) that must still preserve live omp.
	f.mu.Lock()
	f.zshrc["server"] = []proto.Launcher{
		{Name: "claude", Source: "zshrc"},
		{Name: "newly-added", Agent: "omp", Source: "zshrc"},
		{Name: "fresh-grok", Agent: "paseo", Source: "paseo", Assistant: true, PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
	}
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{
		"server": {
			{Launcher: proto.Launcher{Name: "newly-added", Model: "custom-model"}},
		},
	}
	f.mu.Unlock()

	unionNewlyAdded := &ModelProvider{ID: "launcher.newly-added", Kind: "launcher", Agent: "claude"}
	if modes := s.PermissionModesForLauncher(ctx, "server", "newly-added", unionNewlyAdded); len(modes) != 0 {
		t.Fatalf("stale cache missed live server omp for newly-added: got %v, want empty", modes)
	}

	unionFreshGrok := &ModelProvider{
		ID:              "launcher.fresh-grok",
		Kind:            "launcher",
		Agent:           "paseo",
		PermissionModes: proto.PermissionModeSetOf("default", "plan", "bypassPermissions"),
	}
	if modes := s.PermissionModesForLauncher(ctx, "server", "fresh-grok", unionFreshGrok); slices.Contains(modes, "plan") || !slices.Contains(modes, "bypassPermissions") {
		t.Fatalf("stale cache fell back to cross-machine union for fresh-grok: got %v, want [default bypassPermissions]", modes)
	}

	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.fresh-grok","permission_mode":"plan"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("assistant on server accepted mac-only plan mode via stale cache: %d %s", w.Code, w.Body.String())
	}
	if w := modelRequest(s, http.MethodPatch, "assistant", `{"revision":0,"provider":"launcher.fresh-grok","permission_mode":"bypassPermissions"}`); w.Code != http.StatusOK {
		t.Fatalf("assistant on server rejected live bypassPermissions mode: %d %s", w.Code, w.Body.String())
	}
}

func TestModelProfilePermissionModeValidationAndCapture(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")},
			{Name: "alias-omp", Agent: "omp", Source: "zshrc"},
		},
	}
	f.mu.Unlock()
	putLaunchers(t, s, apiProviderL3(t, s, "direct", "messages"))

	// HTTP PUT /api/v1/model-profiles/{id} returns 400 Bad Request (not 500) for launcher-only and unsupported permission modes.
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "api purpose with permission_mode",
			body: `{"revision":0,"name":"Bad API","purposes":{"kb":{"provider":"launcher.direct","permission_mode":"acceptEdits"}}}`,
		},
		{
			name: "purpose with runtime-unsupported permission_mode",
			body: `{"revision":0,"name":"Bad Grok","purposes":{"agent.new":{"provider":"launcher.grok","permission_mode":"plan"}}}`,
		},
		{
			name: "purpose with discovered omp alias",
			body: `{"revision":0,"name":"Bad OMP Alias","purposes":{"agent.new":{"provider":"launcher.alias-omp","permission_mode":"acceptEdits"}}}`,
		},
		{
			name: "tier with runtime-unsupported permission_mode",
			body: `{"revision":0,"name":"Bad Grok Tier","tiers":{"fast":{"launcher":"grok","permission_mode":"plan"}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := request(s, http.MethodPut, "/api/v1/model-profiles/custom", tc.body); w.Code != http.StatusBadRequest {
				t.Fatalf("%s: status = %d, want 400; body = %s", tc.name, w.Code, w.Body.String())
			}
		})
	}

	// Supported mode on discovered runtime succeeds.
	if w := request(s, http.MethodPut, "/api/v1/model-profiles/custom", `{"revision":0,"name":"Good Grok","purposes":{"agent.new":{"provider":"launcher.grok","permission_mode":"bypassPermissions"}}}`); w.Code != http.StatusOK {
		t.Fatalf("supported runtime permission_mode rejected: %d %s", w.Code, w.Body.String())
	}

	// Capture preserves purpose permission_mode and leaves the generated presets' permission modes empty.
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: "bypassPermissions"})
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: "acceptEdits"})
	setCollaborationRoles(t, s, true)
	purposes, _, tiers, err := s.CaptureModels(ctx)
	if err != nil {
		t.Fatalf("captureModels: %v", err)
	}
	if purposes["assistant"].PermissionMode != "bypassPermissions" || purposes["agent.new"].PermissionMode != "acceptEdits" {
		t.Fatalf("captured purposes missing permission_mode: %+v", purposes)
	}
	if len(tiers) != 5 || tiers["daily"].PermissionMode != "" || tiers["dev"].PermissionMode != "" {
		t.Fatalf("captureModels leaked permission_mode into captured tiers: %+v", tiers)
	}
	if !slices.Equal(tiers["daily"].Aliases, []string{"core", "strong"}) || !slices.Equal(tiers["dev"].Aliases, []string{"standard"}) {
		t.Fatalf("captured tiers do not answer to their older names: %+v", tiers)
	}
}

func TestLauncherViewsMergeUnrestrictedPermissionModes(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	ctx := context.Background()
	restricted := proto.PermissionModeSetOf("default", "bypassPermissions")

	// When any machine reports zero (unrestricted / older node), the cross-machine merged view stays unrestricted (0)
	// regardless of machine order.
	for _, tc := range []struct {
		name  string
		zshrc []ZshrcLaunchers
	}{
		{
			name: "unrestricted first then restricted",
			zshrc: []ZshrcLaunchers{
				{MachineID: "old-node", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc"}}},
				{MachineID: "new-node", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: restricted}}},
			},
		},
		{
			name: "restricted first then unrestricted",
			zshrc: []ZshrcLaunchers{
				{MachineID: "new-node", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: restricted}}},
				{MachineID: "old-node", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc"}}},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			views := s.LauncherViewsFrom(ctx, tc.zshrc, nil)
			if len(views) != 1 || views[0].Name != "grok" {
				t.Fatalf("views = %+v", views)
			}
			if views[0].PermissionModes != 0 {
				t.Fatalf("merged PermissionModes = %v, want 0 (unrestricted)", views[0].PermissionModes.List())
			}
		})
	}

	// Machine-agnostic agent.new accepts a standard mode when one machine reports unrestricted (0).
	f.mu.Lock()
	f.sessions["mac"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: restricted}},
		"mac":    {{Name: "grok", Agent: "paseo", Source: "zshrc"}},
	}
	f.mu.Unlock()
	if w := modelRequest(s, http.MethodPatch, "agent.new", `{"revision":0,"provider":"launcher.grok","permission_mode":"plan"}`); w.Code != http.StatusOK {
		t.Fatalf("agent.new rejected mode valid on unrestricted machine: %d %s", w.Code, w.Body.String())
	}

	// When every machine declares an explicit set, the merged view carries their union.
	unionViews := s.LauncherViewsFrom(ctx, []ZshrcLaunchers{
		{MachineID: "mac", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default", "plan")}}},
		{MachineID: "server", Launchers: []proto.Launcher{{Name: "grok", Agent: "paseo", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")}}},
	}, nil)
	if len(unionViews) != 1 || unionViews[0].PermissionModes != proto.PermissionModeSetOf("default", "plan", "bypassPermissions") {
		t.Fatalf("explicit union = %+v", unionViews)
	}
}

func TestModelPurposeEffectivePermissionResolution(t *testing.T) {
	s, f, _ := modelServiceL3(t)
	noAuto := proto.PermissionModeSetOf("default", "acceptEdits", "plan", "bypassPermissions")
	restrictedAgy := proto.PermissionModeSetOf("default", "bypassPermissions")
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "codex", Agent: "codex", Source: "zshrc"},
			{Name: "omp", Agent: "omp", Source: "zshrc"},
			{Name: "agy", Agent: "agy", Source: "agy", Assistant: true, InboxPolicy: true, PermissionModes: noAuto},
			{Name: "agy-strict", Agent: "agy", Source: "agy", Assistant: true, InboxPolicy: true, PermissionModes: restrictedAgy},
		},
	}
	f.mu.Unlock()

	catalogPerm := func(wantGlobal string) map[string]ModelPurpose {
		t.Helper()
		r := modelRequest(s, http.MethodGet, "", "")
		var out struct {
			Purposes              []ModelPurpose `json:"purposes"`
			DefaultPermissionMode string         `json:"default_permission_mode"`
		}
		if r.Code != http.StatusOK || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("catalog: %d %s", r.Code, r.Body.String())
		}
		if out.DefaultPermissionMode != wantGlobal {
			t.Fatalf("catalog default_permission_mode = %q, want %q", out.DefaultPermissionMode, wantGlobal)
		}
		m := make(map[string]ModelPurpose, len(out.Purposes))
		for _, p := range out.Purposes {
			m[p.ID] = p
		}
		return m
	}

	// 1. No Global default: assistant/main show implicit bypassPermissions fallback; agent.new shows launcher default (empty Mode); inbox shows safety boundary.
	byID := catalogPerm("")
	if ep := byID["assistant"].EffectivePermission; ep == nil || ep.Mode != proto.ModeBypass || ep.SourceKind != "implicit_fallback" || !ep.ImplicitBypass {
		t.Fatalf("assistant effective_permission = %+v", ep)
	}
	if ep := byID[PurposeMain].EffectivePermission; ep == nil || ep.Mode != proto.ModeBypass || ep.SourceKind != "implicit_fallback" || !ep.ImplicitBypass {
		t.Fatalf("assistant.main effective_permission = %+v", ep)
	}
	if ep := byID["agent.new"].EffectivePermission; ep == nil || ep.Mode != "" || ep.SourceKind != "launcher_default" {
		t.Fatalf("agent.new effective_permission = %+v", ep)
	}

	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: proto.ModeBypass})
	if ep := purposeOf(t, s, PurposeAgent).EffectivePermission; ep == nil || ep.Mode != proto.ModeDefault || ep.SourceKind != "safety_boundary" {
		t.Fatalf("inbox.agent with bypass parent = %+v", ep)
	}

	// 2. Global default set: unset assistant and lark.agent resolve to global_default, while unpinned agent.new still uses launcher default.
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "acceptEdits" })
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.claude"})
	byID = catalogPerm("acceptEdits")
	if ep := byID["assistant"].EffectivePermission; ep == nil || ep.Mode != "acceptEdits" || ep.SourceKind != "global_default" || ep.ImplicitBypass {
		t.Fatalf("assistant with global default = %+v", ep)
	}
	if ep := byID[PurposeLarkAgent].EffectivePermission; ep == nil || ep.Mode != "acceptEdits" || ep.SourceKind != "global_default" {
		t.Fatalf("lark.agent with global default = %+v", ep)
	}
	if ep := byID["agent.new"].EffectivePermission; ep == nil || ep.Mode != "" || ep.SourceKind != "launcher_default" {
		t.Fatalf("agent.new with global default = %+v, want empty Mode / launcher_default", ep)
	}

	// 3. Explicit override surfaces fallback metadata even before clearing the override.
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "" })
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: proto.ModeDefault})
	if ep := purposeOf(t, s, "assistant").EffectivePermission; ep == nil || ep.SourceKind != "explicit" || ep.Mode != proto.ModeDefault ||
		ep.FallbackMode != proto.ModeBypass || ep.FallbackSourceKind != "implicit_fallback" || !ep.FallbackImplicitBypass {
		t.Fatalf("assistant explicit fallback = %+v", ep)
	}

	// 4. Parent explicit permission inherited on same provider, broken when child overrides provider (even with child's own override).
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "acceptEdits" })
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.claude", PermissionMode: proto.ModePlan})
	if ep := purposeOf(t, s, PurposeMain).EffectivePermission; ep == nil || ep.Mode != proto.ModePlan || ep.SourceKind != "parent" || ep.SourcePurposeID != "assistant" || ep.ParentBroken {
		t.Fatalf("assistant.main inheriting parent = %+v", ep)
	}
	setModel(t, s, PurposeMain, assistantwire.ModelBinding{Provider: "launcher.codex"})
	if ep := purposeOf(t, s, PurposeMain).EffectivePermission; ep == nil || ep.Mode != "acceptEdits" || ep.SourceKind != "global_default" || !ep.ParentBroken || ep.BrokenParentID != "assistant" {
		t.Fatalf("assistant.main cross-provider parent_broken = %+v", ep)
	}
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "" })
	setModel(t, s, PurposeMain, assistantwire.ModelBinding{Provider: "launcher.codex", PermissionMode: proto.ModeDefault})
	if ep := purposeOf(t, s, PurposeMain).EffectivePermission; ep == nil || ep.SourceKind != "explicit" || ep.Mode != proto.ModeDefault ||
		!ep.ParentBroken || ep.BrokenParentID != "assistant" ||
		ep.FallbackMode != proto.ModeBypass || ep.FallbackSourceKind != "implicit_fallback" || !ep.FallbackImplicitBypass {
		t.Fatalf("assistant.main cross-provider explicit fallback = %+v", ep)
	}

	// 5. Unsupported modes degrade to safety boundary (inbox.agent) or launcher_default.
	setModel(t, s, PurposeAgent, assistantwire.ModelBinding{Provider: "launcher.agy-strict", PermissionMode: "acceptEdits"})
	if ep := purposeOf(t, s, PurposeAgent).EffectivePermission; ep == nil || ep.Mode != proto.ModeDefault || ep.SourceKind != "safety_boundary" {
		t.Fatalf("inbox.agent unsupported saved mode = %+v", ep)
	}
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "auto" })
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.agy"})
	if ep := purposeOf(t, s, "assistant").EffectivePermission; ep == nil || ep.Mode != "" || ep.SourceKind != "launcher_default" {
		t.Fatalf("assistant unsupported global auto on restricted agy = %+v", ep)
	}
	setSettings(t, s, func(v *rootSettings) { v.DefaultPermissionMode = "" })
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.omp", PermissionMode: "acceptEdits"})
	if ep := purposeOf(t, s, "assistant").EffectivePermission; ep == nil || ep.Mode != "" || ep.SourceKind != "launcher_default" {
		t.Fatalf("assistant legacy mode on omp = %+v", ep)
	}
}
