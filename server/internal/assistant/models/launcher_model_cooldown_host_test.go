package models

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAGYQuotaCooldownAndManualResetRecovery(t *testing.T) {
	for _, futureReset := range []bool{false, true} {
		name := "past-estimate"
		if futureReset {
			name = "future-estimate"
		}
		t.Run(name, func(t *testing.T) {
			s, f := launcherHealthHub(t)
			f.hello.Agents.LauncherHealth.Enabled = nil
			f.launcherList = append(f.launcherList, agyRuntimeLauncher)
			reset := time.Now().Add(-time.Hour)
			if futureReset {
				reset = time.Now().Add(48 * time.Hour)
			}
			s.RecordHealth(t.Context(), "l4", "agy", HealthResult{Agent: "agy", Model: "gemini-4-carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset, Source: HealthSourceSession})
			f.checks["l4/agy"] = proto.LauncherCheck{OK: true, Agent: "agy", Model: "gemini-4-carbon"}
			s.HealthRound(t.Context(), true)
			if n := checkedCount(f, "l4/agy"); n != 0 {
				t.Fatalf("probe during cooldown: %d", n)
			}
			h := healthState(s, "l4", "agy")
			if _, blocked := h.AgyModelQuota("gemini-4-carbon"); !blocked {
				t.Fatal("estimate alone cleared quota")
			}
			editHealth(s, "l4", "agy", func(h *LauncherHealth) {
				c := h.ModelCooldowns["model:gemini-4-carbon"]
				c.CheckedAt = time.Now().Add(-AgyQuotaCooldownInitial - time.Second)
				h.ModelCooldowns["model:gemini-4-carbon"] = c
			})
			s.HealthRound(t.Context(), true)
			if n := checkedCount(f, "l4/agy"); n != 1 {
				t.Fatalf("due cooldown probe count: %d", n)
			}
			if h = healthState(s, "l4", "agy"); h.State != HealthOK || len(h.ModelCooldowns) != 0 {
				t.Fatalf("successful call before estimated reset did not recover: %+v", h)
			}
		})
	}
}

func TestAGYQuotaCooldownBackoffIsBoundedAndModelSpecific(t *testing.T) {
	s, _ := launcherHealthHub(t)
	ctx := t.Context()
	reset := time.Now().Add(48 * time.Hour)
	fail := HealthResult{Agent: "agy", Model: "gemini-4-carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset, Source: HealthSourceCheck}
	for _, want := range []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		h := s.RecordHealth(ctx, "l4", "agy", fail)
		c := h.ModelCooldowns["model:gemini-4-carbon"]
		if c.Delay() != want {
			t.Fatalf("cooldown %s, want %s", c.Delay(), want)
		}
		if _, due := h.AgyQuotaProbe(c.CheckedAt.Add(want - time.Nanosecond)); due {
			t.Fatal("cooldown ended early")
		}
		if model, due := h.AgyQuotaProbe(c.CheckedAt.Add(want)); !due || model != "gemini-4-carbon" {
			t.Fatal("cooldown did not become due")
		}
	}
	before := healthState(s, "l4", "agy").ModelCooldowns["model:gemini-4-carbon"]
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Ok: true, Agent: "agy", Model: "gemini-4-neon-high", Source: HealthSourceSession})
	after := healthState(s, "l4", "agy").ModelCooldowns["model:gemini-4-carbon"]
	if after != before {
		t.Fatal("healthy model postponed another model's cooldown")
	}
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Ok: true, Agent: "agy", Model: "gemini-4-carbon", Source: HealthSourceSession})
	h := healthState(s, "l4", "agy")
	if _, blocked := h.AgyModelQuota("gemini-4-carbon"); blocked || h.State != HealthOK {
		t.Fatal("successful call during cooldown did not recover")
	}
}

func TestAGYSessionQuotaPastEstimateIsNotDiscarded(t *testing.T) {
	s, _ := launcherHealthHub(t)
	reset := time.Now().Add(-time.Hour)
	sess := proto.Session{Launcher: "agy", Agent: "agy", Model: "carbon", UpdatedAt: time.Now().Add(-time.Hour), TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "usage limit reached", TurnErrorResetsAt: &reset}
	s.RecordLauncherSessionLimit(t.Context(), "l4", sess)
	h := healthState(s, "l4", "agy")
	if _, blocked := h.AgyModelQuota("carbon"); !blocked {
		t.Fatal("past estimate discarded actual failure")
	}
	if _, due := h.AgyQuotaProbe(time.Now()); !due {
		t.Fatal("old failure received a fresh cooldown on discovery")
	}
}

