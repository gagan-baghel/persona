package models

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAGYCapacityCooldownIsShortModelScopedAndDoesNotPoisonHealthOrQuota(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	useHostL2(s, f)
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	ctx := context.Background()
	t0 := time.Now().UTC()

	const errText = "API error (attempt 1): transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high"
	// Bounded exponential backoff: 30s -> 60s -> 2m -> 4m -> 5m -> 5m.
	for i, want := range []time.Duration{
		30 * time.Second,
		60 * time.Second,
		2 * time.Minute,
		4 * time.Minute,
		5 * time.Minute,
		5 * time.Minute,
	} {
		turnAt := t0.Add(time.Duration(i) * time.Second)
		until, ok := s.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, turnAt, turnAt)
		if !ok {
			t.Fatalf("failure %d: cooldown not recorded", i+1)
		}
		if got := until.Sub(turnAt); got != want {
			t.Fatalf("failure %d: cooldown = %s, want %s", i+1, got, want)
		}
		// Re-observing the exact same turn must not escalate the backoff.
		dupUntil, dupOK := s.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-4-neon-high", "s1", errText, turnAt, turnAt.Add(time.Second))
		if !dupOK || !dupUntil.Equal(until) {
			t.Fatalf("duplicate observation escalated cooldown: got (%v, %v), want (%v, true)", dupUntil, dupOK, until)
		}
	}

	// Capacity cooldown never marks launcher health as failing or hard ErrKindUsageLimit.
	if h, ok := s.LauncherHealth(ctx, "l4", "agy"); ok && h.State != HealthOK {
		t.Fatalf("capacity cooldown poisoned launcher health: %+v", h)
	}
	if _, bad := s.LauncherUnusable(ctx, "l4", "agy"); bad {
		t.Fatal("capacity cooldown disabled whole agy launcher")
	}

	// Cooldown is strictly per-model: sibling model remains available.
	avail := s.AvailabilityOn("l4")
	if got := avail.CheckQuota(ctx, "agy", "gemini-4-neon-high"); got.Available || got.Reset.IsZero() {
		t.Fatalf("cooling model was admitted: %+v", got)
	}
	if got := avail.CheckQuota(ctx, "agy", "gemini-4-carbon"); !got.Available {
		t.Fatalf("sibling healthy model blocked by another model's capacity cooldown: %+v", got)
	}

	// Cooldown auto-expires without needing a probe once its deadline passes.
	if _, cooling := s.ModelCapacityCooldown(ctx, "l4", "agy", "", "gemini-4-neon-high", t0.Add(10*time.Minute)); cooling {
		t.Fatal("capacity cooldown did not expire automatically")
	}

	// A real successful settled reply clears the model's capacity cooldown without wiping a separate model's hard quota limit.
	reset := time.Now().Add(2 * time.Hour)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{
		Agent: "agy", Model: "gemini-4-carbon", Kind: ErrKindUsageLimit,
		Err: "Individual quota reached. Resets in 2h.", ResetsAt: &reset, Source: HealthSourceSession,
	})
	d := newFleetDevsT5()
	d.add("l4", "l4")
	f.setDevsT5(d)
	d.setSessions("l4", []proto.Session{{
		SessionID: "neon-ok", Launcher: "agy", Agent: "agy", Model: "gemini-4-neon-high",
		Status: proto.StatusDone, LastText: "Completed", UpdatedAt: t0.Add(20 * time.Second),
	}})
	s.LauncherLimitTurnSettled(ctx, "l4", "neon-ok")
	if _, cooling := s.ModelCapacityCooldown(ctx, "l4", "agy", "", "gemini-4-neon-high", t0.Add(21*time.Second)); cooling {
		t.Fatal("successful settled turn did not clear model capacity cooldown")
	}
	if h := healthState(s, "l4", "agy"); h.Kind != ErrKindUsageLimit {
		t.Fatalf("clearing capacity cooldown disturbed hard quota record: %+v", h)
	} else if _, blocked := h.AgyModelQuota("gemini-4-carbon"); !blocked {
		t.Fatalf("clearing capacity cooldown erased unrelated hard quota on gemini-4-carbon: %+v", h)
	}
}

