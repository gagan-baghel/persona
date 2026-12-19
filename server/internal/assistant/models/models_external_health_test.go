package models

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestExternalHistoricalHealthCannotRepairOrRelocate(t *testing.T) {
	s, _, launcher := externalPickFixture(t)
	ctx := context.Background()
	if s.LauncherOn(ctx, "server", launcher.Name) {
		t.Fatal("external target became an automatic relocation candidate")
	}
	d, ok := s.host.Device(ctx, "server")
	if !ok {
		t.Fatal("missing fixture computer")
	}
	s.health.Mu.Lock()
	s.HealthLoadLocked(ctx)
	s.health.Recs[HealthKey(d.ID, launcher.Name)] = &LauncherHealth{
		Machine: d.ID, Launcher: launcher.Name, Agent: "claude", State: HealthFailing,
		Kind: ErrKindAuth, Fails: 3, CheckedAt: time.Now(),
	}
	s.health.Mu.Unlock()
	s.RepairMachine(ctx, d, HealthConfig{}, []string{launcher.Name})
	if record, ok := s.LauncherHealth(ctx, d.ID, launcher.Name); !ok || record.State != HealthFailing || record.Repairs != 0 {
		t.Fatalf("historical external record entered automatic repair: %+v", record)
	}

	s.health.Mu.Lock()
	s.health.Recs[HealthKey(d.ID, launcher.Name)].State = HealthOK
	s.health.Recs[HealthKey(d.ID, "broken")] = &LauncherHealth{
		Machine: d.ID, Launcher: "broken", Agent: "claude", State: HealthFailing,
		Kind: ErrKindAuth, Fails: 3, CheckedAt: time.Now(),
	}
	s.health.Mu.Unlock()
	cfg := HealthConfig{}
	cfg.Repair.Machine, cfg.Repair.Launcher = d.ID, "broken"
	err := s.StartRepairAgent(ctx, d, []LauncherHealth{{Machine: d.ID, Launcher: "broken"}}, cfg)
	if err == nil || !strings.Contains(err.Error(), "no launcher works") {
		t.Fatalf("historical external success was eligible to run a repair: %v", err)
	}
}
