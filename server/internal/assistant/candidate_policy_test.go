//go:build !assistant_shard || assistant_models

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func policyTier(policy string) models.ModelTier {
	return models.ModelTier{
		Launcher:        "claude",
		Model:           "m0",
		Description:     "Development",
		CandidatePolicy: policy,
		Candidates: []models.TierCandidate{
			{Launcher: "claude", Model: "m0"},
			{Launcher: "codex", Model: "m1"},
		},
	}
}

func policyService(t *testing.T) (*Service, *fleetDevs, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{{Name: "claude"}, {Name: "codex"}}
	s := newTestService(t, f)
	now := time.Now().UTC()
	d := newFleetDevs()
	d.accounts = []proto.UsageAccount{{
		ID: "claude-policy", Provider: "claude", SampledAt: now,
		Windows: []proto.UsageWindow{
			paceAt(now, "5h", 300, time.Hour, 5, ""),
			paceAt(now, "7d", 10080, 4*24*time.Hour, 55, ""),
		},
	}}
	s.devs = d
	s.models().RecordHealth(context.Background(), "server", "claude", models.HealthResult{Ok: true, Agent: "claude", Source: models.HealthSourceCheck})
	s.models().RecordHealth(context.Background(), "server", "codex", models.HealthResult{Ok: true, Agent: "codex", Source: models.HealthSourceCheck})
	putTierProfiles(t, s, "economy", map[string]models.ModelTier{
		"ordered": policyTier(models.CandidatePolicyOrdered),
		"pace":    policyTier(""),
	}, nil)
	return s, d, f
}

func TestOrderedTierPickSkipsUnhealthyAndCoolingCandidates(t *testing.T) {
	t.Run("unhealthy", func(t *testing.T) {
		s, _, _ := policyService(t)
		ctx := context.Background()
		s.models().RecordHealth(ctx, "server", "claude", models.HealthResult{Err: "401 invalid key", Source: models.HealthSourceCheck})
		pick, err := s.models().PickTierCandidate(ctx, "ordered", models.TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 1 || pick.Reason != models.DispatchUnavailable {
			t.Fatalf("unhealthy candidate pick = %+v, want candidate 1 unavailable", pick)
		}
	})

	t.Run("gateway pool cooling down", func(t *testing.T) {
		s, d, f := policyService(t)
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "gw-claude"})
		now := time.Now().UTC()
		cool := now.Add(30 * time.Minute)
		d.gateways = proto.GatewayAccounts{Accounts: []proto.GatewayAccount{{
			Source: "pool-a", AccountID: "1", Provider: "claude", Status: "cooldown", CooldownUntil: &cool,
		}}}
		withLauncherGroups(s, models.LauncherGroup{Name: "gateway", Launchers: []string{"gw-claude"}, Cap: 2,
			QuotaPool: &models.GatewayQuotaPool{Source: "pool-a", Provider: "claude"}})
		putTierProfiles(t, s, "economy", map[string]models.ModelTier{"ordered": {
			Launcher: "gw-claude", Model: "m0", CandidatePolicy: models.CandidatePolicyOrdered,
			Candidates: []models.TierCandidate{{Launcher: "gw-claude", Model: "m0"}, {Launcher: "codex", Model: "m1"}},
		}}, nil)
		pick, err := s.models().PickTierCandidate(context.Background(), "ordered", models.TierFacts{Machine: "server"})
		if err != nil {
			t.Fatal(err)
		}
		if pick.Candidate != 1 || pick.Reason != models.DispatchQuota || len(pick.Scores) != 2 ||
			pick.Scores[0].Headroom.H != 0 || pick.Scores[0].Headroom.RecoversAt == nil {
			t.Fatalf("cooling pool pick = %+v, want candidate 1 quota", pick)
		}
	})
}

func TestCandidatePolicyPersonaSettings(t *testing.T) {
	s, _, _ := policyService(t)
	ctx := context.Background()
	if _, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"ordered","candidate_policy":"fastest","profiles":["economy"]}`)); err == nil {
		t.Fatal("invalid candidate policy was accepted")
	}
	change, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"pace","candidate_policy":"ordered","profiles":["economy"]}`))
	if err != nil {
		t.Fatal(err)
	}
	after := change.profileAfter["economy"].Tiers["pace"]
	if after.CandidatePolicy != models.CandidatePolicyOrdered || !strings.Contains(change.cardText(i18n.En), i18n.T(i18n.En, "assistant-model_profiles.candidate_policy_ordered")) {
		t.Fatalf("persona_settings proposal = %+v, card %q", after, change.cardText(i18n.En))
	}
	reset, err := s.setModelTiers(ctx, json.RawMessage(`{"tier":"ordered","candidate_policy":"pace","profiles":["economy"]}`))
	if err != nil || reset.profileAfter["economy"].Tiers["ordered"].CandidatePolicy != "" {
		t.Fatalf("persona_settings pace reset = %+v (%v)", reset, err)
	}
	out, err := s.getModelTiers(ctx)
	if err != nil || !strings.Contains(out, "[ordered candidates]") {
		t.Fatalf("get tiers = %q (%v)", out, err)
	}
}
