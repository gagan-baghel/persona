package organization

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

type limitTree struct{ Tree }

func (limitTree) OpenIDs() []string { return nil }

type limitHost struct {
	Host
	cfg          assistantwire.AdmissionSettings
	directionCfg assistantwire.AdmissionSettings
	machineCfg   assistantwire.AdmissionSettings
}

func (h *limitHost) DirectionRunning(string) int { return 0 }
func (h *limitHost) DirectionCap(_, _ string, cfg assistantwire.AdmissionSettings) int {
	h.directionCfg = cfg
	return *cfg.DirectionCap
}
func (h *limitHost) MachineLimit(_ string, cfg assistantwire.AdmissionSettings) int {
	h.machineCfg = cfg
	return *cfg.MaxClaudeProcs
}

func TestSnapshotLimitCallsUseBuildAdmission(t *testing.T) {
	directionCap, machineLimit := 7, 3
	cfg := assistantwire.AdmissionSettings{DirectionCap: &directionCap, MaxClaudeProcs: &machineLimit}
	host := &limitHost{cfg: cfg}
	build := &organizationBuild{
		s: host, cfg: settings{main: "main"}, tb: limitTree{}, tasks: map[string]Task{}, admission: cfg,
		attempted: map[string]bool{"mac": true}, devices: map[string]assistantwire.Device{"mac": {}},
		machineFresh: map[string]availability{
			"mac": observed(Offline, "test_offline", "test", nil),
		},
	}
	direction := build.directionConcurrency("main", "main")
	if direction.Limit.Value == nil || *direction.Limit.Value != directionCap {
		t.Fatalf("direction limit = %+v, want %d", direction.Limit, directionCap)
	}
	if host.directionCfg.DirectionCap != cfg.DirectionCap {
		t.Fatal("direction cap did not receive the build's admission config")
	}
	machines := build.machines()
	if len(machines) != 1 || machines[0].ConcurrencyLimit.Value == nil ||
		*machines[0].ConcurrencyLimit.Value != machineLimit {
		t.Fatalf("machine limits = %+v, want %d", machines, machineLimit)
	}
	if host.machineCfg.MaxClaudeProcs != cfg.MaxClaudeProcs {
		t.Fatal("machine limit did not receive the build's admission config")
	}
}
