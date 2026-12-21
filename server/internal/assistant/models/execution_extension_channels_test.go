package models

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestExtensionLiveChannelAdoptUpgradeDegradeRecoverAndDetach(t *testing.T) {
	s, hub, _ := modelService(t)
	ctx := context.Background()

	// Seed 4 legacy managed launchers including a legacy kind=null API launcher (no kind, no api) plus tuned aliases.
	sealedKey, err := s.SealKey("sk-hub-secret-never-exposed")
	if err != nil {
		t.Fatal(err)
	}
	sealedHeaders, err := s.SealKey("X-Trace: kept")
	if err != nil {
		t.Fatal(err)
	}
	legacy := []StoredLauncher{
		{
			ManagedLauncher: proto.ManagedLauncher{
				Name:          "gw",
				BaseURL:       "https://gw-v1.example.com",
				Model:         "claude-opus-5-5",
				SmallModel:    "claude-haiku-5-5",
				CompactWindow: 420000,
				Auth:          "api_key",
			},
			KeySealed:     sealedKey,
			HeadersSealed: sealedHeaders,
			Share:         ShareSelected,
			ScopeMachines: []string{"box-a", "box-b"},
		},
		{
			// Legacy kind=null API launcher: Kind="" and API="" would collide with claude runtime unless replace_slots maps it.
			ManagedLauncher: proto.ManagedLauncher{
				Name:    "gw_api",
				BaseURL: "https://gw-v1.example.com",
			},
			KeySealed: sealedKey,
		},
		{
			ManagedLauncher: proto.ManagedLauncher{
				Name:    "gw-codex",
				Agent:   "codex",
				BaseURL: "https://gw-v1.example.com/v1",
				Model:   "gpt-6.1-sol",
				Args:    []string{"--config=model_context_window=500000", "--config=model_auto_compact_token_limit=420000"},
			},
			KeySealed: sealedKey,
		},
		{
			ManagedLauncher: proto.ManagedLauncher{
				Name:    "agy-gw",
				Agent:   "agy",
				BaseURL: "https://gw-v1.example.com",
				Model:   "gemini-4-neon-xhigh",
			},
			KeySealed: sealedKey,
		},
	}
	if err := s.host.Store().PutSetting(ctx, LaunchersManagedKey, legacy); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var currentDesc assistantwire.ExtensionModelChannelDescriptor
	currentDesc = assistantwire.ExtensionModelChannelDescriptor{
		Extension:          "example-gw-ext",
		Version:            "2.12.0",
		Contribution:       "unified",
		Name:               "Unified Gateway",
		Dynamic:            true,
		DefaultChannelName: "gw",
		Protocols:          []proto.WireProtocol{proto.ProtocolAnthropicMessages, proto.ProtocolOpenAIResponses, proto.ProtocolGeminiNative},
		SupportsDirectAPI:  true,
		Availability:       assistantwire.ExtensionChannelAvailable,
		Spec: &assistantwire.ExtensionChannelSpec{
			ETag:        "etag-v1",
			DisplayName: "Unified Gateway",
			BaseURL:     "https://gw-v1.example.com",
			Auth:        "api_key",
			Endpoints: []proto.ChannelEndpoint{
				{Protocol: proto.ProtocolAnthropicMessages, BaseURL: "https://gw-v1.example.com", API: true},
				{Protocol: proto.ProtocolOpenAIResponses, BaseURL: "https://gw-v1.example.com/v1"},
				{Protocol: proto.ProtocolGeminiNative, BaseURL: "https://gw-v1.example.com"},
			},
			ModelPolicy: &proto.ModelPolicy{
				Mode: proto.ModelPolicyPassthrough,
				Discover: &proto.ModelDiscover{
					Path:     "/v1/models",
					Protocol: proto.ProtocolAnthropicMessages,
					Refresh:  "manual",
				},
			},
			Models: []proto.ChannelModel{
				{
					Canonical:     "claude-opus-5-5",
					Name:          "Claude Opus 5.5",
					Family:        "claude",
					Efforts:       []string{"low", "medium", "high"},
					DefaultEffort: "high",
					QuotaPool:     "claude",
					Edges:         []proto.ChannelEdge{{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeNative}},
				},
				{
					Canonical:     "gemini-4-neon",
					Name:          "Gemini 4 Neon",
					Family:        "gemini",
					Efforts:       []string{"low", "medium", "high", "xhigh"},
					DefaultEffort: "high",
					QuotaPool:     "antigravity",
					Edges: []proto.ChannelEdge{
						{Protocol: proto.ProtocolGeminiNative, Tier: proto.EdgeNative},
						{Protocol: proto.ProtocolAnthropicMessages, Tier: proto.EdgeBridgedStable},
					},
				},
			},
			Quota: &proto.ChannelQuota{Source: "example-gw-ext", Provider: "auto"},
			DefaultAliases: []assistantwire.ExtensionChannelDefaultAlias{
				{Runtime: "claude", Name: "default-claude-ignored", CompactWindow: 100000},
				{Runtime: "codex", Name: "default-codex-ignored", Args: []string{"--other"}},
				{API: "messages", Name: "default-api-ignored"},
			},
		},
	}

	hub.modelChannels = func(raw json.RawMessage) (any, error) {
		var p assistantwire.PluginsModelChannelsParams
		_ = json.Unmarshal(raw, &p)
		if strings.Contains(string(raw), "sk-hub-secret") || strings.Contains(string(raw), sealedKey) {
			t.Errorf("hub leaked key material in plugins.model_channels call: %s", string(raw))
		}
		mu.Lock()
		d := currentDesc
		mu.Unlock()
		return assistantwire.PluginsModelChannelsResult{Channels: []assistantwire.ExtensionModelChannelDescriptor{d}}, nil
	}

	// 1. Adopt all 4 legacy launchers into one live channel using replace_slots for kind=null gw_api.
	adoptBody := `{
		"extension_id": "example-gw-ext",
		"contribution_id": "unified",
		"proxy": "http://proxy.internal:8080",
		"no_proxy": "localhost",
		"replace_launchers": ["gw", "gw_api", "gw-codex", "agy-gw"],
		"replace_slots": {"gw_api": {"api": "messages"}}
	}`
	code, raw := launcherCall(t, hub, "POST", "/api/v1/execution/channels/gw/adopt-extension", adoptBody)
	if code != 200 {
		t.Fatalf("adopt-extension failed: %d %s", code, raw)
	}
	if strings.Contains(raw, "sk-hub-secret") || strings.Contains(raw, "key_sealed") {
		t.Fatalf("adopt response leaked secret: %s", raw)
	}

	// Verify channel, inherited key/scope/headers, preserved aliases/tuning, and DisplayName pass-through to aliases.
	catalog, err := s.ReadChannelCatalog(ctx)
	if err != nil || len(catalog) != 1 {
		t.Fatalf("catalog = %+v, err = %v", catalog, err)
	}
	ch := catalog[0]
	if ch.KeySealed != sealedKey || ch.HeadersSealed != sealedHeaders {
		t.Fatalf("adopt did not inherit sealed key/headers")
	}
	if ch.Share != ShareSelected || !slices.Equal(ch.ScopeMachines, []string{"box-a", "box-b"}) || ch.Proxy != "http://proxy.internal:8080" {
		t.Fatalf("operational settings not preserved: share=%s scope=%v proxy=%s", ch.Share, ch.ScopeMachines, ch.Proxy)
	}
	if ch.Extension == nil || ch.Extension.Mode != proto.ChannelExtensionLive || ch.Extension.HealthState != proto.ChannelExtensionHealthLive || ch.Extension.SnapshotVersion != "2.12.0" {
		t.Fatalf("extension binding = %+v", ch.Extension)
	}
	if ch.Quota == nil || ch.Quota.Provider != "auto" {
		t.Fatalf("quota = %+v", ch.Quota)
	}
	// Verify storedChannel.alias passes DisplayName through to storedLauncher.
	launchers := s.StoredLaunchers(ctx)
	var sawClaude, sawAPI, sawCodex, sawAgy bool
	for _, l := range launchers {
		if l.ChannelAlias != "gw" {
			continue
		}
		if l.DisplayName != "Unified Gateway" {
			t.Fatalf("alias %s DisplayName = %q, want Unified Gateway", l.Name, l.DisplayName)
		}
		switch l.Name {
		case "gw":
			sawClaude = l.CompactWindow == 420000 && l.SmallModel == "claude-haiku-5-5"
		case "gw_api":
			sawAPI = l.Kind == "api" && l.API == "messages"
		case "gw-codex":
			sawCodex = slices.Equal(l.Args, []string{"--config=model_context_window=500000", "--config=model_auto_compact_token_limit=420000"})
		case "agy-gw":
			sawAgy = l.Agent == "agy" && l.Model == "gemini-4-neon-xhigh"
		}
	}
	if !sawClaude || !sawAPI || !sawCodex || !sawAgy {
		t.Fatalf("missing or corrupted folded aliases: claude=%v api=%v codex=%v agy=%v (%+v)", sawClaude, sawAPI, sawCodex, sawAgy, launchers)
	}

	// Manually override one model's efforts via PUT so we verify field ownership preserves manual model overrides on upgrade.
	manualEdit := `{
		"base_url": "https://gw-v1.example.com",
		"display_name": "Unified Gateway",
		"share": "selected",
		"scope_machines": ["box-a", "box-b"],
		"proxy": "http://proxy.internal:8080",
		"no_proxy": "localhost",
		"endpoints": [
			{"protocol": "anthropic_messages", "base_url": "https://gw-v1.example.com", "api": true},
			{"protocol": "openai_responses", "base_url": "https://gw-v1.example.com/v1"},
			{"protocol": "gemini_native", "base_url": "https://gw-v1.example.com"}
		],
		"models": [
			{"canonical": "claude-opus-5-5", "name": "Claude Opus 5.5", "family": "claude", "efforts": ["low", "max"], "default_effort": "high", "quota_pool": "claude", "edges": [{"protocol": "anthropic_messages", "tier": "native"}]},
			{"canonical": "gemini-4-neon", "name": "Gemini 4 Neon", "family": "gemini", "efforts": ["low", "medium", "high", "xhigh"], "default_effort": "high", "quota_pool": "antigravity", "edges": [{"protocol": "gemini_native", "tier": "native"}, {"protocol": "anthropic_messages", "tier": "bridged_stable"}]}
		],
		"model_policy": {"mode": "passthrough"},
		"quota": {"source": "example-gw-ext", "provider": "auto"}
	}`
	if code, raw := launcherCall(t, hub, "PUT", "/api/v1/execution/channels/gw", manualEdit); code != 200 {
		t.Fatalf("manual edit failed: %d %s", code, raw)
	}

	// 2. Sync with unchanged snapshot_hash: must NOT bump catalog revision or add a rollback point.
	viewBefore, err := s.ChannelCatalogView(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if code, raw := launcherCall(t, hub, "POST", "/api/v1/execution/channels/gw/sync-extension", `{}`); code != 200 || !strings.Contains(raw, `"changed":false`) {
		t.Fatalf("unchanged sync = %d %s", code, raw)
	}
	viewAfterUnchanged, _ := s.ChannelCatalogView(ctx)
	if viewAfterUnchanged.Revision != viewBefore.Revision || len(viewAfterUnchanged.Rollbacks) != len(viewBefore.Rollbacks) {
		t.Fatalf("unchanged sync bumped revision/ledger: before=%d/%d after=%d/%d",
			viewBefore.Revision, len(viewBefore.Rollbacks), viewAfterUnchanged.Revision, len(viewAfterUnchanged.Rollbacks))
	}

	// 3. Plugin upgrade updates base_url, display_name, adds a new model and a new protocol/alias slot,
	// while keeping key_sealed, headers_sealed, share/scope/proxy, manual model efforts override, and old alias tuning!
	mu.Lock()
	currentDesc.Version = "2.13.0"
	currentDesc.Spec.ETag = "etag-v2"
	currentDesc.Spec.DisplayName = "Unified Gateway v2"
	currentDesc.Spec.BaseURL = "https://gw-v2.example.com"
	currentDesc.Spec.Endpoints = []proto.ChannelEndpoint{
		{Protocol: proto.ProtocolAnthropicMessages, BaseURL: "https://gw-v2.example.com", API: true},
		{Protocol: proto.ProtocolOpenAIResponses, BaseURL: "https://gw-v2.example.com/v1", API: true},
		{Protocol: proto.ProtocolGeminiNative, BaseURL: "https://gw-v2.example.com"},
	}
	currentDesc.Spec.Models = append(slices.Clone(currentDesc.Spec.Models), proto.ChannelModel{
		Canonical: "gpt-6.1-sol", Name: "GPT 6.1 Sol", Family: "gpt",
	})
	currentDesc.Spec.DefaultAliases = append(slices.Clone(currentDesc.Spec.DefaultAliases), assistantwire.ExtensionChannelDefaultAlias{
		API: "responses", Name: "gw-api-responses",
	})
	mu.Unlock()

	if _, err := s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
		Extension: "example-gw-ext",
		Event:     assistantwire.ExtensionChannelEventUpgraded,
	}); err != nil {
		t.Fatalf("syncExtensionChannels upgrade: %v", err)
	}

	catalog, _ = s.ReadChannelCatalog(ctx)
	ch = catalog[0]
	if ch.BaseURL != "https://gw-v2.example.com" || ch.DisplayName != "Unified Gateway v2" || ch.Extension.SnapshotVersion != "2.13.0" {
		t.Fatalf("upgrade did not apply plugin-authoritative fields: %+v", ch)
	}
	if ch.KeySealed != sealedKey || ch.HeadersSealed != sealedHeaders || ch.Share != ShareSelected || ch.Proxy != "http://proxy.internal:8080" {
		t.Fatalf("upgrade overwrote user/hub-owned fields!")
	}
	// Manual override on claude-opus-5-5 efforts (["low", "max"]) must survive upgrade, and new model gpt-6.1-sol is added.
	var opusEfforts []string
	var hasSol bool
	for _, m := range ch.Models {
		if m.Canonical == "claude-opus-5-5" {
			opusEfforts = m.Efforts
		}
		if m.Canonical == "gpt-6.1-sol" {
			hasSol = true
		}
	}
	if !slices.Equal(opusEfforts, []string{"low", "max"}) || !hasSol {
		t.Fatalf("model merge failed: opusEfforts=%v hasSol=%v", opusEfforts, hasSol)
	}
	// Existing alias slots kept tuning; new responses API slot added from default_aliases.
	var hasRespAlias bool
	for _, a := range ch.AliasNames {
		if a.Runtime == "claude" && (a.Name != "gw" || a.CompactWindow != 420000) {
			t.Fatalf("upgrade overwrote existing claude alias slot: %+v", a)
		}
		if a.API == "responses" && a.Name == "gw-api-responses" {
			hasRespAlias = true
		}
	}
	if !hasRespAlias {
		t.Fatalf("upgrade did not append new responses alias slot: %+v", ch.AliasNames)
	}
	viewAfterUpgrade, _ := s.ChannelCatalogView(ctx)
	if viewAfterUpgrade.Revision != viewBefore.Revision+1 {
		t.Fatalf("expected revision to advance on snapshot_hash change: got %d want %d", viewAfterUpgrade.Revision, viewBefore.Revision+1)
	}

	// 4. High-availability degraded snapshot across every failure mode:
	// NEVER deletes or clears channel; keeps v2 snapshot serving 100%.
	failureCases := []struct {
		name   string
		apply  func()
		reason proto.ChannelDegradedReason
	}{
		{
			name: "plugin crashed",
			apply: func() {
				_, _ = s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
					Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventProcessCrashed, Reason: "exit status 2 Bearer sk-secret",
				})
			},
			reason: proto.ChannelDegradedExtensionCrashed,
		},
		{
			name: "plugin disabled",
			apply: func() {
				_, _ = s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
					Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventDisabled,
				})
			},
			reason: proto.ChannelDegradedExtensionDisabled,
		},
		{
			name: "upgrade failed",
			apply: func() {
				_, _ = s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
					Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventUpgradeFailed, Reason: "health check failed",
				})
			},
			reason: proto.ChannelDegradedUpgradeFailed,
		},
		{
			name: "invalid spec rejected",
			apply: func() {
				mu.Lock()
				currentDesc.Availability = assistantwire.ExtensionChannelAvailable
				currentDesc.Spec = &assistantwire.ExtensionChannelSpec{
					BaseURL:   "https://user:pass@bad.example.com?leak=1",
					Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
				}
				mu.Unlock()
				_, _, _ = s.SyncExtensionChannel(ctx, "gw", nil)
			},
			reason: proto.ChannelDegradedInvalidSpec,
		},
		{
			name: "unconfigured",
			apply: func() {
				mu.Lock()
				currentDesc.Availability = assistantwire.ExtensionChannelUnconfigured
				currentDesc.Spec = nil
				mu.Unlock()
				_, _, _ = s.SyncExtensionChannel(ctx, "gw", nil)
			},
			reason: proto.ChannelDegradedUnconfigured,
		},
		{
			name: "rpc timeout",
			apply: func() {
				mu.Lock()
				currentDesc.Availability = assistantwire.ExtensionChannelRPCTimeout
				currentDesc.Detail = "deadline exceeded"
				currentDesc.Spec = nil
				mu.Unlock()
				_, _, _ = s.SyncExtensionChannel(ctx, "gw", nil)
			},
			reason: proto.ChannelDegradedRPCTimeout,
		},
		{
			name: "uninstall protection",
			apply: func() {
				_, _ = s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
					Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventRemoved,
				})
			},
			reason: proto.ChannelDegradedExtensionRemoved,
		},
	}
	for _, tc := range failureCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.apply()
			cat, _ := s.ReadChannelCatalog(ctx)
			if len(cat) != 1 || cat[0].BaseURL != "https://gw-v2.example.com" || cat[0].KeySealed != sealedKey || len(cat[0].Endpoints) != 3 {
				t.Fatalf("channel snapshot corrupted during %s: %+v", tc.name, cat)
			}
			ext := cat[0].Extension
			if ext.HealthState != proto.ChannelExtensionHealthCachedDegraded || ext.DegradedReason != tc.reason {
				t.Fatalf("expected cached_degraded (%s), got %+v", tc.reason, ext)
			}
			if strings.Contains(string(ext.LastError), "sk-secret") {
				t.Fatalf("last_error leaked secret: %q", ext.LastError)
			}
			// Projected launchers and catalog remain 100% available while degraded.
			if len(s.StoredLaunchers(ctx)) == 0 {
				t.Fatalf("projected launchers vanished during %s", tc.name)
			}
		})
	}

	// 5. Recovery back to live when process returns to StateRunning with a valid spec.
	mu.Lock()
	currentDesc.Availability = assistantwire.ExtensionChannelAvailable
	currentDesc.Detail = ""
	currentDesc.Spec = &assistantwire.ExtensionChannelSpec{
		ETag:        "etag-v2",
		DisplayName: "Unified Gateway v2",
		BaseURL:     "https://gw-v2.example.com",
		Auth:        "api_key",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages, BaseURL: "https://gw-v2.example.com", API: true},
			{Protocol: proto.ProtocolOpenAIResponses, BaseURL: "https://gw-v2.example.com/v1", API: true},
			{Protocol: proto.ProtocolGeminiNative, BaseURL: "https://gw-v2.example.com"},
		},
		ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyPassthrough},
		Models: []proto.ChannelModel{
			{Canonical: "claude-opus-5-5", Name: "Claude Opus 5.5", Family: "claude"},
			{Canonical: "gemini-4-neon", Name: "Gemini 4 Neon", Family: "gemini"},
			{Canonical: "gpt-6.1-sol", Name: "GPT 6.1 Sol", Family: "gpt"},
		},
		Quota: &proto.ChannelQuota{Source: "example-gw-ext", Provider: "auto"},
	}
	mu.Unlock()
	if _, err := s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
		Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventProcessRunning,
	}); err != nil {
		t.Fatalf("recovery sync: %v", err)
	}
	catalog, _ = s.ReadChannelCatalog(ctx)
	if catalog[0].Extension.HealthState != proto.ChannelExtensionHealthLive || catalog[0].Extension.DegradedReason != "" {
		t.Fatalf("expected recovery to live, got %+v", catalog[0].Extension)
	}

	// Verify GET /api/v1/execution/catalog exposes extension_source.
	if code, body := launcherCall(t, hub, "GET", "/api/v1/execution/catalog", ""); code != 200 || !strings.Contains(body, `"extension_source"`) || !strings.Contains(body, `"example-gw-ext"`) {
		t.Fatalf("catalog missing extension_source: %d %s", code, body)
	}

	// 6. Detach converts channel to manual management; subsequent extension removal does not touch it.
	if code, raw := launcherCall(t, hub, "POST", "/api/v1/execution/channels/gw/detach-extension", `{}`); code != 200 {
		t.Fatalf("detach failed: %d %s", code, raw)
	}
	_, _ = s.SyncExtensionChannels(ctx, assistantwire.ModelsExtensionChannelsChangedParams{
		Extension: "example-gw-ext", Event: assistantwire.ExtensionChannelEventRemoved,
	})
	catalog, _ = s.ReadChannelCatalog(ctx)
	if catalog[0].Extension.Mode != proto.ChannelExtensionDetached || catalog[0].Extension.HealthState != "" || catalog[0].BaseURL != "https://gw-v2.example.com" {
		t.Fatalf("detached channel altered: %+v", catalog[0].Extension)
	}
}

