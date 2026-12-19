package models

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAGYQuotaIsModelScopedAndSuccessCorrectsItsOwnModel(t *testing.T) {
	s, _ := launcherHealthHub(t)
	ctx := context.Background()
	reset := time.Now().Add(48 * time.Hour)
	failed := HealthResult{Agent: "agy", Model: "gemini-4-carbon", Err: "Individual quota reached. Resets in 48h.", Kind: ErrKindUsageLimit, ResetsAt: &reset, Source: HealthSourceSession}
	s.RecordHealth(ctx, "l4", "agy", failed)
	if _, bad := s.LauncherUnusable(ctx, "l4", "agy"); bad {
		t.Fatal("one model disabled all AGY")
	}
	h := healthState(s, "l4", "agy")
	if _, bad := h.AgyModelQuota("gemini-4-carbon"); !bad {
		t.Fatal("exhausted model not blocked")
	}
	if _, bad := h.AgyModelQuota("gemini-4-neon-high"); bad {
		t.Fatal("healthy model blocked")
	}
	view, _ := s.LauncherModelQuotaView(ctx, "l4", "agy", proto.LauncherModels{Models: []proto.AgentModel{{ID: "gemini-4-carbon"}, {ID: "gemini-4-neon-high"}}})
	if len(view) != 1 || view["gemini-4-carbon"] == nil || !view["gemini-4-carbon"].Equal(reset) {
		t.Fatalf("wrong model projection: %+v", view)
	}
	beforeOtherSuccess := h.CheckedAt
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Ok: true, Agent: "agy", Model: "gemini-4-neon-high", Source: HealthSourceCheck})
	h = healthState(s, "l4", "agy")
	if !h.CheckedAt.Equal(beforeOtherSuccess) {
		t.Fatal("another model success postponed recovery of the exhausted model")
	}
	if _, bad := h.AgyModelQuota("gemini-4-carbon"); !bad {
		t.Fatal("another model success erased exhausted tier")
	}
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Ok: true, Agent: "agy", Model: "gemini-4-carbon", Source: HealthSourceCheck})
	if h = healthState(s, "l4", "agy"); h.State != HealthOK || len(h.LimitModels) != 0 {
		t.Fatalf("own success did not recover: %+v", h)
	}
}

func TestAGYUnknownModelAndEstimatedResetNeverDisableOtherModels(t *testing.T) {
	s, _ := launcherHealthHub(t)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset})
	if _, bad := s.LauncherUnusable(ctx, "l4", "agy"); bad {
		t.Fatal("unknown model disabled launcher")
	}
	h := healthState(s, "l4", "agy")
	if _, bad := h.AgyModelQuota("gemini-4-neon-high"); bad {
		t.Fatal("unknown evidence guessed a model")
	}
	h.LimitModels = []string{"model:gemini-4-carbon"}
	past := time.Now().Add(-time.Minute)
	h.ResetsAt = &past
	h.LimitResets = map[string]time.Time{"model:gemini-4-carbon": past}
	if _, bad := h.AgyModelQuota("gemini-4-carbon"); !bad {
		t.Fatal("an estimated reset incorrectly proved recovery")
	}
}

func TestAGYSessionQuotaKeepsModelAndDoesNotPoisonAccount(t *testing.T) {
	s, _ := launcherHealthHub(t)
	reset := time.Now().Add(time.Hour)
	sess := proto.Session{Launcher: "agy", Agent: "agy", Model: "gemini-4-carbon", UpdatedAt: time.Now(), TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "Individual quota reached. Resets in 1h.", TurnErrorResetsAt: &reset}
	s.RecordLauncherSessionLimit(context.Background(), "l4", sess)
	h := healthState(s, "l4", "agy")
	if _, bad := h.AgyModelQuota(sess.Model); !bad {
		t.Fatal("session lost failed model")
	}
	if _, bad := s.LauncherUnusable(context.Background(), "l4", "agy"); bad {
		t.Fatal("session disabled launcher")
	}
}

