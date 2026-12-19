//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

// A launcher defined in launchers.zshrc with custom ANTHROPIC_BASE_URL maps to its gateway quota pool
// (via usage gateway URL, channel BaseURL, or admission group sibling BaseURL) without leaking local
// subscriptions or official api.anthropic.com endpoints.
func TestCapacityGap1_AnthropicBaseURLMapsToGatewayPool(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	t.Run("maps via usage gateway source URL and works through dispatchHeadroom with quota scope", func(t *testing.T) {
		s, d := routingRig(t)
		ctx := context.Background()
		putRcLaunchers(t, s, map[string][]proto.Launcher{
			"m1": {
				{Name: "gw-claude", BaseURL: "https://gateway-a.example.com/v1", Source: "zshrc"},
				{Name: "official-claude", BaseURL: "https://api.anthropic.com", Source: "zshrc"},
			},
		})
		d.gatewayURLs = map[string]string{
			"gateway-a": "https://gateway-a.example.com",
			"gateway-b": "https://gateway-b.example.com",
		}
		d.accounts = []proto.UsageAccount{
			{ID: "local-1", Provider: "claude", Local: true, SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 95, "")}},
			{ID: "gw-a-1", Provider: "claude", Ref: "gateway-a:acct-1", Sources: []string{"Gateway A"}, SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 5, "")}},
			{ID: "gw-b-1", Provider: "claude", Ref: "gateway-b:acct-1", Sources: []string{"Gateway B"}, SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}},
		}

		// gw-claude maps strictly to gateway-a (12pp = 0.12), ignoring exhausted local and gateway-b.
		got := s.models().DispatchHeadroom(ctx, models.TierCandidate{Launcher: "gw-claude", Model: "claude-opus-5-5"}, "scope-1", d.accounts, "m1", now, models.CandidatePolicyPace)
		if !got.Known || got.Accounts != 1 || math.Abs(got.H-0.12) > 1e-9 {
			t.Fatalf("gw-claude headroom = %+v, want known 1 account H=0.12", got)
		}

		// Official api.anthropic.com is never bound to a third-party gateway pool.
		if _, ok := s.models().GatewayPoolFor(ctx, "m1", "official-claude"); ok {
			t.Fatal("official api.anthropic.com must not map to a gateway pool")
		}
	})

	t.Run("maps via channel BaseURL and falls back to gateway inventory when windows are absent", func(t *testing.T) {
		s, d := routingRig(t)
		ctx := context.Background()
		if err := s.models().SaveChannel(ctx, proto.ChannelConfig{
			Name:      "gateway-a",
			BaseURL:   "https://gateway-a.example.com",
			Endpoints: []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
			Quota:     &proto.ChannelQuota{Source: "gateway-a", Provider: "auto"},
		}, nil); err != nil {
			t.Fatal(err)
		}
		putRcLaunchers(t, s, map[string][]proto.Launcher{
			"m1": {{Name: "alias-claude", BaseURL: "https://gateway-a.example.com/v1/messages", Source: "zshrc"}},
		})
		d.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
			{Source: "gateway-a", AccountID: "acct-1", Provider: "claude", Status: "active", Schedulable: true},
			{Source: "gateway-a", AccountID: "acct-2", Provider: "codex", Status: "active", Schedulable: true},
		}}

		got := s.models().CandidateHeadroomAt(ctx, nil, "m1", "alias-claude", "claude-opus-5-5", now)
		if !got.Known || got.Accounts != 1 || math.Abs(got.H-0.17) > 1e-9 {
			t.Fatalf("channel BaseURL headroom = %+v, want known 1 claude account H=0.17", got)
		}
	})

	t.Run("maps via admission group sibling launcher BaseURL", func(t *testing.T) {
		s, d := routingRig(t)
		ctx := context.Background()
		putLaunchers(t, s, models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "managed-gw", BaseURL: "https://gateway-a.example.com", Model: "claude-opus-5-5",
		}})
		putRcLaunchers(t, s, map[string][]proto.Launcher{
			"m1": {{Name: "shell-gw", BaseURL: "https://gateway-a.example.com/v1", Source: "zshrc"}},
		})
		withLauncherGroups(s, models.LauncherGroup{
			Name:      "gw-group",
			Launchers: []string{"managed-gw"},
			Cap:       2,
			QuotaPool: &models.GatewayQuotaPool{Source: "gateway-a", Provider: "claude"},
		})
		d.accounts = []proto.UsageAccount{
			{ID: "acct-1", Provider: "claude", Ref: "gateway-a:acct-1", SampledAt: now,
				Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 7, "")}},
		}

		got := s.models().CandidateHeadroomAt(ctx, d.accounts, "m1", "shell-gw", "claude-opus-5-5", now)
		if !got.Known || got.Accounts != 1 || math.Abs(got.H-0.10) > 1e-9 {
			t.Fatalf("admission sibling BaseURL headroom = %+v, want known 1 account H=0.10", got)
		}
	})
}
