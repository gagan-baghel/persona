//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLauncherHealthOtherModelCannotClearOpusLimit(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your Opus limit", Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	probes := 0
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, params json.RawMessage) (any, error) {
		probes++
		var request struct{ Model string }
		if err := json.Unmarshal(params, &request); err != nil || request.Model != "opus" {
			t.Errorf("probe did not request limited Opus: %s", params)
		}
		return proto.LauncherCheck{OK: true, Agent: "claude", Model: "claude-sonnet-4-5"}, nil
	})
	mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "opus", MachinePolicy: machineFixed}, false)
	if err == nil {
		t.Fatalf("Sonnet success admitted limited Opus: machine=%q starts=%v", mid, taskStartMachines(f))
	}
	if r := healthState(s, "l4", "work"); !r.Unusable() || r.Kind != models.ErrKindUsageLimit || r.ResetsAt == nil || !r.ResetsAt.Equal(reset) {
		t.Fatalf("Sonnet success erased Opus limit: %+v", r)
	}
	if starts := taskStartMachines(f); len(starts) != 0 || probes != 1 {
		t.Fatalf("limited Opus: starts=%v probes=%d", starts, probes)
	}
}

func TestLauncherHealthMatchingModelClearsOpusLimit(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	reset := time.Now().Add(time.Hour)
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your Opus limit", Kind: models.ErrKindUsageLimit, ResetsAt: &reset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, params json.RawMessage) (any, error) {
		var request struct{ Model string }
		if err := json.Unmarshal(params, &request); err != nil || request.Model != "opus" {
			t.Errorf("probe did not request Opus: %s", params)
		}
		return proto.LauncherCheck{OK: true, Agent: "claude", Model: "claude-opus-4-1"}, nil
	})
	mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", Model: "opus", MachinePolicy: machineFixed}, false)
	if err != nil || mid != "l4" {
		t.Fatalf("recovered Opus was refused: machine=%q error=%v", mid, err)
	}
	if r := healthState(s, "l4", "work"); r.State != models.HealthOK || r.ResetsAt != nil {
		t.Fatalf("matching probe retained Opus limit: %+v", r)
	}
}

func TestLauncherHealthOldProbeCannotEraseNewLimit(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	oldReset, newReset := time.Now().Add(time.Hour), time.Now().Add(7*24*time.Hour)
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your session limit", Kind: models.ErrKindUsageLimit, ResetsAt: &oldReset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	entered, release := make(chan struct{}), make(chan struct{})
	f.answerNode(assistantwire.DeviceLaunchersCheck, func(_ string, _ json.RawMessage) (any, error) {
		close(entered)
		select {
		case <-release:
			return proto.LauncherCheck{OK: true, Agent: "claude", Model: "m"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	type answer struct {
		machine string
		err     error
	}
	done := make(chan answer, 1)
	go func() {
		mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", MachinePolicy: machineFixed}, false)
		done <- answer{mid, err}
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("probe did not start")
	}
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your weekly limit", Kind: models.ErrKindUsageLimit, ResetsAt: &newReset, Source: models.HealthSourceSession})
	close(release)
	select {
	case got := <-done:
		if got.err == nil {
			t.Fatalf("old probe admitted new exhaustion: machine=%q starts=%v", got.machine, taskStartMachines(f))
		}
	case <-ctx.Done():
		t.Fatal("probe did not finish")
	}
	if r := healthState(s, "l4", "work"); !r.Unusable() || r.Kind != models.ErrKindUsageLimit || r.ResetsAt == nil || !r.ResetsAt.Equal(newReset) {
		t.Fatalf("old success erased new weekly limit: %+v", r)
	}
	if starts := taskStartMachines(f); len(starts) != 0 {
		t.Fatalf("new exhaustion started agents: %v", starts)
	}
}

func TestLauncherHealthFailedProbeKeepsLaterReset(t *testing.T) {
	s, f := launcherHealthHubOn(t, newStorelessService)
	ctx := context.Background()
	shortReset := time.Now().Add(300 * time.Millisecond)
	weeklyReset := time.Now().UTC().Add(7 * 24 * time.Hour).Truncate(time.Minute)
	s.models().RecordHealth(ctx, "l4", "work", models.HealthResult{Err: "You've hit your session limit", Kind: models.ErrKindUsageLimit, ResetsAt: &shortReset, Source: models.HealthSourceSession})
	editHealth(s, "l4", "work", func(r *models.LauncherHealth) { r.CheckedAt = time.Now().Add(-time.Minute) })
	line := fmt.Sprintf("You've hit your weekly limit · resets %s (UTC)", weeklyReset.Format("Jan 2, 3:04pm"))
	if reset := models.LimitResetOf(models.HealthResult{Err: line}, time.Now()); reset == nil || !reset.Equal(weeklyReset) {
		t.Fatalf("fixture reset is not parseable: %v", reset)
	}
	f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: line}
	if _, bad := s.models().LauncherUnusableNow(ctx, "l4", "work"); !bad {
		t.Fatal("weekly exhaustion was not refused")
	}
	timer := time.NewTimer(time.Until(shortReset.Add(50 * time.Millisecond)))
	defer timer.Stop()
	<-timer.C
	mid, _, err := s.startTaskAgent(ctx, &PlanTask{Machine: "l4", Cwd: "/work", Launcher: "work", MachinePolicy: machineFixed}, false)
	if err == nil {
		t.Fatalf("old short reset admitted weekly exhaustion: machine=%q starts=%v", mid, taskStartMachines(f))
	}
	if r := healthState(s, "l4", "work"); !r.Unusable() || r.ResetsAt == nil || !r.ResetsAt.Equal(weeklyReset) {
		t.Fatalf("failed probe lost later weekly reset: %+v", r)
	}
	if starts := taskStartMachines(f); len(starts) != 0 || checkedCount(f, "l4/work") != 1 {
		t.Fatalf("weekly exhaustion: starts=%v probes=%d", starts, checkedCount(f, "l4/work"))
	}
}
