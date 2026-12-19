//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The usage-limit record's merge and clear rules (#9386, recordHealth). The first five are the counterexamples two
// adversarial reviews found in earlier fixes; the rest pin the rules that replace them.

func seedUsageLimit(t *testing.T, s *Service, machine, text string, reset *time.Time) {
	t.Helper()
	s.models().RecordHealth(context.Background(), machine, "work", models.HealthResult{Err: text, Kind: models.ErrKindUsageLimit, ResetsAt: reset, Source: models.HealthSourceSession})
	editHealth(s, machine, "work", func(r *models.LauncherHealth) {
		r.CheckedAt = time.Now().Add(-models.HealthRecheckThrottle - time.Second)
	})
}

// A default-model (Sonnet) pass says nothing of the Opus quota: the fixed Opus task stays refused.
func TestUsageLimitRuleOtherModelPassKeepsOpusLimit(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	seedUsageLimit(t, s, "l4", "You've hit your Opus limit", &reset)
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, _ json.RawMessage) (any, error) {
		return proto.LauncherCheck{OK: true, Agent: "claude", Model: "claude-sonnet-4-5", Answer: "OK"}, nil
	})
	if mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "opus", MachinePolicy: machineFixed}, false); err == nil {
		t.Fatalf("a Sonnet pass admitted limited Opus: machine=%q starts=%v", mid, taskStartMachines(f))
	}
}

// A bare "usage limit reached" names neither family nor reset: the known Opus scope and reset stay, so a later Sonnet
// pass (the apps' Test) cannot admit Opus.
func TestUsageLimitRuleBareFailureKeepsFamilyAndReset(t *testing.T) {
	s, f := launcherHealthHub(t)
	ctx := context.Background()
	reset := time.Now().Add(7 * 24 * time.Hour)
	seedUsageLimit(t, s, "l4", "You've hit your Opus limit", &reset)
	f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: "usage limit reached"}
	if _, bad := s.models().LauncherUnusableNow(ctx, "l4", "work"); !bad {
		t.Fatal("a bare usage-limit failure admitted the start")
	}
	if rec := healthState(s, "l4", "work"); !slices.Equal(rec.LimitFamilies(), []string{"opus"}) || rec.ResetsAt == nil || !rec.ResetsAt.Equal(reset.UTC()) {
		t.Fatalf("a bare failure erased what was known: %+v", rec)
	}
	f.checks["l4/work"] = proto.LauncherCheck{OK: true, Agent: "claude", Model: "claude-sonnet-4-5"}
	postJSON(t, s, "/api/v1/launchers/work/check?machine=l4")
	if mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "opus", MachinePolicy: machineFixed}, false); err == nil {
		t.Fatalf("a Sonnet Test admitted limited Opus: machine=%q starts=%v", mid, taskStartMachines(f))
	}
}

// After a bare failure, quota that came back is still found by the next probe once the throttle passed.
func TestUsageLimitRuleBareFailureKeepsEarlyRecovery(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	reset := time.Now().Add(7 * 24 * time.Hour)
	seedUsageLimit(t, s, "l4", "You've hit your weekly limit", &reset)
	f.checks["l4/work"] = proto.LauncherCheck{Error: "usage limit reached"}
	s.models().LauncherUnusableNow(ctx, "l4", "work")
	expireRecheckThrottle(s, "l4")
	f.checks["l4/work"] = proto.LauncherCheck{OK: true, Model: "m"}
	if mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", MachinePolicy: machineFixed}, false); err != nil || mid != "l4" {
		t.Fatalf("recovered quota stayed refused: machine=%q err=%v probes=%d", mid, err, checkedCount(f, "l4/work"))
	}
}

func expireRecheckThrottle(s *Service, machine string) {
	editHealth(s, machine, "work", func(r *models.LauncherHealth) {
		r.CheckedAt = time.Now().Add(-models.HealthRecheckThrottle - time.Second)
	})
	s.models().HealthState().Mu.Lock()
	s.models().HealthState().RecheckAt[models.HealthKey(machine, "work")] = time.Now().Add(-models.HealthRecheckThrottle - time.Second)
	s.models().HealthState().Mu.Unlock()
}