func TestAGYCapacityFailoverAcrossAccountsCandidatesAndHighWatermarkContinuation(t *testing.T) {
	ctx := context.Background()
	s, f := pickerServiceL2(t, map[string]ModelTier{
		"high": {
			Candidates: []TierCandidate{
				{Launcher: "agy", Model: "gemini-4-neon-high"},
				{Launcher: "agy-backup", Model: "gemini-4-neon-high"},
				{Launcher: "agy", Model: "gemini-4-carbon"},
			},
			CandidatePolicy: CandidatePolicyOrdered,
		},
	})
	f.launcherList = []proto.Launcher{
		{Name: "agy", Agent: "agy", Source: "agy", QuotaScope: proto.RuntimeQuotaScope("agy", "agy")},
		{Name: "agy-backup", Agent: "agy"},
	}
	d := newFleetDevsT5()
	d.add("server", "server")
	f.setDevsT5(d)
	now := time.Now().UTC()

	// 1. Primary AGY hits 503 No capacity on gemini-4-neon-high -> picks agy-backup with capacity detour note.
	const errText = "API error (attempt 1): transport error (Unavailable, HTTP 503): No capacity available for model gemini-4-neon-high"
	s.RecordModelCapacityCooldownAt(ctx, "server", "agy", proto.RuntimeQuotaScope("agy", "agy"), "gemini-4-neon-high", "s1", errText, now, now)
	pick, err := s.PickTierCandidate(ctx, "high", TierFacts{Machine: "server", TaskDispatch: true})
	if err != nil {
		t.Fatalf("PickTierCandidate: %v", err)
	}
	if pick.Tier.Launcher != "agy-backup" || pick.Tier.Model != "gemini-4-neon-high" {
		t.Fatalf("expected failover to agy-backup/gemini-4-neon-high, got %s/%s", pick.Tier.Launcher, pick.Tier.Model)
	}
	if pick.QuotaBlocked || !strings.Contains(pick.QuotaNote, "agy-backup") || !strings.Contains(pick.QuotaNote, "agy") {
		t.Fatalf("unexpected capacity detour note: blocked=%v note=%q", pick.QuotaBlocked, pick.QuotaNote)
	}
	if switched, _ := pick.Args["capacity_switched"].(bool); !switched {
		t.Fatalf("expected capacity_switched=true in args, got %+v", pick.Args)
	}

	// 2. Secondary AGY also hits 503 on gemini-4-neon-high -> falls over to sibling model gemini-4-carbon on agy.
	s.RecordModelCapacityCooldownAt(ctx, "server", "agy-backup", "", "gemini-4-neon-high", "s2", errText, now, now)
	pick, err = s.PickTierCandidate(ctx, "high", TierFacts{Machine: "server", TaskDispatch: true})
	if err != nil {
		t.Fatalf("PickTierCandidate sibling model: %v", err)
	}
	if pick.Tier.Launcher != "agy" || pick.Tier.Model != "gemini-4-carbon" {
		t.Fatalf("expected failover to agy/gemini-4-carbon, got %s/%s", pick.Tier.Launcher, pick.Tier.Model)
	}

	// 3. All candidates in capacity cooldown -> surfaces capacity-queued block with earliest retry ETA.
	s.RecordModelCapacityCooldownAt(ctx, "server", "agy", proto.RuntimeQuotaScope("agy", "agy"), "gemini-4-carbon", "s3", errText, now, now)
	pick, err = s.PickTierCandidate(ctx, "high", TierFacts{Machine: "server", TaskDispatch: true})
	if err != nil {
		t.Fatalf("PickTierCandidate all cooling: %v", err)
	}
	if !pick.QuotaBlocked {
		t.Fatalf("expected QuotaBlocked when all candidates are cooling down: %+v", pick)
	}
	if queued, _ := pick.Args["capacity_queued"].(bool); !queued {
		t.Fatalf("expected capacity_queued=true in args, got %+v", pick.Args)
	}
	if note, blocked := pick.QuotaExplanation(i18n.En, now); !blocked || !strings.Contains(note, "Queued for capacity") {
		t.Fatalf("unexpected all-cooling English note: blocked=%v note=%q", blocked, note)
	}

	// 4. Clear capacity cooldowns; simulate usage/windows.json 5h Gemini window at 90.3% used (reset in 1h < 2h)
	// on primary agy while agy-backup has fresh Gemini capacity -> continuation rotates to agy-backup!
	s.ClearModelCapacityCooldown(ctx, "server", "agy", proto.RuntimeQuotaScope("agy", "agy"), "gemini-4-neon-high", time.Time{})
	s.ClearModelCapacityCooldown(ctx, "server", "agy-backup", "", "gemini-4-neon-high", time.Time{})
	s.ClearModelCapacityCooldown(ctx, "server", "agy", proto.RuntimeQuotaScope("agy", "agy"), "gemini-4-carbon", time.Time{})
	d.accounts = []proto.UsageAccount{
		{
			Provider: "antigravity", Local: true, Origin: "server/source/runtime:agy:primary", CodexAccountKey: "primary", SampledAt: now,
			Windows: []proto.UsageWindow{
				paceAt(now, "5h", 300, time.Hour, 90.3, "Gemini models"),
			},
		},
		{
			Provider: "antigravity", Local: true, Origin: "server/source/" + proto.AgyLauncherUsageSource("agy-backup"), SampledAt: now,
			Windows: []proto.UsageWindow{
				paceAt(now, "5h", 300, 4*time.Hour, 10.0, "Gemini models"),
			},
		},
	}
	contPick, err := s.PickTierCandidate(ctx, "high", TierFacts{
		Machine: "server", TaskDispatch: true,
		Keep: &TierKeep{
			Prev: TaskDispatch{Tier: "high", Candidate: 0, Launcher: "agy", Model: "gemini-4-neon-high"},
		},
	})
	if err != nil {
		t.Fatalf("continuation PickTierCandidate: %v", err)
	}
	if contPick.Tier.Launcher != "agy-backup" || contPick.Reason != DispatchSwitched {
		t.Fatalf("expected high-watermark continuation to switch to agy-backup, got launcher=%s reason=%s args=%+v", contPick.Tier.Launcher, contPick.Reason, contPick.Args)
	}
	if hw, _ := contPick.Args["high_watermark"].(bool); !hw {
		t.Fatalf("expected high_watermark=true in switch args, got %+v", contPick.Args)
	}
}