func TestGatewayQuotaPoolAllowsAntigravityAndAuto(t *testing.T) {
	for _, tc := range []struct {
		provider string
		want     bool
	}{
		{"claude", true},
		{"codex", true},
		{"antigravity", true},
		{"auto", true},
		{"unknown", false},
		{"", false},
	} {
		got := (GatewayQuotaPool{Source: "example-gw", Provider: tc.provider}).Valid()
		if got != tc.want {
			t.Errorf("GatewayQuotaPool(provider=%q).valid() = %v, want %v", tc.provider, got, tc.want)
		}
	}

	// Confirm PUT /api/v1/execution/channels/{name} accepts both antigravity and auto quota providers.
	_, mux := launcherTestService(t)
	for _, provider := range []string{"antigravity", "auto"} {
		body := `{"base_url":"https://gw.example.com","endpoints":[{"protocol":"anthropic_messages"},{"protocol":"gemini_native"}],"quota":{"source":"example-gw","provider":"` + provider + `"}}`
		if code, raw := launcherCall(t, mux, "PUT", "/api/v1/execution/channels/gw-"+provider, body); code != 200 {
			t.Fatalf("PUT channel quota=%s failed: %d %s", provider, code, raw)
		}
	}
}

func TestExtensionLiveChannelConcurrentSyncRace(t *testing.T) {
	s, hub, _ := modelService(t)
	ctx := context.Background()
	hub.modelChannels = func(_ json.RawMessage) (any, error) {
		return assistantwire.PluginsModelChannelsResult{
			Channels: []assistantwire.ExtensionModelChannelDescriptor{{
				Extension:    "race-ext",
				Version:      "1.0.0",
				Contribution: "gw",
				Name:         "Race GW",
				Availability: assistantwire.ExtensionChannelAvailable,
				Spec: &assistantwire.ExtensionChannelSpec{
					ETag:        "etag-race",
					DisplayName: "Race GW",
					BaseURL:     "https://race.example.com",
					Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages, API: true}},
				},
			}},
		}, nil
	}
	if err := s.AdoptExtensionChannel(ctx, "race-gw", assistantwire.AdoptExtensionChannelRequest{
		ExtensionID:    "race-ext",
		ContributionID: "gw",
	}); err != nil {
		t.Fatalf("adopt: %v", err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, _ = s.SyncExtensionChannel(ctx, "race-gw", nil)
			_, _ = s.ChannelCatalogView(ctx)
		}()
	}
	wg.Wait()
}
