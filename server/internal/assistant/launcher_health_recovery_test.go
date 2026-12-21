//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherHealthUsageLimitRechecksBeforeReset(t *testing.T) {
	for _, restored := range []bool{false, true} {
		name := "exhausted"
		if restored {
			name = "restored"
		}
		t.Run(name, func(t *testing.T) {
			s, f := launcherHealthHubOn(t, newStorelessService)
			f.hello.Agents.LauncherHealth.Enabled = nil
			ctx := context.Background()
			line, reset := sessionLimitLine(3 * time.Hour)
			s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: line, Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
			editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
			before := healthState(s, "l4", "work")
			if restored {
				delete(f.checks, "l4/work")
			} else {
				f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: line}
			}

			for _, retry := range []bool{false, true} {
				task := &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", MachinePolicy: machineFixed}
				mid, _, err := s.startTaskAgent(ctx, task, retry)
				if restored {
					if err != nil || mid != "l4" {
						t.Fatalf("restored quota refused: machine=%q error=%v", mid, err)
					}
				} else {
					var msg *i18n.Message
					if !errors.As(err, &msg) || msg.Key != "assistant-tasks.fixed_launcher_unhealthy" {
						t.Fatalf("exhausted quota not refused: %v", err)
					}
				}
			}
			if n := checkedCount(f, "l4/work"); n != 1 {
				t.Fatalf("burst ran %d probes, want one", n)
			}
			r := healthState(s, "l4", "work")
			if restored {
				if r.State != models.HealthOK || r.Kind != "" || r.ResetsAt != nil || r.Fails != 0 || r.Source != models.HealthSourceCheck {
					t.Fatalf("passing probe did not clear quota record: %+v", r)
				}
				if starts := taskStartMachines(f); len(starts) != 2 || starts[0] != "l4" || starts[1] != "l4" {
					t.Fatalf("restored starts changed machine: %v", starts)
				}
			} else {
				if !r.Unusable() || !r.CheckedAt.After(before.CheckedAt) || r.Kind != models.ErrKindUsageLimit || !r.ResetsAt.Equal(reset) || r.Fails != before.Fails+1 {
					t.Fatalf("failed probe did not retain fresh quota evidence: before %+v, after %+v", before, r)
				}
				if starts := taskStartMachines(f); len(starts) != 0 {
					t.Fatalf("exhausted quota started agents: %v", starts)
				}
			}
		})
	}
}

func TestAgentStartUsageLimitRecoversBeforeReset(t *testing.T) {
	s, f := launcherHealthHub(t)
	ctx := context.Background()
	line, reset := sessionLimitLine(3 * time.Hour)
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: line, Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	delete(f.checks, "l4/work")
	res, err := s.runTool(ctx, "server", "conv9", "agent_start", json.RawMessage(`{"machine":"l4","cwd":"/work","launcher":"work","prompt":"Inspect files"}`))
	if err != nil {
		t.Fatal(err)
	}
	if starts := taskStartMachines(f); len(starts) != 1 || starts[0] != "l4" || checkedCount(f, "l4/work") != 1 {
		t.Fatalf("restored agent start: starts %v, probes %d, answer %s", starts, checkedCount(f, "l4/work"), res)
	}
	if r := healthState(s, "l4", "work"); r.State != models.HealthOK || r.ResetsAt != nil {
		t.Fatalf("agent start retained quota record: %+v", r)
	}
}