func TestOtherHealthyModelSkipsCoolingOutOfQuotaAndCustomModels(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	useHostL2(s, f)
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	f.agentModels = map[string][]proto.AgentModel{
		"agy": {
			{ID: "gemini-pro-high", Aliases: []string{"gemini-pro"}},
			{ID: "gemini-flash", Default: true},
			{ID: "claude-sonnet"},
			{ID: "typed-custom", Custom: true},
		},
	}
	ctx := context.Background()
	now := time.Now().UTC()

	// Default healthy model is preferred first.
	if got := s.OtherHealthyModel(ctx, "l4", "agy", "", "gemini-pro", now); got != "gemini-flash" {
		t.Fatalf("OtherHealthyModel initial = %q, want gemini-flash", got)
	}
	// Capacity cooldown excludes gemini-flash -> falls back to claude-sonnet.
	s.RecordModelCapacityCooldownAt(ctx, "l4", "agy", "", "gemini-flash", "s1",
		"HTTP 503: No capacity available for model gemini-flash", now, now)
	if got := s.OtherHealthyModel(ctx, "l4", "agy", "", "gemini-pro-high", now); got != "claude-sonnet" {
		t.Fatalf("OtherHealthyModel after cooldown = %q, want claude-sonnet", got)
	}
	// Hard quota exhaustion excludes claude-sonnet too -> custom row is never selected, returns "".
	reset := now.Add(time.Hour)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{
		Agent: "agy", Model: "claude-sonnet", Kind: ErrKindUsageLimit,
		Err: "Individual quota reached. Resets in 1h.", ResetsAt: &reset, Source: HealthSourceSession,
	})
	if got := s.OtherHealthyModel(ctx, "l4", "agy", "", "gemini-pro-high", now); got != "" {
		t.Fatalf("OtherHealthyModel with no healthy alternative = %q, want empty", got)
	}
}