func TestAgyProfileQuotaSurvivesMixedScopeProbeAndReplay(t *testing.T) {
	component, _ := launcherHealthHub(t)
	ctx := t.Context()
	const launcher, scope = "agy@work", "agy-profile:work"
	legacy := proto.RuntimeQuotaScope("agy", "agy")
	now := time.Now().UTC()
	reset := now.Add(time.Hour)
	limited := proto.Session{Agent: "agy", Launcher: launcher, Model: "carbon", UpdatedAt: now.Add(-time.Minute),
		TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "Individual quota reached.", TurnErrorResetsAt: &reset}
	limited.SetQuotaScope(legacy)
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	limited.Model = "neon"
	limited.SetQuotaScope(scope)
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	component.RecordHealth(ctx, "l4", launcher, HealthResult{Agent: "agy", Model: "carbon", Scope: scope, Ok: true, Source: HealthSourceCheck})
	component.health.Mu.Lock()
	component.health.Loaded = false
	component.health.Mu.Unlock()
	limited.SetQuotaScope(legacy)
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	limited.Model = "carbon"
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	health := healthState(component, "l4", launcher)
	if _, blocked := health.AgyModelQuota("carbon"); blocked {
		t.Fatal("probe did not recover carbon")
	}
	if _, blocked := health.AgyModelQuota("neon"); !blocked || health.QuotaScope != scope || len(health.ModelCooldowns) != 1 {
		t.Fatalf("lost independent cooldown: %+v", health)
	}
	for _, model := range []string{"carbon", "neon"} {
		component.RecordModelCapacityCooldown(ctx, "l4", launcher, legacy, model, model, "no capacity", now)
	}
	component.ClearModelCapacityCooldown(ctx, "l4", launcher, scope, "carbon", now)
	if _, cooling := component.ModelCapacityCooldown(ctx, "l4", launcher, scope, "neon", now); !cooling {
		t.Fatal("probe cleared another model's capacity cooldown")
	}
	if _, cooling := component.ModelCapacityCooldown(ctx, "l4", launcher, legacy, "carbon", now); cooling {
		t.Fatal("probe did not clear the legacy capacity cooldown")
	}
}

func TestAgyProfileReplayUsesEachModelsLastSuccess(t *testing.T) {
	component, _ := launcherHealthHub(t)
	ctx := t.Context()
	const launcher = "agy@work"
	now := time.Now().UTC()
	limited := proto.Session{Agent: "agy", Launcher: launcher, Model: "carbon", UpdatedAt: now.Add(-4 * time.Minute),
		TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "Individual quota reached."}
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	component.RecordHealth(ctx, "l4", launcher, HealthResult{Agent: "agy", Model: "CARBON", Ok: true,
		Source: HealthSourceCheck, At: now.Add(-3 * time.Minute)})
	sibling := limited
	sibling.Model, sibling.UpdatedAt = "neon", now.Add(-time.Minute)
	component.RecordLauncherSessionLimit(ctx, "l4", sibling)
	component.health.Mu.Lock()
	component.health.Loaded = false
	component.health.Mu.Unlock()
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	if _, blocked := healthState(component, "l4", launcher).AgyModelQuota(limited.Model); blocked {
		t.Fatal("pre-recovery replay revived the cleared limit")
	}
	limited.UpdatedAt = now.Add(-2 * time.Minute)
	component.RecordLauncherSessionLimit(ctx, "l4", limited)
	health := healthState(component, "l4", launcher)
	for _, session := range []proto.Session{limited, sibling} {
		if _, blocked := health.AgyModelQuota(session.Model); !blocked ||
			!health.ModelCooldowns["model:"+session.Model].CheckedAt.Equal(session.UpdatedAt) {
			t.Errorf("lost %s quota from %v: %+v", session.Model, session.UpdatedAt, health)
		}
	}
}

