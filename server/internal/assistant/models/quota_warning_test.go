package models

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// quotaWarningJSON is the warning as the tools show it, without recovers_at (checked on its own where it matters).
func quotaWarningJSON(t *testing.T, policy string, h candidateHeadroom, now time.Time) string {
	t.Helper()
	w, ok := BuildProfileQuotaWarning("launcher", "model", policy, h, now)
	if !ok {
		return ""
	}
	w.RecoversAt = ""
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestBuildProfileQuotaWarningFromWindows(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { t := now.Add(d); return &t }
	account := func(id string, windows ...proto.UsageWindow) proto.UsageAccount {
		return proto.UsageAccount{ID: id, Provider: "claude", Windows: windows}
	}
	const prefix = `{"launcher":"launcher","model":"model","percent":0,`
	for _, tc := range []struct {
		name     string
		policy   string
		accounts []proto.UsageAccount
		want     string
	}{{
		// A week one day in, a quarter used: ahead of pace, so no dispatch headroom, with three quarters still left.
		// The 5 h window still has headroom, so the 7 d window is the tightest.
		name:   "ahead of pace with quota left",
		policy: CandidatePolicyPace,
		accounts: []proto.UsageAccount{account("a",
			proto.UsageWindow{Label: "5h", UsedPercent: 10, ResetsAt: at(4 * time.Hour)},
			proto.UsageWindow{Label: "7d", UsedPercent: 25, ResetsAt: at(6 * 24 * time.Hour)})},
		want: prefix + `"basis":"pace_headroom","used_percent":25,"remaining_percent":75,"pace_deficit_pp":12.1}`,
	}, {
		name:     "exhausted",
		policy:   CandidatePolicyPace,
		accounts: []proto.UsageAccount{account("a", proto.UsageWindow{Label: "5h", UsedPercent: 100, ResetsAt: at(2 * time.Hour)})},
		want:     prefix + `"basis":"pace_headroom","used_percent":100,"remaining_percent":0,"pace_deficit_pp":49}`,
	}, {
		name:     "ordered policy at its reserve",
		policy:   CandidatePolicyOrdered,
		accounts: []proto.UsageAccount{account("a", proto.UsageWindow{Label: "7d", UsedPercent: 95, ResetsAt: at(48 * time.Hour)})},
		want:     prefix + `"basis":"reserve_headroom","used_percent":95,"remaining_percent":5}`,
	}, {
		// The same reset: the account least past its reserve line.
		name:   "ordered tie takes the smallest deficit",
		policy: CandidatePolicyOrdered,
		accounts: []proto.UsageAccount{
			account("a", proto.UsageWindow{Label: "7d", UsedPercent: 95, ResetsAt: at(48 * time.Hour)}),
			account("b", proto.UsageWindow{Label: "7d", UsedPercent: 92, ResetsAt: at(48 * time.Hour)}),
		},
		want: prefix + `"basis":"reserve_headroom","used_percent":92,"remaining_percent":8}`,
	}, {
		name:   "healthy",
		policy: CandidatePolicyPace,
		accounts: []proto.UsageAccount{
			account("a", proto.UsageWindow{Label: "5h", UsedPercent: 5, ResetsAt: at(4 * time.Hour)}),
		},
	}, {
		name:     "unknown",
		policy:   CandidatePolicyPace,
		accounts: []proto.UsageAccount{account("a", proto.UsageWindow{Label: "5h", UsedPercent: 100})},
	}, {
		name:   "stale",
		policy: CandidatePolicyPace,
		accounts: []proto.UsageAccount{{ID: "a", Provider: "claude", Stale: true,
			Windows: []proto.UsageWindow{{Label: "5h", UsedPercent: 100, ResetsAt: at(time.Hour)}}}},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			h := headroomOfFor(tc.accounts, "claude", "", now, tc.policy)
			if got := quotaWarningJSON(t, tc.policy, h, now); got != tc.want {
				t.Errorf("warning:\ngot  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestBuildProfileQuotaWarningTakesTheAccountThatRecoversFirst(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	reset := now.Add(4 * time.Hour)
	// Both are past an hour's pace share (17 points): 80 used recovers at 4.7 h of 5, 50 used at 2.9 h.
	h := headroomOfFor([]proto.UsageAccount{
		{ID: "late", Provider: "claude", Windows: []proto.UsageWindow{{Label: "5h", UsedPercent: 80, ResetsAt: &reset}}},
		{ID: "early", Provider: "claude", Windows: []proto.UsageWindow{{Label: "5h", UsedPercent: 50, ResetsAt: &reset}}},
	}, "claude", "", now, CandidatePolicyPace)
	w, ok := BuildProfileQuotaWarning("launcher", "", CandidatePolicyPace, h, now)
	if !ok || h.RecoversAt == nil {
		t.Fatalf("no warning: %+v", h)
	}
	window := 5 * time.Hour
	recovers := reset.Add(-window).Add(time.Duration(50.0 / 85 * float64(window)))
	if d := h.RecoversAt.Sub(recovers); d < -time.Second || d > time.Second || w.RecoversAt != h.RecoversAt.Format(time.RFC3339Nano) {
		t.Errorf("recovers_at = %s (headroom %s), want about %s", w.RecoversAt, h.RecoversAt, recovers)
	}
	if w.UsedPercent == nil || *w.UsedPercent != 50 || *w.RemainingPercent != 50 || *w.PaceDeficitPP != 33 {
		t.Errorf("observed the wrong account: %+v", w)
	}
}

func TestBuildProfileQuotaWarningFallbacksInventNoUse(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	recovers := now.Add(time.Hour)
	const want = `{"launcher":"launcher","model":"model","percent":0,"basis":"capacity"}`
	for name, h := range map[string]candidateHeadroom{
		"capacity": capacityHeadroom(proto.CapacitySnapshot{Providers: []proto.ProviderCapacity{
			{Provider: "claude", Accounts: 2, EarliestRecovery: &recovers},
		}}, "claude"),
		"inventory": inventoryHeadroom(proto.GatewayAccounts{Accounts: []proto.GatewayAccount{
			{Source: "pool-a", Provider: "claude", Status: "cooldown", CooldownUntil: &recovers},
		}}, GatewayQuotaPool{Source: "pool-a", Provider: "claude"}, "model", now),
	} {
		for _, policy := range []string{CandidatePolicyPace, CandidatePolicyOrdered} {
			if got := quotaWarningJSON(t, policy, h, now); got != want {
				t.Errorf("%s %s:\ngot  %s\nwant %s", name, policy, got, want)
			}
		}
		if w, _ := BuildProfileQuotaWarning("launcher", "model", CandidatePolicyPace, h, now); w.RecoversAt != recovers.Format(time.RFC3339Nano) {
			t.Errorf("%s recovers_at = %q", name, w.RecoversAt)
		}
	}
}

// The candidates route serializes candidateHeadroom: the observed window stays out of its JSON.
func TestCandidateHeadroomJSONKeepsItsShape(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	h := headroomOfFor([]proto.UsageAccount{
		{ID: "a", Provider: "claude", Windows: []proto.UsageWindow{{Label: "5h", UsedPercent: 100, ResetsAt: &reset}}},
	}, "claude", "", now, CandidatePolicyPace)
	if !h.limit.ok {
		t.Fatalf("no observed window: %+v", h)
	}
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"known":true,"h":0,"percent":0,"stale":false,"accounts":1,"recovers_at":"` + reset.Format(time.RFC3339Nano) + `"}`
	if string(raw) != want || strings.Contains(string(raw), "used") {
		t.Errorf("headroom JSON:\ngot  %s\nwant %s", raw, want)
	}
}
