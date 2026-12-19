package models

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Gap 1: launcherProvider recognizes custom ANTHROPIC_BASE_URL in launchers.zshrc, plain "claude",
// and managed Claude launchers whose Agent field defaults to "" (including channel Claude aliases).
func TestCapacityGap1_LauncherProviderAnthropicBaseURLAndManagedDefault(t *testing.T) {
	s, _ := routingRigL2(t)
	ctx := context.Background()

	putLaunchers(t, s,
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "managed-claude", BaseURL: "https://gateway-a.example.com", Model: "claude-opus-5-5"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "direct-api", Kind: "api", API: "messages", BaseURL: "https://gateway-a.example.com", Model: "claude-opus-5-5"}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "opaque-managed", Agent: ""}},
	)
	putRcLaunchersL2(t, s, map[string][]proto.Launcher{
		"m1": {
			{Name: "gw-claude", BaseURL: "https://gateway-a.example.com", Source: "zshrc"},
			{Name: "claude", Source: "zshrc"},
			{Name: "opaque-wrapper", Source: "zshrc"},
		},
	})

	for _, tc := range []struct {
		machine, launcher, want string
	}{
		{"m1", "gw-claude", "claude"},
		{"m1", "claude", "claude"},
		{"m1", "managed-claude", "claude"},
		{"m1", "direct-api", ""},
		{"m1", "opaque-managed", ""},
		{"m1", "opaque-wrapper", ""},
		{"m2", "gw-claude", ""},
	} {
		if got := s.LauncherProvider(ctx, tc.machine, tc.launcher); got != tc.want {
			t.Errorf("launcherProvider(%q, %q) = %q, want %q", tc.machine, tc.launcher, got, tc.want)
		}
	}
}

// Gap 3: gateway Claude and Codex readings are strictly decoupled on shared multi-provider gateways
// (both window readings and inventory fallback), including Provider=="auto", bridged models, and mismatch guards.
func TestCapacityGap3_GatewayClaudeAndCodexDecoupled(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("shared auto channel splits claude, codex, and bridged antigravity windows", func(t *testing.T) {
		s, d := routingRigL2(t)
		ctx := context.Background()
		if err := s.SaveChannel(ctx, proto.ChannelConfig{
			Name:    "gateway-a",
			BaseURL: "https://gateway-a.example.com",
			Endpoints: []proto.ChannelEndpoint{
				{Protocol: proto.ProtocolAnthropicMessages},
				{Protocol: proto.ProtocolOpenAIResponses},
			},
			Quota: &proto.ChannelQuota{Source: "gateway-a", Provider: "auto"},
			Models: []proto.ChannelModel{
				{Canonical: "claude-opus-5-5", QuotaPool: "claude"},
				{Canonical: "gpt-5", QuotaPool: "codex"},
				{Canonical: "gemini-4-neon", QuotaPool: "antigravity"},
			},
			LegacyBindings: []proto.LegacyChannelBinding{
				{Runtime: "claude", Alias: "gw-claude"},
				{Runtime: "codex", Alias: "gw-codex"},
			},
		}, nil); err != nil {
			t.Fatal(err)
		}

		d.accounts = []proto.UsageAccount{
			{ID: "c1", Provider: "claude", Ref: "gateway-a:acct-claude-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 90, "")}}, // exhausted
			{ID: "x1", Provider: "codex", Ref: "gateway-a:acct-codex-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 2, "")}}, // 15pp headroom
			{ID: "g1", Provider: "antigravity", Ref: "gateway-a:acct-agy-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 7, "Gemini models")}}, // 10pp headroom
		}

		claudeH := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now)
		if !claudeH.Known || claudeH.Accounts != 1 || claudeH.H != 0 || claudeH.RecoversAt == nil {
			t.Fatalf("gw-claude headroom = %+v, want known exhausted claude account", claudeH)
		}

		codexH := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "gpt-5", now)
		if !codexH.Known || codexH.Accounts != 1 || math.Abs(codexH.H-0.15) > 1e-9 {
			t.Fatalf("gw-codex headroom = %+v, want known codex account H=0.15", codexH)
		}

		bridgedH := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "gemini-4-neon", now)
		if !bridgedH.Known || bridgedH.Accounts != 1 || math.Abs(bridgedH.H-0.10) > 1e-9 {
			t.Fatalf("bridged antigravity headroom = %+v, want known antigravity account H=0.10", bridgedH)
		}
	})

	t.Run("shared auto gateway inventory fallback isolates claude from codex", func(t *testing.T) {
		s, d := routingRigL2(t)
		ctx := context.Background()
		if err := s.SaveChannel(ctx, proto.ChannelConfig{
			Name:    "gateway-a",
			BaseURL: "https://gateway-a.example.com",
			Endpoints: []proto.ChannelEndpoint{
				{Protocol: proto.ProtocolAnthropicMessages},
				{Protocol: proto.ProtocolOpenAIResponses},
			},
			Quota: &proto.ChannelQuota{Source: "gateway-a", Provider: "auto"},
			LegacyBindings: []proto.LegacyChannelBinding{
				{Runtime: "claude", Alias: "gw-claude"},
				{Runtime: "codex", Alias: "gw-codex"},
			},
		}, nil); err != nil {
			t.Fatal(err)
		}
		cool := now.Add(30 * time.Minute)
		// Codex has windows while Claude has only inventory accounts (none schedulable).
		d.accounts = []proto.UsageAccount{
			{ID: "x1", Provider: "codex", Ref: "gateway-a:acct-codex-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}},
		}
		d.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
			{Source: "gateway-a", AccountID: "acct-claude-1", Provider: "claude", Status: "cooldown", CooldownUntil: &cool},
			{Source: "gateway-a", AccountID: "acct-codex-1", Provider: "codex", Status: "active", Schedulable: true},
		}}

		claudeH := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now)
		if !claudeH.Known || claudeH.Accounts != 1 || claudeH.H != 0 || claudeH.RecoversAt == nil || !claudeH.RecoversAt.Equal(cool) {
			t.Fatalf("gw-claude inventory headroom = %+v, want exhausted until %v", claudeH, cool)
		}
		codexH := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "gpt-5", now)
		if !codexH.Known || codexH.Accounts != 1 || math.Abs(codexH.H-0.17) > 1e-9 {
			t.Fatalf("gw-codex window headroom = %+v, want known 0.17", codexH)
		}
	})

	t.Run("explicit provider quota never cross-contaminates another runtime on the same channel", func(t *testing.T) {
		s, d := routingRigL2(t)
		ctx := context.Background()
		if err := s.SaveChannel(ctx, proto.ChannelConfig{
			Name:    "gateway-a",
			BaseURL: "https://gateway-a.example.com",
			Endpoints: []proto.ChannelEndpoint{
				{Protocol: proto.ProtocolAnthropicMessages},
				{Protocol: proto.ProtocolOpenAIResponses},
			},
			Quota: &proto.ChannelQuota{Source: "gateway-a", Provider: "codex"},
			LegacyBindings: []proto.LegacyChannelBinding{
				{Runtime: "claude", Alias: "gw-claude"},
				{Runtime: "codex", Alias: "gw-codex"},
			},
		}, nil); err != nil {
			t.Fatal(err)
		}
		d.accounts = []proto.UsageAccount{
			{ID: "x1", Provider: "codex", Ref: "gateway-a:acct-codex-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}},
		}

		// gw-claude MUST NOT read gateway-a's codex accounts.
		if got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-claude", "claude-opus-5-5", now); got.Known {
			t.Fatalf("gw-claude read codex quota: %+v", got)
		}
		// gw-codex still reads its codex accounts.
		if got := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "gpt-5", now); !got.Known || math.Abs(got.H-0.17) > 1e-9 {
			t.Fatalf("gw-codex headroom = %+v, want known 0.17", got)
		}
	})
}