func TestAgyProfileCatalogReadsPendingSessionQuota(t *testing.T) {
	s, fixture := launcherHealthHub(t)
	devices := newFleetDevsT5()
	devices.add("l4", "l4")
	fixture.setDevsT5(devices)
	failed := proto.Session{
		SessionID: "limited", Launcher: "agy@work", Model: "gemini-4-carbon", UpdatedAt: time.Now(),
		TurnErrorKind: proto.TurnErrorUsageLimit, TurnError: "Individual quota reached. Resets in 1h.",
	}
	failed.SetQuotaScope(proto.AgyProfileUsageSource("work"))
	devices.setSessions("l4", []proto.Session{failed})
	catalog := proto.LauncherModels{Agent: "agy", Models: []proto.AgentModel{{ID: failed.Model}, {ID: "gemini-4-neon-high"}}}
	work, _ := s.LauncherModelQuotaView(t.Context(), "l4", "agy@work", catalog)
	if _, blocked := work[failed.Model]; len(work) != 1 || !blocked {
		t.Fatalf("work model limits = %v, want only %s", work, failed.Model)
	}
	if alt, _ := s.LauncherModelQuotaView(t.Context(), "l4", "agy@alt", catalog); len(alt) != 0 {
		t.Fatalf("work session affected alt model limits: %v", alt)
	}
}

func TestAGYModelQuotaAdmissionAndSettledReply(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Agent: "agy", Model: "gemini-4-carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset, Source: HealthSourceSession})
	avail := s.AvailabilityOn("l4")
	if got := avail.CheckQuota(ctx, "agy", "gemini-4-carbon"); got.Available || !got.Reset.IsZero() {
		t.Fatal("exhausted model admitted or estimate leaked into dispatch decisions")
	}
	if got := avail.CheckQuota(ctx, "agy", "gemini-4-neon-high"); !got.Available {
		t.Fatalf("healthy model refused: %+v", got)
	}
	d := newFleetDevsT5()
	d.add("l4", "l4")
	f.setDevsT5(d)
	d.setSessions("l4", []proto.Session{{SessionID: "reply", Launcher: "agy", Agent: "agy", Model: "gemini-4-carbon", Status: proto.StatusIdle, LastText: "Ready", UpdatedAt: time.Now().Add(time.Second)}})
	s.LauncherLimitTurnSettled(ctx, "l4", "reply")
	if h := healthState(s, "l4", "agy"); h.State != HealthOK {
		t.Fatalf("successful settled reply did not recover: %+v", h)
	}
}

func TestAGYQuotaProbeRequestsTheFailedModel(t *testing.T) {
	s, f := launcherHealthHub(t)
	reset := time.Now().Add(time.Hour)
	s.RecordHealth(t.Context(), "l4", "agy", HealthResult{Agent: "agy", Model: "gemini-4-carbon", Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &reset, Source: HealthSourceSession})
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, raw json.RawMessage) (any, error) {
		var p struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.Model != "gemini-4-carbon" {
			t.Fatalf("probe requested %q instead of the exhausted model", p.Model)
		}
		return proto.LauncherCheck{OK: true, Agent: "agy", Model: p.Model}, nil
	})
	result, ok := s.ProbeLauncherHealth(t.Context(), "l4", "agy")
	if !ok || !result.Ok {
		t.Fatal("probe failed")
	}
	s.RecordHealth(t.Context(), "l4", "agy", result)
	if h := healthState(s, "l4", "agy"); h.State != HealthOK {
		t.Fatalf("probe did not recover its model: %+v", h)
	}
}

