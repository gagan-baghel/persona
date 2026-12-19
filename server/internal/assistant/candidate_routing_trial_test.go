//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/proto"
)

// Four candidate-routing regressions (#17011), each on synthetic data, and a synthetic replay of fifteen dev
// dispatches.

// Defect 3: a quota_pool launcher counts only its gateway's accounts, never a computer's own subscription of the provider.
func TestPoolHeadroomReadsOnlyThePoolsAccounts(t *testing.T) {
	s, d := routingRig(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	withLauncherGroups(s, models.LauncherGroup{Name: "gw", Launchers: []string{"gw-codex"}, Cap: 2,
		QuotaPool: &models.GatewayQuotaPool{Source: "pool-a", Provider: "codex"}})
	local := proto.UsageAccount{ID: "local", Provider: "codex", Local: true, SampledAt: now,
		Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}}
	pooled := proto.UsageAccount{ID: "gw", Provider: "codex", Ref: "pool-a:acct-1", Sources: []string{"Pool A"}, SampledAt: now,
		Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 10, "")}}
	other := proto.UsageAccount{ID: "gw-b", Provider: "codex", Ref: "pool-b:acct-1", Sources: []string{"Pool B"}, SampledAt: now,
		Windows: []proto.UsageWindow{paceAt(now, "5h", 300, time.Hour, 0, "")}}
	d.accounts = []proto.UsageAccount{local, pooled, other}
	got := s.models().CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "gpt", now)
	if !got.Known || got.Accounts != 1 || math.Abs(got.H-0.07) > 1e-9 {
		t.Fatalf("pool headroom = %+v, want only pool-a's 7 points", got)
	}
	// Without the pool's rows the local subscription is still not read.
	d.accounts = []proto.UsageAccount{local}
	if got := s.models().CandidateHeadroomAt(ctx, d.accounts, "m1", "gw-codex", "gpt", now); got.Known {
		t.Fatalf("a computer's own subscription read as the pool: %+v", got)
	}
}

// Defect 3: a pool whose accounts carry no window numbers is judged from the gateway's account list.
func TestPoolHeadroomFallsBackToTheInventory(t *testing.T) {
	s, d := routingRig(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 26, 7, 35, 0, 0, time.UTC)
	withLauncherGroups(s, models.LauncherGroup{Name: "gw", Launchers: []string{"gw-claude"}, Cap: 2,
		QuotaPool: &models.GatewayQuotaPool{Source: "pool-a", Provider: "claude"}})
	cool := now.Add(40 * time.Minute)
	reset := now.Add(3 * time.Hour)
	d.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
		{Source: "pool-a", AccountID: "1", Provider: "claude", Status: "active", Schedulable: true},
		{Source: "pool-a", AccountID: "2", Provider: "claude", Status: "active", Schedulable: true},
		{Source: "pool-a", AccountID: "3", Provider: "claude", Status: "cooldown", CooldownUntil: &cool},
		// switched off
		{Source: "pool-a", AccountID: "4", Provider: "claude", Status: "disabled", Schedulable: true},
		// another provider
		{Source: "pool-a", AccountID: "5", Provider: "codex", Status: "active", Schedulable: true},
		// another gateway
		{Source: "pool-b", AccountID: "6", Provider: "claude", Status: "active", Schedulable: true},
	}}
	got := s.models().CandidateHeadroomAt(ctx, nil, "m1", "gw-claude", "claude-opus-5-5", now)
	if !got.Known || got.Accounts != 3 || math.Abs(got.H-2*0.17) > 1e-9 || got.RecoversAt != nil {
		t.Fatalf("inventory headroom = %+v, want two schedulable accounts' start share", got)
	}
	// All unschedulable: none, recovering at the nearest cooldown end or window reset.
	d.gateways.Accounts = []proto.GatewayAccount{
		{Source: "pool-a", AccountID: "3", Provider: "claude", Status: "cooldown", CooldownUntil: &cool},
		{Source: "pool-a", AccountID: "7", Provider: "claude", Status: "exhausted", Windows: []proto.GatewayWindow{{Kind: "five_hour", ResetsAt: &reset}}},
	}
	got = s.models().CandidateHeadroomAt(ctx, nil, "m1", "gw-claude", "claude-opus-5-5", now)
	if !got.Known || got.H != 0 || got.RecoversAt == nil || !got.RecoversAt.Equal(cool) {
		t.Fatalf("saturated pool = %+v, want none until %v", got, cool)
	}
	// Every account stale: unknown, never full.
	d.gateways.Accounts = []proto.GatewayAccount{{Source: "pool-a", AccountID: "1", Provider: "claude", Status: "active", Schedulable: true, Stale: true}}
	if got := s.models().CandidateHeadroomAt(ctx, nil, "m1", "gw-claude", "claude-opus-5-5", now); got.Known || !got.Stale {
		t.Fatalf("stale pool = %+v", got)
	}
}