// Gap 4 + end-to-end: cold-start n=0 candidate is never locked out behind a tried candidate,
// and combining all four fixes routes a real multi-gateway tier by known headroom without cross-contamination.
func TestCapacityGap4_ColdStartAndAllFourGapsEndToEnd(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s, d := routingRigL2(t)
	ctx := context.Background()

	// Two launchers.zshrc Claude gateways with custom ANTHROPIC_BASE_URL.
	putRcLaunchersL2(t, s, map[string][]proto.Launcher{
		"m1": {
			{Name: "gw-a-claude", BaseURL: "https://gateway-a.example.com/v1", Source: "zshrc"},
			{Name: "gw-b-claude", BaseURL: "https://gateway-b.example.com", Source: "zshrc"},
		},
	})
	d.gatewayURLs = map[string]string{
		"gateway-a": "https://gateway-a.example.com",
		"gateway-b": "https://gateway-b.example.com",
	}

	// gateway-a: Claude is tight (12% used -> 5pp headroom), while Codex is completely unused (must NOT pollute Claude).
	// gateway-b: Claude is unused (used=0%, resets_at=nil -> 17pp start share).
	d.accounts = []proto.UsageAccount{
		{ID: "a-claude", Provider: "claude", Ref: "gateway-a:acct-1", SampledAt: now,
			Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 12, "")}},
		{ID: "a-codex", Provider: "codex", Ref: "gateway-a:acct-2", SampledAt: now,
			Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}},
		{ID: "b-claude", Provider: "claude", Ref: "gateway-b:acct-1", SampledAt: now,
			Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: 0}}},
	}

	hA := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-a-claude", "claude-opus-5-5", now)
	hB := s.CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-b-claude", "claude-opus-5-5", now)
	if !hA.Known || math.Abs(hA.H-0.05) > 1e-9 {
		t.Fatalf("gw-a-claude headroom = %+v, want known 0.05", hA)
	}
	if !hB.Known || math.Abs(hB.H-0.17) > 1e-9 {
		t.Fatalf("gw-b-claude headroom = %+v, want known 0.17", hB)
	}

	// gw-a-claude already has 3 samples; gw-b-claude is cold-start (n=0).
	// With shortagePenalty(0, t) == 0 and higher known headroom on gateway-b, gw-b-claude wins its first sample.
	prior := CandidateStats{N: 3, MinutesP50: 40, FirstPass: 1}
	choice := ScoreCandidatesWithOptions([]ScoreInput{
		{Index: 0, Launcher: "gw-a-claude", Agent: "claude", Model: "claude-opus-5-5", Usable: true, Headroom: hA, Stats: prior},
		{Index: 1, Launcher: "gw-b-claude", Agent: "claude", Model: "claude-opus-5-5", Usable: true, Headroom: hB},
	}, prior, CandidatePolicyPace, ScoreOptions{CodexFallbackOnly: true, PreferReplacementOrder: true})

	if choice.Index != 1 || choice.Reason != DispatchScore {
		t.Fatalf("choice = index %d (%s), want index 1 (%s): %+v", choice.Index, choice.Reason, DispatchScore, choice.Scores)
	}
	if ShortagePenalty(0, 40) != 0 {
		t.Fatalf("shortagePenalty(0, 40) = %v, want 0", ShortagePenalty(0, 40))
	}
}