// Third review's counterexamples. An older failure that adds to the limit is a new version of the record: a pass a
// probe formed against the version before it cannot clear what it added.
func TestUsageLimitRuleLateFoldInvalidatesInFlightPass(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	short, later := time.Now().Add(time.Hour), time.Now().Add(7*24*time.Hour)
	seedUsageLimit(t, s, "l4", "You've hit your Opus limit", &short)
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-2 * time.Minute) })
	older := healthState(s, "l4", "work")
	seedUsageLimit(t, s, "l4", "You've hit your Opus limit", &short)
	entered, release := make(chan struct{}), make(chan struct{})
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, _ json.RawMessage) (any, error) {
		close(entered)
		select {
		case <-release:
			return proto.LauncherCheck{OK: true, Model: "claude-opus-4-1"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	done := make(chan bool, 1)
	go func() {
		_, bad := s.models().LauncherUnusableNow(ctx, "l4", "work")
		done <- bad
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}
	merged := s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your Opus limit", ResetsAt: &later, Source: models.HealthSourceCheck, Observed: &older})
	if merged.ResetsAt == nil || !merged.ResetsAt.Equal(later.UTC()) {
		t.Fatalf("the older failure's later reset was not merged: %+v", merged)
	}
	close(release)
	select {
	case bad := <-done:
		if !bad {
			mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "opus", MachinePolicy: machineFixed}, false)
			t.Fatalf("a pass formed before the merge erased it: %+v; fixed start machine=%q err=%v", healthState(s, "l4", "work"), mid, err)
		}
	case <-ctx.Done():
		t.Fatal("probe did not finish")
	}
}

// A known Opus reset says nothing of a Sonnet limit whose reset is unknown: once it passes, Sonnet is probed first.
func TestUsageLimitRuleUnknownFamilyOutlivesOtherReset(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		reset := time.Now().Add(300 * time.Millisecond)
		s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your Opus limit", ResetsAt: &reset, Source: models.HealthSourceSession})
		s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your Sonnet limit", Source: models.HealthSourceSession})
		f.checks["l4/work"] = proto.LauncherCheck{Error: "You've hit your Sonnet limit"}
		<-time.After(time.Until(reset.Add(50 * time.Millisecond))) // the bubble's clock
		if mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "sonnet", MachinePolicy: machineFixed}, false); err == nil {
			t.Fatalf("Opus's reset admitted a Sonnet limit of unknown reset: machine=%q probes=%d record=%+v", mid, checkedCount(f, "l4/work"), healthState(s, "l4", "work"))
		}
	})
}

// Fourth review's counterexamples and the persisted format.

// #9646: an Agent's turn whose limit has no known reset.

// familyLimitTurn is an Agent's turn with launcher work that ended on text's usage limit, its transcript last written at.
func familyLimitTurn(sid, text string, at time.Time, reset *time.Time) proto.Session {
	return proto.Session{SessionID: sid, Launcher: "work", Status: proto.StatusIdle, State: proto.StateUnread, UpdatedAt: at,
		TurnError: text, TurnErrorKind: proto.TurnErrorUsageLimit, TurnErrorResetsAt: reset}
}

// The issue's reproduction: Opus is limited with a known reset, an Agent's turn then meets the Sonnet limit with no
// reset known, and the apps' Test answers with Opus. Sonnet's limit is recorded and outlives the Opus pass, so a
// fixed-machine Sonnet task is refused.
func TestUsageLimitRuleUnknownResetTurnOutlivesOtherFamilysPass(t *testing.T) {
	s, f := launcherHealthHub(t)
	ctx := context.Background()
	reset := time.Now().UTC().Add(time.Hour)
	seedUsageLimit(t, s, "l4", "You've hit your Opus limit", &reset)
	before := healthState(s, "l4", "work")
	f.setSessions("l4", familyLimitTurn("s1", "You've hit your Sonnet limit", time.Now(), nil))
	s.models().LauncherLimitTurnSettled(ctx, "l4", "s1")
	rec := healthState(s, "l4", "work")
	if rec.Rev == before.Rev || !slices.Equal(rec.LimitFamilies(), []string{"opus", "sonnet"}) || rec.ResetsAt != nil || !rec.LimitResets["opus"].Equal(reset) {
		t.Errorf("the Sonnet turn was not recorded: rev %d → %d, %+v", before.Rev, rec.Rev, rec)
	}
	f.checks["l4/work"] = proto.LauncherCheck{OK: true, Agent: "claude", Model: "claude-opus-4-1"}
	postJSON(t, s, "/api/v1/launchers/work/check?machine=l4")
	if rec := healthState(s, "l4", "work"); !slices.Equal(rec.LimitFamilies(), []string{"sonnet"}) || !rec.Unusable() {
		t.Errorf("the Opus pass took Sonnet's limit: %+v", rec)
	}
	if mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "sonnet", MachinePolicy: machineFixed}, false); err == nil {
		t.Fatalf("an Opus pass admitted limited Sonnet: machine=%q starts=%v record=%+v", mid, taskStartMachines(f), healthState(s, "l4", "work"))
	}
}
