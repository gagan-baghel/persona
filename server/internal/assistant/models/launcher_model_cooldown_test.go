package models

import (
	"testing"
	"time"
)

func TestAGYQuotaWarningRecordsModelResetAndCooldown(t *testing.T) {
	for _, line := range []string{
		"⚠ " + agyThirdPartyQuotaWords,
		"⚠️ RESOURCE_EXHAUSTED (code 429): " + agyThirdPartyQuotaWords,
		"⚠ Individual quota reached. Resets in 5h38m11s.",
	} {
		t.Run(line, func(t *testing.T) {
			host := newHealthCleanupHost(t)
			at := time.Now().UTC().Truncate(time.Second)
			const model = "claude-sonnet"
			New(host).RecordHealth(t.Context(), "worker", "agy", HealthResult{
				Agent: "agy", Model: model, Err: line, At: at, Source: HealthSourceCheck,
			})
			h, ok := New(host).LauncherHealth(t.Context(), "worker", "agy")
			if !ok || !h.AgyQuota() || h.RepairNow() {
				t.Fatalf("expected a recorded usage limit with no repair, got %+v", h)
			}
			wantReset := at.Add(5*time.Hour + 38*time.Minute + 11*time.Second)
			if reset, limited := h.AgyModelQuota(model); !limited || reset == nil || !reset.Equal(wantReset) {
				t.Fatalf("model quota = (%v, %v), want (%v, true)", reset, limited, wantReset)
			}
			if _, limited := h.AgyModelQuota("gemini"); limited {
				t.Fatal("quota warning disabled a sibling model")
			}
			cooldown := h.ModelCooldowns["model:"+model]
			if cooldown.Failures != 1 || !cooldown.CheckedAt.Equal(at) || cooldown.Delay() != AgyQuotaCooldownInitial {
				t.Fatalf("unexpected first cooldown: %+v", cooldown)
			}
		})
	}
}

func TestAGYQuotaCooldownChoosesDueModelWithoutUsingReset(t *testing.T) {
	now := time.Now()
	reset := now.Add(48 * time.Hour)
	h := LauncherHealth{Launcher: "agy", Kind: ErrKindUsageLimit, State: HealthFailing, CheckedAt: now, ResetsAt: &reset,
		LimitModels: []string{"model:carbon", "model:hydrogen"}, ModelCooldowns: map[string]modelQuotaCooldown{
			"model:carbon": {Failures: 4, CheckedAt: now}, "model:hydrogen": {Failures: 1, CheckedAt: now.Add(-16 * time.Minute)}}}
	if model, due := h.AgyQuotaProbe(now); !due || model != "hydrogen" {
		t.Fatalf("probe=%q due=%v", model, due)
	}
}

func TestAGYStaleUsageLimitFoldUpdatesModelCooldown(t *testing.T) {
	host := newHealthCleanupHost(t)
	host.standalone = true
	c := New(host)
	ctx := t.Context()

	now := time.Now().UTC().Truncate(time.Second)
	t0 := now.Add(-6 * time.Minute)
	t1 := now.Add(-2 * time.Minute)
	t2 := now.Add(-1 * time.Minute)

	first := c.RecordHealth(ctx, "worker", "agy", HealthResult{
		Agent: "agy", Model: "model-a", Err: "usage limit reached", At: t0, Source: HealthSourceCheck,
	})
	obs := first

	// Another model updates the record while model-a's recovery probe is in flight, advancing Rev.
	c.RecordHealth(ctx, "worker", "agy", HealthResult{
		Agent: "agy", Model: "model-b", Err: "usage limit reached", At: t1, Source: HealthSourceSession,
	})

	// Stale probe for already-limited model-a fails again with ErrKindUsageLimit.
	afterA := c.RecordHealth(ctx, "worker", "agy", HealthResult{
		Agent: "agy", Model: "model-a", Err: "usage limit reached", At: t2, Source: HealthSourceCheck, Observed: &obs,
	})
	cdA, ok := afterA.ModelCooldowns["model:model-a"]
	if !ok || cdA.Failures != 2 || !cdA.CheckedAt.Equal(t2) {
		t.Fatalf("stale model-a cooldown = (%+v, %v), want Failures=2 CheckedAt=%v", cdA, ok, t2)
	}
	if model, due := afterA.AgyQuotaProbe(t2); due {
		t.Fatalf("expected model-a to back off after stale usage-limit failure, got due model=%q", model)
	}

	// Stale probe for a newly limited model-c folds into LimitModels and initializes its ModelCooldowns entry.
	afterC := c.RecordHealth(ctx, "worker", "agy", HealthResult{
		Agent: "agy", Model: "model-c", Err: "usage limit reached", At: t2, Source: HealthSourceCheck, Observed: &obs,
	})
	cdC, ok := afterC.ModelCooldowns["model:model-c"]
	if !ok || cdC.Failures != 1 || !cdC.CheckedAt.Equal(t2) {
		t.Fatalf("stale model-c cooldown = (%+v, %v), want Failures=1 CheckedAt=%v", cdC, ok, t2)
	}

	// An older out-of-order stale failure must not rewind model-a's newer cooldown timestamp.
	afterOld := c.RecordHealth(ctx, "worker", "agy", HealthResult{
		Agent: "agy", Model: "model-a", Err: "usage limit reached", At: t0, Source: HealthSourceCheck, Observed: &obs,
	})
	if got := afterOld.ModelCooldowns["model:model-a"]; got.Failures != 2 || !got.CheckedAt.Equal(t2) {
		t.Fatalf("out-of-order stale failure mutated newer cooldown: %+v", got)
	}
}