func TestAGYQuotaCooldownWakesAtBoundaryInsteadOfNextGeneralTick(t *testing.T) {
	s, _ := launcherHealthHub(t)
	now := time.Now()
	reset := now.Add(48 * time.Hour)
	s.RecordHealth(t.Context(), "l4", "agy", HealthResult{Agent: "agy", Model: "carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset})
	editHealth(s, "l4", "agy", func(h *LauncherHealth) {
		c := h.ModelCooldowns["model:carbon"]
		c.CheckedAt = now.Add(-AgyQuotaCooldownInitial + 20*time.Second)
		h.ModelCooldowns["model:carbon"] = c
	})
	if wait := s.HealthRoundDelay(now, DefaultHealthInterval); wait != 20*time.Second {
		t.Fatalf("wake delay %s, want cooldown boundary in 20s", wait)
	}
}

func TestAGYQuotaRecoveryForExplicitLauncher(t *testing.T) {
	for _, source := range []string{"builtin", "zshrc", "path"} {
		t.Run(source, func(t *testing.T) {
			s, f := launcherHealthHub(t)
			ctx := t.Context()
			const high = "gemini-4-neon-high"
			f.hello.Agents.LauncherHealth.Enabled = nil
			f.launcherList = []proto.Launcher{agyRuntimeLauncher, {Name: "agy-work", Agent: "agy", Source: source, BuiltinCompanion: source == "builtin"}}
			reset := time.Now().Add(-4 * time.Hour)
			s.RecordHealth(ctx, "l4", "agy-work", HealthResult{Agent: "agy", Model: high, Kind: ErrKindUsageLimit, Err: "usage limit reached", At: reset.Add(-time.Hour), ResetsAt: &reset})
			editHealth(s, "l4", "agy-work", func(h *LauncherHealth) {
				h.Fails = 47
				h.ModelCooldowns["model:"+high] = modelQuotaCooldown{Failures: 47, CheckedAt: h.CheckedAt}
			})
			s.RecordHealth(ctx, "l4", "agy", HealthResult{Agent: "agy", Ok: true, Model: high})
			f.checks["l4/agy-work"] = proto.LauncherCheck{OK: true, Agent: "agy"}
			s.HealthRound(ctx, true)
			if checkedCount(f, "l4/agy-work") != 1 || checkedCount(f, "l4/agy") != 0 {
				t.Fatalf("expected only the explicit launcher to be checked: %v", checkedNow(f))
			}
			if _, blocked := s.ModelQuotaUnavailable(ctx, "l4", "agy-work", high); !blocked {
				t.Fatal("another launcher or an unidentified model cleared the limit")
			}
			catalog := proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: "high", Resolved: high}, {ID: "low"}}}
			limits, pending := s.LauncherModelQuotaView(ctx, "l4", "agy-work", catalog)
			if len(limits) != 1 || len(pending) != 1 || pending[0] != "high" {
				t.Fatalf("overdue alias: limits=%v pending=%v", limits, pending)
			}
			f.checks["l4/agy-work"] = proto.LauncherCheck{Agent: "agy", Model: high, Error: "Individual quota reached."}
			s.HealthRound(ctx, true)
			limits, pending = s.LauncherModelQuotaView(ctx, "l4", "agy-work", catalog)
			if len(limits) != 1 || len(pending) != 0 {
				t.Fatalf("fresh rejection should confirm exhaustion: limits=%v pending=%v", limits, pending)
			}
			editHealth(s, "l4", "agy-work", func(h *LauncherHealth) {
				cooldown := h.ModelCooldowns["model:"+high]
				cooldown.CheckedAt = time.Now().Add(-agyQuotaCooldownMax)
				h.ModelCooldowns["model:"+high] = cooldown
			})
			f.checks["l4/agy-work"] = proto.LauncherCheck{OK: true, Agent: "agy", Model: high}
			s.HealthRound(ctx, true)
			if _, blocked := s.ModelQuotaUnavailable(ctx, "l4", "agy-work", high); blocked {
				t.Fatal("exact model success did not clear the limit")
			}
		})
	}
}