func TestAGYSettledDoneReplyRecoversAndScopeMismatchPreservesOtherExhaustedModels(t *testing.T) {
	s, f := launcherHealthHub(t)
	ctx := context.Background()
	d := newFleetDevsT5()
	d.add("l4", "l4")
	f.setDevsT5(d)

	scope := proto.RuntimeQuotaScope("agy", "agy")
	reset := time.Now().Add(time.Hour)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{
		Agent:    "agy",
		Model:    "gemini-4-carbon",
		Kind:     ErrKindUsageLimit,
		Err:      "Individual quota reached. Resets in 1h.",
		ResetsAt: &reset,
		Scope:    scope,
		Source:   HealthSourceSession,
	})

	// 1. An unrelated healthy AGY reply (empty QuotaScope, matching runtimes_events.go on non-limited sessions)
	// must NOT wipe gemini-4-carbon's exhaustion.
	d.setSessions("l4", []proto.Session{{
		SessionID: "other-healthy",
		Launcher:  "agy",
		Agent:     "agy",
		Model:     "gemini-4-neon-high",
		Status:    proto.StatusDone,
		LastText:  "Done on neon",
		UpdatedAt: time.Now().Add(time.Second),
	}})
	s.LauncherLimitTurnSettled(ctx, "l4", "other-healthy")
	if h := healthState(s, "l4", "agy"); h.State != HealthFailing {
		t.Fatalf("unrelated settled AGY reply cleared exhausted model: %+v", h)
	} else if _, blocked := h.AgyModelQuota("gemini-4-carbon"); !blocked {
		t.Fatalf("unrelated settled AGY reply erased gemini-4-carbon quota: %+v", h)
	}

	// Same via direct RecordHealth with empty scope (e.g., terminal probe/session on unrelated healthy model).
	s.RecordHealth(ctx, "l4", "agy", HealthResult{
		Ok:     true,
		Agent:  "agy",
		Model:  "gemini-4-neon-high",
		Scope:  "",
		Source: HealthSourceSession,
	})
	if h := healthState(s, "l4", "agy"); h.State != HealthFailing {
		t.Fatalf("empty-scope unrelated AGY success cleared exhausted model: %+v", h)
	} else if _, blocked := h.AgyModelQuota("gemini-4-carbon"); !blocked {
		t.Fatalf("empty-scope unrelated AGY success erased gemini-4-carbon quota: %+v", h)
	}

	// 2. A terminal AGY quota failure (empty Scope) on a second model must fold into the existing scoped record
	// rather than overwriting gemini-4-carbon or losing QuotaScope.
	s.RecordHealth(ctx, "l4", "agy", HealthResult{
		Agent:    "agy",
		Model:    "gemini-4-neon-high",
		Kind:     ErrKindUsageLimit,
		Err:      "Individual quota reached. Resets in 1h.",
		ResetsAt: &reset,
		Scope:    "",
		Source:   HealthSourceSession,
	})
	h := healthState(s, "l4", "agy")
	if _, blocked := h.AgyModelQuota("gemini-4-carbon"); !blocked {
		t.Fatalf("terminal empty-scope quota error overwrote gemini-4-carbon: %+v", h)
	}
	if _, blocked := h.AgyModelQuota("gemini-4-neon-high"); !blocked {
		t.Fatalf("terminal empty-scope quota error did not add gemini-4-neon-high: %+v", h)
	}
	if h.QuotaScope != scope {
		t.Fatalf("QuotaScope = %q, want preserved %q", h.QuotaScope, scope)
	}

	// 3. Real AGY completed turns emit StatusDone (not only StatusIdle) with empty QuotaScope; settling on each
	// exhausted model must clear that model (and only that model) until all are recovered.
	d.setSessions("l4", []proto.Session{{
		SessionID: "carbon-done",
		Launcher:  "agy",
		Agent:     "agy",
		Model:     "gemini-4-carbon",
		Status:    proto.StatusDone,
		LastText:  "Carbon reply complete",
		UpdatedAt: time.Now().Add(2 * time.Second),
	}})
	s.LauncherLimitTurnSettled(ctx, "l4", "carbon-done")
	h = healthState(s, "l4", "agy")
	if _, blocked := h.AgyModelQuota("gemini-4-carbon"); blocked {
		t.Fatalf("StatusDone reply on gemini-4-carbon did not clear its exhaustion: %+v", h)
	}
	if _, blocked := h.AgyModelQuota("gemini-4-neon-high"); !blocked {
		t.Fatalf("StatusDone reply on gemini-4-carbon cleared unrelated gemini-4-neon-high: %+v", h)
	}

	d.setSessions("l4", []proto.Session{{
		SessionID: "neon-done",
		Launcher:  "agy",
		Agent:     "agy",
		Model:     "gemini-4-neon-high",
		Status:    proto.StatusDone,
		LastText:  "Neon reply complete",
		UpdatedAt: time.Now().Add(3 * time.Second),
	}})
	s.LauncherLimitTurnSettled(ctx, "l4", "neon-done")
	if h = healthState(s, "l4", "agy"); h.State != HealthOK || len(h.LimitModels) != 0 {
		t.Fatalf("StatusDone reply on last exhausted model did not recover launcher: %+v", h)
	}
}