func TestFixedTaskUsageLimitRecoversOnRetryBeforeReset(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	line, reset := sessionLimitLine(3 * time.Hour)
	f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: line}
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: line, Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	res, err := s.toolTaskPlan(ctx, "conv9", json.RawMessage(`{"tasks":[{"title":"Inspect files","prompt":"Inspect local files","machine":"l4","cwd":"/work","launcher":"work","permission":"bypassPermissions"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	id := regexp.MustCompile(`plan_[0-9a-f]+`).FindString(res)
	p, err := s.startPlan(ctx, id, []PlanTask{{Title: "Inspect files"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	todoID := p.Tasks[0].TodoID
	waitFor(t, "quota refusal", func() bool { return !s.taskStartOnWay(todoID) && todoNow(s, todoID).StartError != "" })
	if starts := taskStartMachines(f); len(starts) != 0 {
		t.Fatalf("exhausted quota dispatched: %v", starts)
	}

	f.mu.Lock()
	delete(f.checks, "l4/work")
	f.mu.Unlock()
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) {
		r.CheckedAt = time.Now().Add(-models.HealthRecheckThrottle - time.Second)
	})
	s.models().HealthState().Mu.Lock()
	s.models().HealthState().RecheckAt[models.HealthKey("l4", "work")] = time.Now().Add(-models.HealthRecheckThrottle - time.Second)
	s.models().HealthState().Mu.Unlock()
	if _, err := s.retryTask(ctx, todoID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "quota recovery on retry", func() bool {
		todo := todoNow(s, todoID)
		return !s.taskStartOnWay(todoID) && (len(todo.Agents) == 1 || todo.StartError != "")
	})
	if todo := todoNow(s, todoID); len(todo.Agents) != 1 || todo.StartError != "" {
		t.Fatalf("restored quota did not recover on retry: %+v", todo)
	}
	if starts := taskStartMachines(f); len(starts) != 1 || starts[0] != "l4" || checkedCount(f, "l4/work") != 2 {
		t.Fatalf("retry: starts %v, probes %d", starts, checkedCount(f, "l4/work"))
	}
	if r := healthState(s, "l4", "work"); r.State != models.HealthOK || r.ResetsAt != nil {
		t.Fatalf("retry retained quota record: %+v", r)
	}
}

// A persisted quota failure must not depend on the optional general health scanner or the current default.
func TestLauncherHealthQuotaRecoveryWithGeneralScansOff(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.hello.Agents.LauncherHealth.Enabled = nil
	f.mu.Lock()
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	f.mu.Unlock()
	ctx := context.Background()
	reset := time.Now().Add(48 * time.Hour)
	s.models().RecordHealth(ctx, "l4", "agy", models.HealthResult{Err: "usage limit reached", Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "401 invalid api key", Kind: models.ErrKindAuth, Source: models.HealthSourceStart})
	editHealth(s, "l4", "agy", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-22 * time.Hour) })
	s.models().HealthRound(ctx, true)
	if n := checkedCount(f, "l4/agy"); n != 1 {
		t.Fatalf("quota recovery checks = %d, want 1", n)
	}
	if got := checkedNow(f); len(got) != 1 || got[0] != "l4/agy" {
		t.Fatalf("general scans ran while off: %v", got)
	}
	h := healthState(s, "l4", "agy")
	if h.State != models.HealthOK || h.ResetsAt != nil || h.Kind != "" {
		t.Fatalf("recovered subscription remains blocked: %+v", h)
	}
	if len(f.starts) != 0 || len(f.repairs) != 0 {
		t.Fatal("quota recovery started an Agent or repair")
	}
	s.models().HealthRound(ctx, true)
	if checkedCount(f, "l4/agy") != 1 {
		t.Fatal("healthy runtime was probed again")
	}
}

func TestLauncherHealthAgyQuotaProbesOnReconnectAndClearsOnAccountSwitch(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.mu.Lock()
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	f.mu.Unlock()
	ctx := context.Background()
	reset := time.Now().Add(48 * time.Hour)
	for i := 0; i < 6; i++ {
		for _, model := range []string{"gemini-4-hydrogen-high", "gemini-4-neon-high"} {
			s.models().RecordHealth(ctx, "l4", "agy", models.HealthResult{
				Agent:    "agy",
				Model:    model,
				Scope:    "runtime:account-a",
				Err:      "usage limit reached",
				Kind:     models.ErrKindUsageLimit,
				ResetsAt: &reset,
				Source:   models.HealthSourceSession,
			})
		}
	}
	// Cooldown (~15m ago) is past HealthOnlineRecheck (10m) but inside the 30m backoff, so cameOnline=false skips it.
	ago := time.Now().Add(-15 * time.Minute)
	editHealth(s, "l4", "agy", func(r *models.LauncherHealth) {
		r.CheckedAt = ago
		for k, c := range r.ModelCooldowns {
			c.CheckedAt = ago
			r.ModelCooldowns[k] = c
		}
	})
	dev := f.devices[1]
	if dev.ID != "l4" {
		t.Fatalf("fixture device[1] = %q, want l4", dev.ID)
	}
	cfg := s.models().HealthConfig(ctx)
	s.models().CheckMachine(ctx, dev, cfg, false, "")
	if n := checkedCount(f, "l4/agy"); n != 0 {
		t.Fatalf("cooldown agy probed without reconnect: probes=%d", n)
	}
	// Reconnecting (cameOnline=true) with a new account scope clears all old-account model limits in one pass.
	f.checks["l4/agy"] = proto.LauncherCheck{
		OK:         true,
		Agent:      "agy",
		Model:      "gemini-4-hydrogen-high",
		QuotaScope: "runtime:account-b",
	}
	s.models().CheckMachine(ctx, dev, cfg, true, "")
	if n := checkedCount(f, "l4/agy"); n != 1 {
		t.Fatalf("reconnect agy probes = %d, want 1", n)
	}
	h := healthState(s, "l4", "agy")
	if h.State != models.HealthOK || h.ResetsAt != nil || len(h.LimitModels) != 0 || h.QuotaScope != "runtime:account-b" {
		t.Fatalf("account-switched agy health = %+v, want HealthOK on new scope", h)
	}
}

func TestNodeConnectedTriggersImmediateAgyQuotaRecheckAfterFastRestart(t *testing.T) {
	s, f := launcherHealthHub(t)
	f.mu.Lock()
	f.launcherList = append(f.launcherList, agyRuntimeLauncher)
	f.mu.Unlock()
	ctx := context.Background()
	reset := time.Now().Add(48 * time.Hour)
	for i := 0; i < 6; i++ {
		s.models().RecordHealth(ctx, "l4", "agy", models.HealthResult{
			Agent:    "agy",
			Model:    "gemini-4-hydrogen-high",
			Err:      "usage limit reached",
			Kind:     models.ErrKindUsageLimit,
			ResetsAt: &reset,
			Source:   models.HealthSourceSession,
		})
	}
	// First round marks l4 online while failure is fresh (< HealthOnlineRecheck).
	s.models().HealthRound(ctx, true)
	if n := checkedCount(f, "l4/agy"); n != 0 {
		t.Fatalf("fresh round unexpectedly probed cooldown agy: %d", n)
	}

	// Age the cooldown past HealthOnlineRecheck while inside 30m steady-state backoff;
	// a regular round with l4 continuously online should still skip agy.
	ago := time.Now().Add(-15 * time.Minute)
	editHealth(s, "l4", "agy", func(r *models.LauncherHealth) {
		r.CheckedAt = ago
		for k, c := range r.ModelCooldowns {
			c.CheckedAt = ago
			r.ModelCooldowns[k] = c
		}
	})
	s.models().HealthRound(ctx, true)
	if n := checkedCount(f, "l4/agy"); n != 0 {
		t.Fatalf("steady online round unexpectedly probed cooldown agy: %d", n)
	}

	// Simulate fast node restart (< HealthTick) where l4 stays reachable between rounds.
	f.mu.Lock()
	f.checks["l4/agy"] = proto.LauncherCheck{
		OK:    true,
		Agent: "agy",
		Model: "gemini-4-hydrogen-high",
	}
	f.mu.Unlock()
	s.NodeConnected(ctx, "l4")
	if delay := s.models().HealthRoundDelay(time.Now(), models.HealthTick); delay != 0 {
		t.Fatalf("HealthRoundDelay after NodeConnected = %v, want 0", delay)
	}
	s.models().HealthRound(ctx, true)
	if n := checkedCount(f, "l4/agy"); n != 1 {
		t.Fatalf("probes after NodeConnected = %d, want 1", n)
	}
	if h := healthState(s, "l4", "agy"); h.State != models.HealthOK {
		t.Fatalf("health after NodeConnected round = %+v, want HealthOK", h)
	}
}