func TestAGYHealthRoundDelayMatchesAgyQuotaProbe(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("missing cooldown entry in LimitFamilies is scheduled", func(t *testing.T) {
		host := newHealthCleanupHost(t)
		host.standalone = true
		c := New(host)
		checkedAt := now.Add(-AgyQuotaCooldownInitial + 30*time.Second)
		c.health.Mu.Lock()
		c.health.Loaded = true
		c.health.Recs = map[string]*LauncherHealth{
			ChannelHealthKey("worker", "native:agy"): {
				Machine:     "worker",
				Launcher:    "agy",
				Channel:     "native:agy",
				Agent:       "agy",
				State:       HealthFailing,
				Kind:        ErrKindUsageLimit,
				CheckedAt:   checkedAt,
				Fails:       4,
				LimitModels: []string{"model:carbon", "model:hydrogen"},
				ModelCooldowns: map[string]modelQuotaCooldown{
					"model:carbon": {Failures: 4, CheckedAt: now},
				},
			},
		}
		c.health.Mu.Unlock()

		if wait := c.HealthRoundDelay(now, DefaultHealthInterval); wait != 30*time.Second {
			t.Fatalf("HealthRoundDelay = %v, want 30s for unrecorded model:hydrogen", wait)
		}
	})

	t.Run("orphan ModelCooldowns entry not in LimitFamilies is ignored", func(t *testing.T) {
		host := newHealthCleanupHost(t)
		host.standalone = true
		c := New(host)
		c.health.Mu.Lock()
		c.health.Loaded = true
		c.health.Recs = map[string]*LauncherHealth{
			ChannelHealthKey("worker", "native:agy"): {
				Machine:     "worker",
				Launcher:    "agy",
				Channel:     "native:agy",
				Agent:       "agy",
				State:       HealthFailing,
				Kind:        ErrKindUsageLimit,
				CheckedAt:   now,
				Fails:       3,
				LimitModels: []string{"model:carbon"},
				ModelCooldowns: map[string]modelQuotaCooldown{
					"model:carbon": {Failures: 3, CheckedAt: now},
					"model:stale":  {Failures: 1, CheckedAt: now.Add(-AgyQuotaCooldownInitial + 20*time.Second)},
				},
			},
		}
		c.health.Mu.Unlock()

		if wait := c.HealthRoundDelay(now, DefaultHealthInterval); wait != HealthTick {
			t.Fatalf("HealthRoundDelay = %v, want HealthTick (%v), ignoring orphan cooldown", wait, HealthTick)
		}
	})

	t.Run("non-model family without ModelCooldowns uses Fails backoff like AgyQuotaProbe", func(t *testing.T) {
		host := newHealthCleanupHost(t)
		host.standalone = true
		c := New(host)
		checkedAt := now.Add(-AgyQuotaCooldownInitial + 30*time.Second)
		rec := &LauncherHealth{
			Machine:     "worker",
			Launcher:    "agy",
			Channel:     "native:agy",
			Agent:       "agy",
			State:       HealthFailing,
			Kind:        ErrKindUsageLimit,
			CheckedAt:   checkedAt,
			Fails:       3, // 20m backoff -> next probe at checkedAt + 20m = now + 15m30s (> HealthTick)
			LimitModels: []string{"opus"},
		}
		c.health.Mu.Lock()
		c.health.Loaded = true
		c.health.Recs = map[string]*LauncherHealth{
			ChannelHealthKey("worker", "native:agy"): rec,
		}
		c.health.Mu.Unlock()

		if _, due := rec.AgyQuotaProbe(now.Add(time.Minute)); due {
			t.Fatalf("AgyQuotaProbe unexpectedly due before 20m Fails backoff")
		}
		if wait := c.HealthRoundDelay(now, DefaultHealthInterval); wait != HealthTick {
			t.Fatalf("HealthRoundDelay = %v, want HealthTick (%v) matching AgyQuotaProbe", wait, HealthTick)
		}
	})
}
